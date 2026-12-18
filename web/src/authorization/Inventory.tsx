import { useMemo, useState } from 'react'
import { ShieldCheck, UserCheck, Fingerprint, Copy, Trash2, Pencil, Eye } from 'lucide-react'
import Button from '../Button'
import { Pill, CopyButton } from '../ui'
import {
  assignmentWarnings,
  roleNames,
  conditionLabel,
  identityName,
  mappingName,
  mappingConditions,
  scopeName,
  useAccessDirectory,
} from './presentation'
import { TagBadge } from '../Badge'
import { CardFact } from '../connections/ServerPanels'
import {
  ServerListFilters,
  ServerListResults,
  ServerListSelect,
  serverPageSize,
} from '../connections/ServerList'
import { useTableSort } from '../table-sorting'
import { filterItem } from '../search-filters'
import type { AccessRole, RoleAssignment, IdentityMapping, AssignmentInput } from './client'
import type { AccessData } from './state'
export type AccessEditor =
  | { kind: 'role'; value?: AccessRole; copy?: AccessRole }
  | { kind: 'assignment'; value?: RoleAssignment; initial?: Partial<AssignmentInput> }
  | { kind: 'mapping'; value?: IdentityMapping }
type Row = {
  id: string
  name: string
  identifier: string
  description: string
  status: string
  warning?: string
  remainingConditions?: number
  facts: [string, string | number][]
  type: string
  version: number
  scope: string
  details: [string, string | number][]
  editor: AccessEditor
  copy?: AccessRole
  protected: boolean
  related: RoleAssignment[]
  search: string
}
export default function Inventory({
  section,
  data,
  loading,
  error,
  onEdit,
  onDelete,
  onDenied,
  onSimulate,
}: {
  onDenied: () => void
  onSimulate: (assignment: RoleAssignment) => void
  section: 'roles' | 'assignments' | 'mappings'
  data: AccessData
  loading: boolean
  error: string
  onEdit: (editor: AccessEditor) => void
  onDelete: (
    kind: 'role' | 'assignment' | 'mapping',
    item: AccessRole | RoleAssignment | IdentityMapping,
  ) => void
}) {
  const { directory, failed: namesFailed } = useAccessDirectory(
    [
      ...data.assignments.map((a) => a.scope.kind),
      ...(data.assignments.some((a) => a.principal?.kind === 'control_token')
        ? ['control_token']
        : []),
    ],
    onDenied,
  )
  const [query, setQuery] = useState(''),
    [status, setStatus] = useState(''),
    [type, setType] = useState(''),
    [scope, setScope] = useState(''),
    [page, setPage] = useState(0)
  const rows = useMemo<Row[]>(() => {
    if (section === 'roles')
      return data.roles.map((r) => {
        const related = data.assignments.filter((a) => a.roleIds.includes(r.id))
        return {
          id: r.id,
          name: r.name,
          identifier: r.slug,
          description: r.description || '',
          status: '',
          type: r.builtin ? 'Builtin' : 'Custom',
          version: r.version,
          scope: '',
          facts: [
            ['Permissions', r.permissions.length],
            ['Assignments', related.length],
          ],
          details: [],
          editor: { kind: 'role', value: r },
          copy: r,
          protected: r.builtin,
          related,
          search: r.permissions.join(' '),
        }
      })
    if (section === 'assignments')
      return data.assignments.map((a) => {
        const roles = roleNames(a.roleIds, data)
        const where = scopeName(a.scope, directory)
        return {
          id: a.id,
          name: identityName(a, data, directory),
          identifier: a.id,
          description: '',
          status: a.enabled ? 'enabled' : 'disabled',
          warning: a.enabled ? assignmentWarnings(a, data).join(' ') : '',
          type: a.mappingId ? 'Mapping' : 'Principal',
          version: a.version,
          scope: a.scope.kind,
          facts: [
            ['Role', roles],
            ['Scope', where],
            ['Ownership', a.scope.epoch ? 'Pinned' : 'Automatic / live'],
            ['Payload scopes', a.captureScopes.join(', ') || 'None'],
          ],
          details: [
            ['Ownership period', a.scope.epoch ?? 'Automatic / live'],
            ['Recorded owner', a.scope.ownerTeam ?? 'Not pinned'],
          ],
          editor: { kind: 'assignment', value: a },
          protected: false,
          related: [],
          search: `${roles} → ${where} ${a.mappingId ?? ''} ${a.principal.id} ${a.principal.issuer ?? ''} ${a.scope.id ?? ''}`,
        }
      })
    return data.mappings.map((m) => {
      const related = data.assignments.filter((a) => a.mappingId === m.id)
      const conditions = mappingConditions(m)
      const preview = m.name?.trim() && m.conditions.length ? conditionLabel(m.conditions[0]) : ''
      const details: Row['details'] = [
        ['Provider', m.issuer],
        ['Purpose', m.description || 'No description'],
        ['Principal type', 'Verified OIDC'],
      ]
      if (preview) details.unshift(['All conditions', conditions])
      return {
        id: m.id,
        name: mappingName(m),
        identifier: m.id,
        description: preview,
        remainingConditions: preview ? m.conditions.length - 1 : 0,
        status: m.enabled ? 'enabled' : 'disabled',
        type: m.issuer === data.status.trustedIssuer ? 'Configured issuer' : 'Draft issuer',
        version: m.version,
        scope: '',
        facts: [
          ['Conditions', m.conditions.length],
          ['Assignments', related.length],
        ],
        details,
        editor: { kind: 'mapping', value: m },
        protected: false,
        related,
        search: `${conditions} ${m.issuer} ${m.description ?? ''} ${m.conditions.map((c) => `${c.path} ${c.value}`).join(' ')}`,
      }
    })
  }, [section, data, directory])
  const shown = rows.filter(
    (r) =>
      `${r.name} ${r.identifier} ${r.description} ${r.search}`
        .toLowerCase()
        .includes(query.trim().toLowerCase()) &&
      (!status || r.status === status) &&
      (!type || r.type === type) &&
      (!scope || r.scope === scope),
  )
  const sorting = useTableSort(shown, {
    Name: (r) => r.name,
    Identifier: (r) => r.identifier,
    Status: (r) => r.status,
    Version: (r) => r.version,
  })
  const currentPage = Math.min(page, Math.max(0, Math.ceil(shown.length / serverPageSize) - 1))
  const reset = () => {
    setQuery('')
    setStatus('')
    setType('')
    setScope('')
    setPage(0)
  }
  const noun =
      section === 'roles' ? 'roles' : section === 'assignments' ? 'assignments' : 'mappings',
    label =
      section === 'roles'
        ? 'roles'
        : section === 'assignments'
          ? 'role assignments'
          : 'claim mappings',
    Icon = section === 'roles' ? ShieldCheck : section === 'assignments' ? UserCheck : Fingerprint
  return (
    <>
      {namesFailed && (
        <p role="status" className="supporting-copy">
          Some resource names could not be loaded. Identifiers are shown instead.
        </p>
      )}
      <ServerListFilters
        title={`Find ${label}`}
        description="Search saved access configuration and narrow this inventory"
        searchLabel="Search access configuration"
        query={query}
        onQuery={(value) => {
          setQuery(value)
          setPage(0)
        }}
        activeFilters={[
          filterItem('Status', status, () => {
            setStatus('')
            setPage(0)
          }),
          filterItem('Type', type, () => {
            setType('')
            setPage(0)
          }),
          filterItem('Scope', scope, () => {
            setScope('')
            setPage(0)
          }),
        ]}
        onReset={reset}
      >
        {section !== 'roles' && (
          <ServerListSelect
            label="Access status"
            value={status}
            onChange={(value) => {
              setStatus(value)
              setPage(0)
            }}
          >
            <option value="">All statuses</option>
            <option value="enabled">Enabled</option>
            <option value="disabled">Disabled</option>
          </ServerListSelect>
        )}
        <ServerListSelect
          label="Access type"
          value={type}
          onChange={(value) => {
            setType(value)
            setPage(0)
          }}
        >
          <option value="">All types</option>
          {[...new Set(rows.map((r) => r.type))].map((v) => (
            <option key={v}>{v}</option>
          ))}
        </ServerListSelect>
        {section === 'assignments' && (
          <ServerListSelect
            label="Access scope"
            value={scope}
            onChange={(value) => {
              setScope(value)
              setPage(0)
            }}
          >
            <option value="">All scopes</option>
            {[...new Set(rows.map((r) => r.scope))].map((v) => (
              <option key={v}>{v}</option>
            ))}
          </ServerListSelect>
        )}
      </ServerListFilters>
      <ServerListResults
        title={`Configured ${label}`}
        noun={noun}
        total={rows.length}
        matched={shown.length}
        page={currentPage}
        onPage={setPage}
        sorting={sorting}
        loading={loading}
        readError={error}
        empty={
          rows.length
            ? 'No access configuration matches your filters.'
            : 'No saved configuration in this inventory yet.'
        }
        onClear={reset}
      >
        {sorting.rows
          .slice(currentPage * serverPageSize, (currentPage + 1) * serverPageSize)
          .map((row) => (
            <article
              key={row.id}
              aria-label={row.name}
              className="min-w-0 flex flex-col overflow-hidden surface-card surface-interactive"
            >
              <div className="flex items-start gap-2.5 px-4 pt-4 pb-2">
                <div className="grid size-8 shrink-0 place-items-center rounded-xl bg-accent-50 text-accent-700">
                  <Icon aria-hidden="true" className="icon-feature" />
                </div>
                <div className="min-w-0 flex-1">
                  <h2 className="panel-title">
                    <button
                      className="max-w-full [overflow-wrap:anywhere] text-left text-accent-700 hover:underline"
                      onClick={() => onEdit(row.editor)}
                    >
                      {row.name}
                    </button>
                  </h2>
                  {row.editor.kind === 'role' ? (
                    <div className="flex items-center gap-1 text-xs text-ink-muted">
                      <span className="break-all font-mono">{row.identifier}</span>
                      <CopyButton iconOnly value={row.id} label="Copy ID" />
                    </div>
                  ) : (
                    <p
                      className={
                        row.editor.kind === 'mapping' &&
                        row.editor.value?.issuer !== data.status.trustedIssuer
                          ? 'mt-1 text-xs font-medium text-amber-800'
                          : 'mt-1 text-xs text-ink-muted'
                      }
                    >
                      {row.type}
                    </p>
                  )}
                </div>
                {row.status ? (
                  <Pill
                    status={row.warning ? 'warning' : row.status}
                    label={row.warning ? 'Enabled' : undefined}
                  />
                ) : (
                  <TagBadge label={row.type} />
                )}
              </div>
              <div className="flex-1 space-y-2 px-4 pb-3 text-xs">
                {row.description && (
                  <p className="line-clamp-2 [overflow-wrap:anywhere] text-ink-muted">
                    {row.description}
                  </p>
                )}
                {!!row.remainingConditions && (
                  <p className="font-medium">+{row.remainingConditions} more required</p>
                )}
                <dl className="surface-inset grid grid-cols-2 gap-x-3 gap-y-2 p-2.5 [overflow-wrap:anywhere]">
                  {row.facts.map(([key, value]) => (
                    <CardFact key={key} label={key}>
                      {value}
                    </CardFact>
                  ))}
                </dl>
                {row.warning && (
                  <p className="font-medium text-amber-800">Needs attention · {row.warning}</p>
                )}
                {row.details.length > 0 && (
                  <details>
                    <summary className="cursor-pointer font-medium">Details</summary>
                    <dl className="mt-2 space-y-2 [overflow-wrap:anywhere]">
                      <CardFact label="Identifier">
                        <span className="font-mono">{row.identifier}</span>
                        <CopyButton value={row.id} label="Copy ID" iconOnly />
                      </CardFact>
                      {row.details.map(([key, value]) => (
                        <CardFact key={key} label={key}>
                          {value}
                        </CardFact>
                      ))}
                    </dl>
                  </details>
                )}
                {row.editor.kind !== 'assignment' && (
                  <details>
                    <summary className="cursor-pointer font-medium">
                      Related assignments ({row.related.length})
                    </summary>
                    <div className="mt-2 space-y-2">
                      {row.related.map((a) => (
                        <div key={a.id} className="surface-inset p-3">
                          <p className="supporting-copy break-words">
                            {identityName(a, data, directory)} → {roleNames(a.roleIds, data)} →{' '}
                            {scopeName(a.scope, directory)}
                          </p>
                          <p className="supporting-copy">
                            {a.enabled
                              ? assignmentWarnings(a, data).join(' ') ||
                                'Enabled; policy checks apply'
                              : 'Disabled'}
                          </p>
                          <Button onClick={() => onEdit({ kind: 'assignment', value: a })}>
                            Edit assignment
                          </Button>
                          <Button onClick={() => onSimulate(a)}>Test access</Button>
                        </div>
                      ))}
                      {!row.related.length && (
                        <p className="supporting-copy">
                          No access is granted through this {row.editor.kind} yet.
                        </p>
                      )}
                    </div>
                  </details>
                )}
                {!row.protected && row.related.length > 0 && (
                  <p className="text-ink-muted">Remove related assignments before deleting.</p>
                )}
              </div>
              <footer className="flex flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-2">
                <span className="text-xs text-ink-muted">Version {row.version}</span>
                <div className="flex flex-wrap items-center gap-2">
                  {row.editor.kind === 'assignment' ? (
                    <Button onClick={() => onSimulate(row.editor.value as RoleAssignment)}>
                      Test access
                    </Button>
                  ) : (
                    <Button
                      onClick={() =>
                        onEdit({
                          kind: 'assignment',
                          initial:
                            row.editor.kind === 'role'
                              ? { roleIds: [row.id] }
                              : { mappingId: row.id },
                        })
                      }
                    >
                      Grant access
                    </Button>
                  )}
                  <Button
                    iconOnly
                    aria-label={row.protected ? 'View' : 'Edit'}
                    data-tooltip={row.protected ? 'View' : 'Edit'}
                    onClick={() => onEdit(row.editor)}
                  >
                    {row.protected ? (
                      <Eye aria-hidden="true" className="icon-inline" />
                    ) : (
                      <Pencil aria-hidden="true" className="icon-inline" />
                    )}
                  </Button>
                  {row.copy && (
                    <Button
                      iconOnly
                      aria-label="Copy"
                      data-tooltip="Copy role"
                      onClick={() => onEdit({ kind: 'role', copy: row.copy })}
                    >
                      <Copy aria-hidden="true" className="icon-inline" />
                    </Button>
                  )}
                  {!row.protected && (
                    <Button
                      iconOnly
                      variant="danger-outline"
                      aria-label="Delete"
                      data-tooltip="Delete"
                      disabled={row.related.length > 0}
                      onClick={() => onDelete(row.editor.kind, row.editor.value!)}
                    >
                      <Trash2 aria-hidden="true" className="icon-inline" />
                    </Button>
                  )}
                </div>
              </footer>
            </article>
          ))}
      </ServerListResults>
    </>
  )
}
