import { useEffect, useState, useImperativeHandle, type Ref } from 'react'
import { Link } from 'react-router-dom'
import {
  api,
  ApiError,
  type TokenChanges,
  type TokenGrant,
  type TokenSnapshot,
  type AdminToken,
} from '../api'
import type { AccessRole, Permission, ScopeOption, ScopeKind, RoleAssignment } from './client'
import { captureScopes, scopeKinds } from './state'
import Select from '../Select'
import { Checkbox } from '../SelectionControls'
import { useUnsaved } from '../interaction'
import { btn, input, primary } from '../styles'
import { useConfirm } from '../confirmation'
import { useNotifications } from '../notifications'

type Catalog = { roles: AccessRole[]; permissions: Permission[] }
type Row = Omit<TokenGrant, 'scope'> & { scope?: TokenGrant['scope']; original?: RoleAssignment }
export type GrantForm = { changes: () => TokenChanges | null; hasRows: boolean }
const grant = ({ roleIds, scope, captureScopes, enabled }: Row): TokenGrant => ({
  roleIds,
  scope: scope!,
  captureScopes,
  enabled,
})
const row = (original: RoleAssignment): Row => ({ ...grant(original), original })
function describe(r: Row, c: Catalog) {
  const roles = c.roles.filter((role) => r.roleIds.includes(role.id))
  const permissions = [...new Set(roles.flatMap((role) => role.permissions))]
  const supports = (id: string, k: ScopeKind) =>
    c.permissions.some((p) => p.id === id && p.scopes.includes(k))
  const kinds = scopeKinds.filter((k) =>
    roles.every((role) => role.permissions.some((id) => supports(id, k))),
  )
  const active = permissions.filter((id) => r.scope && supports(id, r.scope.kind))
  const capture = c.permissions.some((p) => p.captureRestricted && permissions.includes(p.id))
  const valid =
    roles.length > 0 &&
    roles.length === r.roleIds.length &&
    r.scope &&
    kinds.includes(r.scope.kind) &&
    (['tenant', 'unmanaged'].includes(r.scope.kind) || r.scope.id) &&
    (!capture || r.captureScopes.length)
  return {
    roles,
    kinds,
    active,
    inactive: permissions.filter((id) => !active.includes(id)),
    capture,
    valid,
  }
}

function Resource({
  value,
  options,
  change,
}: {
  value: string
  options: ScopeOption[]
  change: (id: string) => void
}) {
  const [query, setQuery] = useState('')
  const matches = options.filter(
    (o) => o.id === value || [o.slug, o.name].join(' ').toLowerCase().includes(query.toLowerCase()),
  )
  return (
    <div className="space-y-2">
      <input
        className={input}
        aria-label="Search resources"
        placeholder="Search by name or slug"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
      />
      <Select aria-label="Resource" value={value} onChange={(e) => change(e.target.value)}>
        <option value="">{matches.length ? 'Choose a resource' : 'No matching resources'}</option>
        {matches.map((o) => (
          <option key={o.id} value={o.id}>
            {o.name} ({o.slug})
          </option>
        ))}
      </Select>
    </div>
  )
}

export default function TokenAccess({
  token,
  ref,
  onDirty,
  onBusy,
}: {
  token?: AdminToken
  ref?: Ref<GrantForm>
  onDirty?: (value: boolean) => void
  onBusy?: (value: boolean) => void
}) {
  const [catalog, setCatalog] = useState<Catalog>(),
    [snapshot, setSnapshot] = useState<TokenSnapshot>(),
    [rows, setRows] = useState<Row[]>([]),
    [editing, setEditing] = useState(!token)
  const [options, setOptions] = useState<Record<string, ScopeOption[]>>({}),
    [saveError, setSaveError] = useState(''),
    [error, setError] = useState(''),
    [retry, setRetry] = useState(0),
    [busy, setBusy] = useState(false)
  const confirm = useConfirm(),
    { notify } = useNotifications()
  const slug = token?.slug
  useEffect(() => {
    const ctrl = new AbortController()
    Promise.all([
      api.accessRoles(ctrl.signal),
      api.accessPermissions(ctrl.signal),
      slug ? api.tokenAssignments(slug, ctrl.signal) : undefined,
    ])
      .then(([roles, permissions, s]) => {
        if (ctrl.signal.aborted) return
        setCatalog({ roles: roles.items, permissions: permissions.items })
        if (s) {
          setSnapshot(s)
          setRows(s.items.map(row))
        }
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) setError(String(e))
      })
    return () => ctrl.abort()
  }, [slug, retry])
  const kinds = [
    ...new Set(
      rows.map((r) => r.scope?.kind).filter((k) => k && k !== 'tenant' && k !== 'unmanaged'),
    ),
  ]
    .sort()
    .join(',')
  useEffect(() => {
    const ctrl = new AbortController()
    const missing = kinds.split(',').filter((kind) => kind && !options[kind])
    if (!missing.length) return
    Promise.all(
      missing.map(
        async (kind) => [kind, (await api.accessScopes(kind, ctrl.signal)).items] as const,
      ),
    )
      .then((results) => {
        if (!ctrl.signal.aborted)
          setOptions((prev) => ({ ...prev, ...Object.fromEntries(results) }))
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) setError(String(e))
      })
    return () => ctrl.abort()
  }, [kinds, options, retry])
  const modified = (r: Row) =>
    !r.original || JSON.stringify(grant(r)) !== JSON.stringify(grant(r.original))
  const changed = rows.filter(modified)
  const remove = (snapshot?.items ?? [])
    .filter((a) => !rows.some((r) => r.original?.id === a.id))
    .map(({ id, version }) => ({ id, version }))
  const dirty = !!(changed.length + remove.length)
  useUnsaved(dirty)
  useEffect(() => {
    onDirty?.(dirty)
  }, [dirty, onDirty])
  function changes(): TokenChanges | null {
    if (
      !catalog ||
      error ||
      changed.some(
        (r) =>
          !describe(r, catalog).valid ||
          (r.scope?.id && !options[r.scope.kind]?.some((o) => o.id === r.scope?.id)),
      )
    )
      return null
    return {
      add: changed.filter((r) => !r.original).map(grant),
      update: changed.flatMap((r) =>
        r.original ? [{ ...grant(r), id: r.original.id, version: r.original.version }] : [],
      ),
      remove,
      roleVersions: Object.fromEntries(
        catalog.roles
          .filter((role) => changed.some((r) => r.roleIds.includes(role.id)))
          .map((role) => [role.id, role.version]),
      ),
    }
  }
  useImperativeHandle(ref, () => ({ changes, hasRows: rows.length > 0 }))
  async function save() {
    const body = changes()
    if (!slug || !snapshot || !body || busy) return
    if (
      snapshot.items.some((a) => a.enabled) &&
      !rows.some((r) => r.enabled) &&
      !(await confirm(
        'Remove the last active assignment? This token will lose access to protected resources.',
      ))
    )
      return
    setSaveError('')
    setBusy(true)
    onBusy?.(true)
    try {
      const next = await api.editTokenAssignments(slug, body, snapshot.etag)
      setSnapshot(next)
      setRows(next.items.map(row))
      setEditing(false)
      notify({ title: 'Token access updated' })
    } catch (e) {
      if (e instanceof ApiError && e.status === 422) {
        setSaveError(e.errors.map((issue) => issue.message).join(' ') || e.message)
        return
      }
      setError(
        e instanceof ApiError && e.status === 412
          ? 'Access changed. Reload and review before saving.'
          : String(e),
      )
    } finally {
      setBusy(false)
      onBusy?.(false)
    }
  }
  return (
    <section className="surface-card panel-body layout-stack text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-semibold">Role assignments</h3>
        {token && <Link to="/access?section=simulate">Simulation</Link>}
      </div>
      {error ? (
        <div role="alert">
          {error}{' '}
          <button
            className={btn}
            onClick={async () => {
              if (dirty && !(await confirm('Reload access and discard unsaved changes?'))) return
              setCatalog(undefined)
              setError('')
              setOptions({})
              setRows([])
              setRetry(retry + 1)
            }}
          >
            Reload access
          </button>
        </div>
      ) : !catalog ? (
        <p>Loading access…</p>
      ) : (
        <>
          {token?.scope === 'admin' && <p>Roles do not limit full access.</p>}
          {!rows.length && <p>No roles assigned</p>}
          {!!rows.length && (
            <p>
              Access combines all active assignments. A narrower role cannot restrict another grant.
            </p>
          )}
          <fieldset disabled={busy} className="min-w-0 space-y-4">
            {rows.map((r, i) => {
              const { roles, kinds, active, inactive, capture, valid } = describe(r, catalog)
              const s = r.scope,
                target = s?.id ? options[s.kind]?.find((o) => o.id === s.id) : undefined
              const pinned =
                s?.id &&
                options[s.kind] &&
                (!target ||
                  (s.epoch && s.epoch !== target.epoch) ||
                  (s.kind === 'project' && s.ownerTeam && s.ownerTeam !== target.ownerTeam))
              const editable = editing && !pinned && (!s?.id || !!options[s.kind])
              const update = (patch: Partial<Row>) =>
                setRows(rows.map((v, j) => (j === i ? { ...v, ...patch } : v)))
              return (
                <div
                  tabIndex={-1}
                  data-validation-field={`assignments.${i}`}
                  className="surface-inset space-y-3 break-words p-3"
                  key={r.original?.id ?? i}
                >
                  <strong>
                    Assignment {i + 1} {modified(r) ? (r.original ? '· Changed' : '· New') : ''}
                  </strong>
                  {editable ? (
                    <>
                      <fieldset className="grid gap-2 sm:grid-cols-2">
                        <legend className="field-label">Existing roles</legend>
                        {catalog.roles.map((role) => (
                          <Checkbox
                            key={role.id}
                            label={role.name}
                            variant="row"
                            checked={r.roleIds.includes(role.id)}
                            onChange={(e) => {
                              const roleIds = e.target.checked
                                ? [...r.roleIds, role.id]
                                : r.roleIds.filter((id) => id !== role.id)
                              const next = describe({ ...r, roleIds }, catalog)
                              update({
                                roleIds,
                                scope: s && next.kinds.includes(s.kind) ? s : undefined,
                                captureScopes: next.capture ? r.captureScopes : [],
                              })
                            }}
                          />
                        ))}
                        {!catalog.roles.length && (
                          <p>
                            No existing roles. <Link to="/access?section=roles">Manage roles</Link>
                          </p>
                        )}
                      </fieldset>
                      <Select
                        aria-label="Assignment scope"
                        disabled={!roles.length}
                        value={s?.kind ?? ''}
                        onChange={(e) =>
                          update({
                            scope: e.target.value
                              ? { kind: e.target.value as ScopeKind }
                              : undefined,
                          })
                        }
                      >
                        <option value="">
                          {kinds.length ? 'Choose scope' : 'No compatible scope'}
                        </option>
                        {kinds.map((k) => (
                          <option key={k} value={k}>
                            {k.replace('_', ' ')}
                          </option>
                        ))}
                      </Select>
                      {s &&
                        !['tenant', 'unmanaged'].includes(s.kind) &&
                        (options[s.kind] ? (
                          <Resource
                            value={s.id ?? ''}
                            options={options[s.kind]}
                            change={(id) => update({ scope: { kind: s.kind, id } })}
                          />
                        ) : (
                          <p>Loading resources…</p>
                        ))}
                      {capture && (
                        <fieldset>
                          <legend>Allowed capture scopes (required)</legend>
                          {captureScopes.map((c) => (
                            <Checkbox
                              variant="plain"
                              key={c}
                              label={c}
                              checked={r.captureScopes.includes(c)}
                              onChange={(e) =>
                                update({
                                  captureScopes: e.target.checked
                                    ? [...r.captureScopes, c]
                                    : r.captureScopes.filter((v) => v !== c),
                                })
                              }
                            />
                          ))}
                        </fieldset>
                      )}
                      {token && (
                        <Checkbox
                          variant="plain"
                          label="Enabled"
                          checked={r.enabled}
                          onChange={(e) => update({ enabled: e.target.checked })}
                        />
                      )}
                      {!valid && (
                        <p>
                          Choose compatible roles, a scope and any required resources or capture
                          scopes.
                        </p>
                      )}
                    </>
                  ) : (
                    <>
                      <p>
                        {roles.map((role) => role.name).join(', ')} · {s?.kind.replace('_', ' ')}{' '}
                        {target?.slug ?? s?.id} · {r.enabled ? 'Enabled' : 'Disabled'}
                      </p>
                      {!!r.captureScopes.length && (
                        <p>Capture scopes: {r.captureScopes.join(', ')}</p>
                      )}
                      {pinned && (
                        <Link to="/access?section=assignments">
                          Recorded or unavailable target · Review in Access management
                        </Link>
                      )}
                    </>
                  )}
                  {s?.kind === 'tenant' && (
                    <p>
                      Tenant access includes all current and future resources supported by these
                      roles.
                    </p>
                  )}
                  {s && (
                    <details>
                      <summary className="cursor-pointer">
                        Applicable permissions ({active.length})
                      </summary>
                      <p>{active.join(', ') || 'None'}</p>
                    </details>
                  )}
                  {s && !!inactive.length && <p>Outside this scope: {inactive.join(', ')}</p>}
                  {editable && (
                    <div className="flex flex-wrap gap-2">
                      <button
                        className={btn}
                        onClick={() =>
                          setRows([
                            ...rows,
                            { roleIds: r.roleIds, captureScopes: r.captureScopes, enabled: true },
                          ])
                        }
                      >
                        Duplicate
                      </button>
                      <button className={btn} onClick={() => setRows(rows.filter((v) => v !== r))}>
                        Remove
                      </button>
                    </div>
                  )}
                </div>
              )
            })}
            {editing && (
              <button
                className={btn}
                onClick={() =>
                  setRows([...rows, { roleIds: [], captureScopes: [], enabled: true }])
                }
              >
                Add assignment
              </button>
            )}
            {token?.scope === 'read' &&
              token.status === 'active' &&
              snapshot &&
              (!editing ? (
                <button className={btn} onClick={() => setEditing(true)}>
                  Edit access
                </button>
              ) : (
                <>
                  {saveError && <p role="alert">{saveError}</p>}
                  {remove.map((ref) => (
                    <p key={ref.id}>
                      Removing{' '}
                      {snapshot.items
                        .find((a) => a.id === ref.id)
                        ?.roleIds.map((id) => catalog.roles.find((r) => r.id === id)?.name)
                        .join(', ')}{' '}
                      ·{' '}
                      {snapshot.items.find((a) => a.id === ref.id)?.scope.id ??
                        snapshot.items.find((a) => a.id === ref.id)?.scope.kind}
                    </p>
                  ))}
                  <div className="flex flex-wrap gap-2">
                    <button
                      className={btn}
                      onClick={() => {
                        setSaveError('')
                        setRows(snapshot.items.map(row))
                        setEditing(false)
                      }}
                    >
                      Cancel
                    </button>
                    <button className={primary} disabled={!dirty || !changes()} onClick={save}>
                      Save access
                    </button>
                  </div>
                </>
              ))}
          </fieldset>
        </>
      )}
    </section>
  )
}
