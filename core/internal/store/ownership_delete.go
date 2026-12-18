package store

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// A recreated slug starts at version 1 again. Include its immutable identity.
func ownershipTag(id string, version int64) string {
	return id + "." + strconv.FormatInt(version, 10)
}

// DeleteOwnership runs under Store.Do's revision lock, shared by assignment
// and ownership writes. Check dependencies independently of caller visibility.
func (t *Tx) DeleteOwnership(ctx context.Context, kind, slug, match string) error {
	if err := platformOnly(ctx); err != nil {
		return err
	}
	var lookup, remove string
	switch kind {
	case "team":
		lookup = "SELECT id::text,version FROM teams WHERE slug=$1 FOR UPDATE"
		remove = "DELETE FROM teams WHERE id=$1"
	case "project":
		if slug == "default" {
			return apierror.Forbidden("the default project cannot be deleted")
		}
		lookup = "SELECT id::text,version FROM projects WHERE slug=$1 FOR UPDATE"
		remove = "DELETE FROM projects WHERE id=$1"
	default:
		return errors.New("unknown ownership kind")
	}
	var id string
	var version int64
	err := t.q.QueryRow(ctx, lookup, slug).Scan(&id, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return apierror.NotFound(kind, slug)
	}
	if err != nil {
		return err
	}
	if match != ownershipTag(id, version) {
		return apierror.PreconditionFailed()
	}

	// Only direct scope references block removal. Owner pins on other scopes
	// and historical audit epochs retain the original UUID.
	var assigned bool
	if err := t.q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM authorization_assignments WHERE scope_kind=$1 AND scope_id=$2)`, kind, id).Scan(&assigned); err != nil {
		return err
	}
	var refs []string
	if assigned {
		refs = append(refs, "role assignments")
	}
	if kind == "team" {
		var projects, upstreams, plugins bool
		if err := t.q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE owner_team_id=$1),
       EXISTS(SELECT 1 FROM upstreams WHERE owner_team_id=$1),
       EXISTS(SELECT 1 FROM plugin_versions WHERE team_id=$1)`, id).Scan(&projects, &upstreams, &plugins); err != nil {
			return err
		}
		if projects {
			refs = append(refs, "projects")
		}
		if upstreams {
			refs = append(refs, "upstreams")
		}
		if plugins {
			refs = append(refs, "plugin versions")
		}
	} else {
		var servers bool
		if err := t.q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM virtual_servers WHERE project_id=$1)`, id).Scan(&servers); err != nil {
			return err
		}
		if servers {
			refs = append(refs, "virtual servers")
		}
	}
	if len(refs) > 0 {
		return apierror.InUse("Remove or reassign these dependencies first: " + strings.Join(refs, ", ") + ".")
	}
	t.watch(ctx, kind, slug)
	t.auditTarget(kind, slug)
	_, err = t.q.Exec(ctx, remove, id)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" {
		return apierror.InUse("This " + kind + " is still referenced. Refresh and review dependencies.")
	}
	return err
}
