package store

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Catalog queries never join artifact bytes. A digest is not a selection grant.
const pluginColumns = `SELECT p.id::text,p.name,p.version,p.repository,encode(p.digest,'hex'),p.abi,p.dependencies,p.source_check,p.min_pages,p.uploaded_by,p.uploaded_at,p.revision,p.settings_revision,p.scope,coalesce(t.slug,''),p.enabled,p.settings,p.tools
 FROM plugin_versions p LEFT JOIN teams t ON t.id=p.team_id WHERE p.tenant_id=` + tenantSQL

func scanPlugin(row pgx.Row) (plugins.Version, error) {
	var v plugins.Version
	err := row.Scan(&v.ID, &v.Name, &v.Version, &v.Repository, &v.Digest, &v.ABI, &v.Dependencies, &v.SourceCheck, &v.MinPages, &v.UploadedBy, &v.UploadedAt, &v.Revision, &v.SettingsRevision, &v.Scope, &v.Team, &v.Enabled, &v.Settings, &v.Tools)
	v.BindingEligible = v.Enabled && len(v.Tools) > 0
	return v, err
}

func (t *Tx) Plugins(ctx context.Context) ([]plugins.Version, error) {
	rows, err := t.q.Query(ctx, pluginColumns+" ORDER BY p.name,p.uploaded_at DESC,p.id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (plugins.Version, error) { return scanPlugin(row) })
}

func (t *Tx) Plugin(ctx context.Context, id string) (plugins.Version, error) {
	v, err := scanPlugin(t.q.QueryRow(ctx, pluginColumns+" AND p.id=$1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		err = apierror.NotFound("plugin", id)
	}
	return v, err
}

// Both listing and direct selection use the current upstream owner.
const eligiblePlugin = `p.enabled AND json_array_length(p.tools)>0 AND u.tenant_id=p.tenant_id AND (p.scope='tenant' OR p.team_id=u.owner_team_id)`

// PluginOptions requires editor authorization for slug in the same read transaction.
func (t *Tx) PluginOptions(ctx context.Context, slug string) ([]plugins.Option, error) {
	return t.pluginOptions(ctx, `SELECT tenant_id,owner_team_id FROM upstreams WHERE slug=$1`, slug)
}

// NewPluginOptions uses the same predicate before an upstream ID exists.
func (t *Tx) NewPluginOptions(ctx context.Context, team string) ([]plugins.Option, error) {
	owner, err := t.compositeOwner(ctx, team)
	if err != nil {
		return nil, err
	}
	return t.pluginOptions(ctx, `SELECT `+tenantSQL+` AS tenant_id,nullif($1,'')::uuid AS owner_team_id`, owner)
}

func (t *Tx) pluginOptions(ctx context.Context, source, arg string) ([]plugins.Option, error) {
	rows, err := t.q.Query(ctx, `SELECT p.id::text,p.name,p.version,encode(p.digest,'hex'),p.tools
 FROM plugin_versions p JOIN (`+source+`) u ON `+eligiblePlugin+`
 WHERE p.tenant_id=`+tenantSQL+` ORDER BY p.name,p.uploaded_at DESC,p.id`, arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (plugins.Option, error) {
		var o plugins.Option
		err := row.Scan(&o.ID, &o.Name, &o.Version, &o.Digest, &o.Tools)
		return o, err
	})
}

// ResolvePlugin is the scope check for a previously authorized upstream.
// Both IDs are stable. Membership of the editing user cannot widen scope.
func (t *Tx) ResolvePlugin(ctx context.Context, id, upstreamID string) (plugins.Version, error) {
	v, err := scanPlugin(t.q.QueryRow(ctx, pluginColumns+` AND p.id=$1 AND EXISTS(
 SELECT FROM upstreams u WHERE u.id=$2 AND `+eligiblePlugin+`)`, id, upstreamID))
	if errors.Is(err, pgx.ErrNoRows) {
		err = apierror.NotFound("plugin", id)
	}
	return v, err
}

func invalidPlugin(msg string) error {
	return apierror.Validation([]apierror.FieldError{{Message: msg}})
}

func (t *Tx) pluginTeam(ctx context.Context, v plugins.Version) (*string, error) {
	if err := v.Configuration.Validate(v.SourceCheck, v.MinPages); err != nil {
		return nil, invalidPlugin(err.Error())
	}
	if v.Scope == "tenant" {
		return nil, nil
	}
	var id string
	err := t.q.QueryRow(ctx, "SELECT id::text FROM teams WHERE slug=$1 FOR KEY SHARE", v.Team).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, invalidPlugin("unknown plugin team")
	}
	return &id, err
}

func pluginConflict(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return apierror.New(409, "plugin_version_exists", "Plugin version already exists", "choose a new version or another scope")
	}
	return err
}

func (t *Tx) CreatePlugin(ctx context.Context, v plugins.Version, raw []byte) (plugins.Version, error) {
	if !plugins.ValidRepository(v.Repository) || !plugins.ValidIdentifier(v.Name) || !plugins.ValidIdentifier(v.Version) {
		return plugins.Version{}, invalidPlugin("invalid plugin metadata")
	}
	team, err := t.pluginTeam(ctx, v)
	if err != nil {
		return plugins.Version{}, err
	}
	digest := sha256.Sum256(raw)
	_, err = t.q.Exec(ctx, `INSERT INTO plugin_artifacts(tenant_id,digest,package) VALUES (`+tenantSQL+`,$1,$2) ON CONFLICT DO NOTHING`, digest[:], raw)
	if err != nil {
		return plugins.Version{}, err
	}
	var id string
	err = t.q.QueryRow(ctx, `INSERT INTO plugin_versions(tenant_id,digest,name,version,repository,abi,dependencies,source_check,min_pages,scope,team_id,enabled,settings,uploaded_by,tools)
 VALUES (`+tenantSQL+`,$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id::text`, digest[:], v.Name, v.Version, v.Repository, v.ABI, v.Dependencies, v.SourceCheck, v.MinPages, v.Scope, team, v.Enabled, v.Settings, v.UploadedBy, v.Tools).Scan(&id)
	if err != nil {
		return plugins.Version{}, pluginConflict(err)
	}
	t.created("plugin", id)
	return t.recordPlugin(ctx, id, v.UploadedBy)
}

func (t *Tx) DeletePlugin(ctx context.Context, id string, revision int64) error {
	t.watch(ctx, "plugin", id)
	// Lock the version against edits and new bindings, and serialize cleanup
	// across versions sharing the same tenant artifact.
	var current int64
	var digest []byte
	err := t.q.QueryRow(ctx, `SELECT p.revision,p.digest FROM plugin_versions p
 JOIN plugin_artifacts a USING(tenant_id,digest)
 WHERE p.tenant_id=`+tenantSQL+` AND p.id=$1 FOR UPDATE OF p,a`, id).Scan(&current, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return apierror.NotFound("plugin", id)
	}
	if err != nil {
		return err
	}
	if current != revision {
		return apierror.PreconditionFailed()
	}
	if _, err = t.q.Exec(ctx, `DELETE FROM plugin_changes WHERE plugin_id=$1`, id); err != nil {
		return err
	}
	// The restrictive binding FK covers disabled upstreams too. A conflict
	// rolls back the history deletion in this transaction.
	if _, err = t.q.Exec(ctx, `DELETE FROM plugin_versions WHERE id=$1 AND tenant_id=`+tenantSQL, id); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23503" {
			return apierror.New(409, "plugin_in_use", "Plugin version is in use", "Remove or change all Composite REST bindings, including disabled upstreams, before deleting this version.")
		}
		return err
	}
	_, err = t.q.Exec(ctx, `DELETE FROM plugin_artifacts a WHERE tenant_id=`+tenantSQL+` AND digest=$1
 AND NOT EXISTS (SELECT 1 FROM plugin_versions p WHERE p.tenant_id=a.tenant_id AND p.digest=a.digest)`, digest)
	if err != nil {
		return err
	}
	t.targets["plugin:"+id] = true
	return nil
}

func (t *Tx) UpdatePlugin(ctx context.Context, id string, revision int64, c plugins.Configuration, actor plugins.Actor) (plugins.Version, error) {
	t.watch(ctx, "plugin", id)
	v, err := t.Plugin(ctx, id)
	if err != nil {
		return plugins.Version{}, err
	}
	if revision != v.Revision {
		return plugins.Version{}, apierror.PreconditionFailed()
	}
	v.Configuration = c
	team, err := t.pluginTeam(ctx, v)
	if err != nil {
		return plugins.Version{}, err
	}
	tag, err := t.q.Exec(ctx, `UPDATE plugin_versions SET scope=$1,team_id=$2,enabled=$3,settings=$4,
 settings_revision=settings_revision+(settings IS DISTINCT FROM $4::jsonb)::int,revision=revision+1
 WHERE tenant_id=`+tenantSQL+` AND id=$5 AND revision=$6`, c.Scope, team, c.Enabled, c.Settings, id, revision)
	if err != nil {
		return plugins.Version{}, pluginConflict(err)
	}
	if tag.RowsAffected() != 1 {
		return plugins.Version{}, apierror.PreconditionFailed()
	}
	return t.recordPlugin(ctx, id, actor)
}

func (t *Tx) recordPlugin(ctx context.Context, id string, actor plugins.Actor) (plugins.Version, error) {
	v, err := t.Plugin(ctx, id)
	if err != nil {
		return v, err
	}
	_, err = t.q.Exec(ctx, `INSERT INTO plugin_changes(plugin_id,revision,actor,configuration)
 SELECT id,revision,$2,jsonb_build_object('teamId',team_id,'scope',scope,'enabled',enabled,'settings',settings,'settingsRevision',settings_revision)
 FROM plugin_versions WHERE id=$1 AND tenant_id=`+tenantSQL, id, actor)
	t.targets["plugin:"+id] = true
	return v, err
}

func (t *Tx) PluginChanges(ctx context.Context, id string, before int64) ([]plugins.Change, error) {
	if _, err := t.Plugin(ctx, id); err != nil {
		return nil, err
	}
	rows, err := t.q.Query(ctx, `SELECT c.revision,c.changed_at,c.actor,c.configuration
 FROM plugin_changes c JOIN plugin_versions p ON p.id=c.plugin_id
 WHERE p.tenant_id=`+tenantSQL+` AND p.id=$1 AND ($2::bigint=0 OR c.revision<$2)
 ORDER BY c.revision DESC LIMIT 50`, id, before)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (plugins.Change, error) {
		var c plugins.Change
		err := row.Scan(&c.Revision, &c.ChangedAt, &c.Actor, &c.Configuration)
		return c, err
	})
}
