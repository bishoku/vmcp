import ManagementMCP from './ManagementMCP'
import Certificates from './Certificates'
import { settingsSections } from '../settings-sections'
import { useConfigurationChecks } from '../configuration-access'
import { Link, Navigate, useLocation } from 'react-router-dom'
import {
  useConfigurationPermissions,
  useConfigurationRows,
  ConfigurationFields,
  configurationCreate,
} from '../configuration-access'
import AdmissionSettingsPanel from '../AdmissionSettingsPanel'
import AuditSettingsPanel from '../AuditSettingsPanel'
import Button from '../Button'
import { TagBadge } from '../Badge'
import { filterItem } from '../search-filters'
import { SearchField, ActiveFilters, ResultCount } from '../SearchControls'
import DateTimeField from '../DateTimeField'
import Select from '../Select'
import { DataTable, LoadMore, RowActions } from '../DataTable'
import { useTableSort } from '../table-sorting'
import { FormField, FormScope, FormErrors } from '../FormField'
import { useFormValidation, slugError, slugInput, dateError } from '../form-validation'
import { useNotifications } from '../notifications'
import { EmptyState, LoadingState } from '../Feedback'
import { useConfirm } from '../confirmation'
import { useSources, source } from '../requests'
import { useDraft, useOperation } from '../interaction'
import TokenAccess, { type GrantForm } from '../authorization/TokenAccess'
import { useEffect, useState, useRef } from 'react'
import GitOps from './GitOps'
import {
  Ban,
  Clock3,
  Code2,
  Download,
  ArrowLeft,
  ChevronRight,
  KeyRound,
  Plus,
  RefreshCw,
  RotateCw,
  Server,
  Settings2,
  ShieldCheck,
  Trash2,
} from 'lucide-react'
import { api, type AdminToken } from '../api'
import { btn, input, primary } from '../styles'
import { fmt } from '../format'
import { DetailRow, ServerPanel, SummaryTile } from '../connections/ServerPanels'
import { ErrorBox, Modal, Pill, SecretModal } from '../ui'

const tokenState = (token: AdminToken) =>
  token.revokedAt || token.status === 'revoked'
    ? 'revoked'
    : token.status === 'expired' ||
        (token.expiresAt && new Date(token.expiresAt).getTime() <= Date.now())
      ? 'expired'
      : token.status

type Props = { role: 'viewer' | 'editor' | 'admin' | 'team' | 'custom' }
const bookmarks: Record<string, string> = {
  '#settings-overview': 'gateway',
  '#settings-credentials': 'tokens',
  '#settings-configuration': 'configuration',
}
export default function SettingsPage({ role }: Props) {
  const { pathname, hash } = useLocation()
  const path = pathname.replace(/\/+$/, '')
  const access = useConfigurationChecks(
    settingsSections.map(({ path }) => ({ method: 'GET', path })),
  )
  const visible = [
    ...settingsSections.filter((_, i) => access.allowed[i]),
    ...(role === 'admin'
      ? [
          {
            group: 'Access and security',
            to: '/settings/management-mcp',
            path: '/management-mcp',
            title: 'MCP for VMCP',
            description: 'Choose which read-only tools each role can use.',
            icon: Code2,
          },
        ]
      : []),
  ]
  if (path === '/settings' && bookmarks[hash])
    return <Navigate replace to={'/settings/' + bookmarks[hash]} />
  if (!access.ready)
    return (
      <div className="page-layout">
        <LoadingState label="Checking configuration access…" />
      </div>
    )
  const section = visible.find((s) => s.to === path)
  const back = (
    <Link to="/settings" className="inline-flex w-fit items-center gap-2 text-sm text-ink-muted">
      <ArrowLeft className="icon-inline" aria-hidden="true" />
      Settings
    </Link>
  )
  if (!visible.length || (path !== '/settings' && !section))
    return (
      <div className="page-layout">
        {path !== '/settings' && back}
        <h1 className="page-title">Settings unavailable</h1>
        <ErrorBox title="Configuration access denied">
          This section is unavailable or your permissions do not allow access.
        </ErrorBox>
      </div>
    )
  if (!section)
    return (
      <div className="page-layout">
        <header className="flex items-start gap-3">
          <span className="flex size-11 shrink-0 items-center justify-center rounded-xl bg-accent-50 text-accent-700">
            <Settings2 aria-hidden="true" className="icon-feature" />
          </span>
          <div>
            <h1 className="page-title">Settings</h1>
            <p className="page-description mt-1">
              Choose a section to view or change its settings.
            </p>
          </div>
        </header>
        <nav aria-label="Settings sections" className="grid gap-6 lg:grid-cols-2">
          {[...new Set(visible.map((s) => s.group))].map((group) => (
            <section key={group} className="min-w-0 space-y-3">
              <h2 className="section-title">{group}</h2>
              {visible
                .filter((s) => s.group === group)
                .map(({ to, title, description, icon: Icon, path }) => (
                  <Link
                    key={to}
                    to={to}
                    aria-labelledby={path.slice(1) + '-title'}
                    aria-describedby={path.slice(1) + '-description'}
                    className="surface-card surface-interactive panel-body flex items-center gap-3"
                  >
                    <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-accent-50 text-accent-700">
                      <Icon aria-hidden="true" className="icon-feature" />
                    </span>
                    <span className="min-w-0 flex-1">
                      <span id={path.slice(1) + '-title'} className="block text-sm font-semibold">
                        {title}
                      </span>
                      <span
                        id={path.slice(1) + '-description'}
                        className="mt-1 block text-sm text-ink-muted"
                      >
                        {description}
                      </span>
                    </span>
                    <ChevronRight
                      aria-hidden="true"
                      className="icon-control shrink-0 text-ink-muted"
                    />
                  </Link>
                ))}
            </section>
          ))}
        </nav>
      </div>
    )
  return (
    <div className="page-layout">
      {back}
      {section.to === '/settings/management-mcp' && <ManagementMCP />}
      {section.to === '/settings/certificates' && <Certificates />}
      {section.to === '/settings/tokens' && <Tokens role={role} />}
      {section.to === '/settings/configuration' && <GitOps />}
      {section.to === '/settings/gateway' && <Gateway role={role} />}
      {section.to === '/settings/runtime' && (
        <>
          <h1 className="page-title">Runtime protection</h1>
          <AdmissionSettingsPanel />
        </>
      )}
      {section.to === '/settings/audit' && (
        <>
          <h1 className="page-title">Audit capture &amp; masking</h1>
          <AuditSettingsPanel />
        </>
      )}
    </div>
  )
}
function Gateway({ role }: Props) {
  const { notify } = useNotifications()
  const [info, setInfo] = useState<{
    version: string
    configRevision: number
    tenantId?: string
  } | null>(null)
  const [error, setError] = useState('')
  const { load, loading, readError } = useSources(() => [
    source('Gateway information', api.info, setInfo),
  ])
  useEffect(() => {
    const timer = setTimeout(() => {
      void load()
    }, 0)
    return () => clearTimeout(timer)
  }, [load])
  const { busy, run } = useOperation()
  const downloadSpec = (format: 'json' | 'yaml') =>
    run(async () => {
      setError('')
      try {
        const blob = await api.downloadOpenAPI(format)
        const url = URL.createObjectURL(blob)
        const link = document.createElement('a')
        link.href = url
        link.download = `vmcp-openapi.${format}`
        document.body.appendChild(link)
        link.click()
        link.remove()
        notify({
          title: 'Download started',
          description: `OpenAPI specification · ${format.toUpperCase()}`,
        })
        setTimeout(() => URL.revokeObjectURL(url), 1000)
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e))
      }
    })

  return (
    <>
      <header className="flex flex-wrap items-start justify-between gap-4">
        <h1 className="page-title">Gateway and API</h1>
        <button
          className={btn}
          disabled={loading || busy}
          onClick={() => {
            setError('')
            void load()
          }}
        >
          <RefreshCw aria-hidden="true" className={`icon-inline ${loading ? 'motion-spin' : ''}`} />
          Refresh
        </button>
      </header>
      {loading && <LoadingState label="Loading gateway information…" compact />}
      {readError && (
        <ErrorBox title="Saved data could not be loaded" onRetry={load} busy={loading}>
          {readError}
        </ErrorBox>
      )}
      {error && <ErrorBox>{error}</ErrorBox>}
      <div className="grid items-start layout-grid xl:grid-cols-2">
        <ServerPanel
          title="Gateway information"
          description="Version, tenant and saved configuration metadata"
          icon={Server}
        >
          <dl className="divide-y divide-line panel-inset">
            <DetailRow label="Version">{info?.version ?? '—'}</DetailRow>
            <DetailRow label="Tenant">
              <span className="break-all font-mono">
                {info ? (info.tenantId ?? 'default') : '—'}
              </span>
            </DetailRow>
            <DetailRow label="Config revision">{info?.configRevision ?? '—'}</DetailRow>
            <DetailRow label="Signed-in role">{role}</DetailRow>
          </dl>
        </ServerPanel>
        <ServerPanel
          title="Control plane API"
          description="OpenAPI 3.1 specification for this server version"
          icon={Code2}
          footer="Downloads use the authenticated control-plane API."
        >
          <div className="space-y-4 panel-body">
            <p className="text-xs leading-relaxed text-ink-muted">
              Manage upstream MCP servers, virtual servers and gateway configuration through the
              API. Download the specification for your integrations.
            </p>
            <div className="flex flex-wrap gap-2">
              <button className={btn} disabled={busy} onClick={() => void downloadSpec('json')}>
                <Download aria-hidden="true" className="icon-inline" />
                Download OpenAPI JSON
              </button>
              <button className={btn} disabled={busy} onClick={() => void downloadSpec('yaml')}>
                <Download aria-hidden="true" className="icon-inline" />
                Download OpenAPI YAML
              </button>
            </div>
          </div>
        </ServerPanel>
      </div>
    </>
  )
}
const level = (scope: string) => (scope === 'admin' ? 'Full access' : 'Restricted access')
function Tokens({ role }: Props) {
  const grants = useRef<GrantForm>(null)
  const [accessDirty, setAccessDirty] = useState(false),
    [savingAccess, setSavingAccess] = useState(false)
  const { notify } = useNotifications()
  const confirm = useConfirm()
  const access = useConfigurationPermissions('control_tokens', '', [
    'create',
    'access.update',
    'constraints.update',
  ])
  const canManage = access.can('create') && access.can('access.update')
  const [tokens, setTokens] = useState<AdminToken[]>([])
  const [error, setError] = useState('')
  const [query, setQuery] = useState('')
  const [scope, setScope] = useState('')
  const [status, setStatus] = useState('')
  const [limit, setLimit] = useState(50)
  const [selected, setSelected] = useState<AdminToken | null>(null)
  const [form, setForm, resetForm, , dirty] = useDraft<{
    slug: string
    description: string
    scope: 'admin' | 'read'
    expiresAt: string
  } | null>(null, (f) => (f ? 'new' : null))
  const validation = useFormValidation()
  const [secret, setSecret] = useState<{ title: string; value: string } | null>(null)

  const { load, loading, readError } = useSources(() => [
    source('Admin tokens', api.listAdminTokens, setTokens),
  ])
  useEffect(() => {
    const timer = setTimeout(() => {
      void load()
    }, 0)
    return () => clearTimeout(timer)
  }, [load])

  const act = (fn: () => Promise<unknown>, title: string) =>
    run(async () => {
      try {
        setError('')
        await fn()
        notify({ title })
        await load()
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e))
      }
    })

  const { busy, run } = useOperation()
  const create = () =>
    run(async () => {
      if (!form || !canManage) return
      setError('')
      if (
        !validation.check({
          slug: slugError(form.slug),
          description:
            form.description.length > 1000 ? 'Use 1,000 characters or fewer.' : undefined,
          expiresAt: dateError(form.expiresAt),
        })
      )
        return
      try {
        const batch =
          form.scope === 'read' && grants.current?.hasRows ? grants.current.changes() : undefined
        if (batch === null) {
          validation.check({ assignments: 'Complete or remove unfinished assignments.' })
          return
        }
        if (
          form.scope === 'read' &&
          !batch &&
          !(await confirm(
            'Create without roles? This token cannot access protected resources until an administrator assigns roles.',
          ))
        )
          return
        const body = {
          ...form,
          ...(batch ? { assignments: batch.add, roleVersions: batch.roleVersions } : {}),
          expiresAt: form.expiresAt ? new Date(form.expiresAt).toISOString() : null,
        }
        const r = await api.createAdminToken(
          configurationCreate(body, { expiresAt: 'constraints.update' }, access.can),
        )
        setSecret({ title: 'Admin token created', value: r.token })
        notify({ title: 'Admin token created', description: form.slug })
        resetForm(null)
        validation.reset()
        await load()
      } catch (e) {
        validation.fail(e)
      }
    })

  const shown = tokens.filter(
    (token) =>
      (!scope || token.scope === scope) &&
      (!status || tokenState(token) === status) &&
      `${token.slug} ${token.description} ${token.tokenPrefix}`
        .toLowerCase()
        .includes(query.toLowerCase()),
  )
  const sorting = useTableSort(shown, {
    Token: (t) => t.slug,
    'Access level': (t) => t.scope,
    Expiry: (t) => (t.expiresAt ? Date.parse(t.expiresAt) : null),
    'Last used': (t) => (t.lastUsedAt ? Date.parse(t.lastUsedAt) : null),
    Status: (t) => tokenState(t),
  })
  const visibleRows = sorting.rows.slice(0, limit)
  const rowCan = useConfigurationRows(
    'control_tokens',
    visibleRows.map((token) => token.slug),
    ['rotate', 'revoke', 'delete'],
  )

  return (
    <ConfigurationFields.Provider
      value={(field) => field !== 'expiresAt' || access.can('constraints.update')}
    >
      <FormScope validation={validation}>
        <div className="layout-stack">
          {loading && <LoadingState label="Loading tokens…" compact />}
          {readError && (
            <ErrorBox title="Saved data could not be loaded" onRetry={load} busy={loading}>
              {readError}
            </ErrorBox>
          )}
          {error && <ErrorBox>{error}</ErrorBox>}
          <section aria-label="Admin token management" className="layout-stack">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div>
                <h1 className="page-title">Admin API tokens</h1>
                <p className="section-description mt-1 text-sm text-ink-muted">
                  Credentials for integrations that manage vMCP through the control-plane API.
                </p>
              </div>
              <div className="flex flex-wrap gap-2">
                <button
                  className={btn}
                  disabled={loading || busy}
                  onClick={() => {
                    setError('')
                    void load()
                  }}
                >
                  <RefreshCw
                    aria-hidden="true"
                    className={`icon-inline ${loading ? 'motion-spin' : ''}`}
                  />
                  Refresh list
                </button>
                {canManage && (
                  <button
                    className={primary}
                    disabled={busy}
                    onClick={() => {
                      validation.reset()
                      setError('')
                      setForm({ slug: '', description: '', scope: 'read', expiresAt: '' })
                    }}
                  >
                    <Plus aria-hidden="true" className="icon-control" />
                    New token
                  </button>
                )}
              </div>
            </div>
            <ServerPanel
              title="Stored tokens"
              description={`${tokens.length} saved credentials · secret values cannot be read back`}
              icon={KeyRound}
              footer={
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <span>
                    {Math.min(limit, shown.length)} of {shown.length} matching tokens shown
                  </span>
                  <span>
                    {canManage
                      ? 'Restricted tokens use assigned roles.'
                      : 'Creation, rotation and revocation require their separate permissions.'}
                  </span>
                </div>
              }
            >
              <div className="flex flex-wrap gap-3 border-b border-line panel-body">
                <SearchField
                  label="Search admin tokens"
                  value={query}
                  onChange={(value) => {
                    setQuery(value)
                    setLimit(50)
                  }}
                  placeholder="Search token, purpose or prefix"
                  className="relative w-full sm:max-w-sm"
                />
                <Select
                  aria-label="Admin token scope"
                  className={`${input} w-full sm:w-40`}
                  value={scope}
                  onChange={(e) => {
                    setScope(e.target.value)
                    setLimit(50)
                  }}
                >
                  <option value="">All access levels</option>
                  <option value="read">Restricted access</option>
                  <option value="admin">Full access</option>
                </Select>
                <Select
                  aria-label="Admin token status"
                  className={`${input} w-full sm:w-40`}
                  value={status}
                  onChange={(e) => {
                    setStatus(e.target.value)
                    setLimit(50)
                  }}
                >
                  <option value="">All statuses</option>
                  {['active', 'expired', 'revoked'].map((state) => (
                    <option key={state} value={state}>
                      {state[0].toUpperCase() + state.slice(1)}
                    </option>
                  ))}
                </Select>
              </div>
              <ActiveFilters
                className="border-b border-line panel-footer"
                label="Active tokens filters"
                items={[
                  filterItem('Search', query, () => {
                    setQuery('')
                    setLimit(50)
                  }),
                  filterItem('Access level', scope ? level(scope) : '', () => {
                    setScope('')
                    setLimit(50)
                  }),
                  filterItem('Status', status, () => {
                    setStatus('')
                    setLimit(50)
                  }),
                ]}
                onReset={() => {
                  setQuery('')
                  setScope('')
                  setStatus('')
                  setLimit(50)
                }}
              >
                <ResultCount
                  matched={shown.length}
                  total={tokens.length}
                  noun="tokens"
                  busy={loading}
                  note={readError ? 'last loaded configuration' : undefined}
                />
              </ActiveFilters>
              <DataTable
                caption="Configured admin API tokens"
                columns={['Token', 'Access level', 'Expiry', 'Last used', 'Status', 'Actions']}
                sorting={sorting}
                actions={5}
                minWidth={840}
              >
                {visibleRows.map((token) => (
                  <tr key={token.slug} className="border-t border-line hover:bg-canvas/50">
                    <td className="max-w-60 px-4 py-4">
                      <button
                        className="break-all text-left text-sm font-medium text-accent-700 hover:underline"
                        onClick={() => setSelected(token)}
                      >
                        {token.slug}
                      </button>
                      <p className="mt-1 font-mono text-[11px] text-ink-muted">
                        {token.tokenPrefix}…
                      </p>
                      {token.description && (
                        <p className="mt-1 break-words text-xs text-ink-muted">
                          {token.description}
                        </p>
                      )}
                    </td>
                    <td className="px-4 py-4">
                      <TagBadge label={level(token.scope)} />
                    </td>
                    <td className="whitespace-nowrap px-4 py-4 text-xs text-ink-muted">
                      {token.expiresAt ? fmt(token.expiresAt) : 'No expiry'}
                    </td>
                    <td className="whitespace-nowrap px-4 py-4 text-xs text-ink-muted">
                      {token.lastUsedAt ? fmt(token.lastUsedAt) : 'Not recorded'}
                    </td>
                    <td className="px-4 py-4">
                      <Pill status={tokenState(token)} />
                    </td>
                    <td className="px-4 py-4">
                      {
                        <RowActions label={`Actions for ${token.slug}`}>
                          <button
                            className={`${btn} action-icon`}
                            disabled={busy || !rowCan(token.slug, 'rotate')}
                            aria-label="Rotate"
                            data-tooltip="Rotate token"
                            onClick={async () =>
                              (await confirm(
                                `Rotate "${token.slug}"? The old secret stops working. Existing roles are retained and may become active again.`,
                              )) &&
                              act(async () => {
                                const result = await api.rotateAdminToken(token.slug, token.version)
                                setSecret({ title: 'Token rotated', value: result.token })
                              }, 'Admin token rotated')
                            }
                          >
                            <RotateCw aria-hidden="true" className="icon-inline" />
                          </button>
                          {tokenState(token) !== 'revoked' && (
                            <button
                              className={`${btn} action-danger-outline action-icon`}
                              disabled={busy || !rowCan(token.slug, 'revoke')}
                              aria-label="Revoke"
                              data-tooltip="Revoke token"
                              onClick={async () =>
                                (await confirm(`Revoke "${token.slug}"?`)) &&
                                act(
                                  () => api.revokeAdminToken(token.slug, token.version),
                                  'Admin token revoked',
                                )
                              }
                            >
                              <Ban aria-hidden="true" className="icon-inline text-amber-700" />
                            </button>
                          )}
                          <button
                            className={`${btn} action-danger-outline action-icon`}
                            disabled={busy || !rowCan(token.slug, 'delete')}
                            aria-label="Delete"
                            data-tooltip="Delete token"
                            onClick={async () =>
                              (await confirm(`Delete "${token.slug}"?`)) &&
                              act(
                                () => api.deleteAdminToken(token.slug, token.version),
                                'Admin token deleted',
                              )
                            }
                          >
                            <Trash2 aria-hidden="true" className="icon-inline text-red-600" />
                          </button>
                        </RowActions>
                      }
                    </td>
                  </tr>
                ))}
              </DataTable>
              {!loading && shown.length === 0 && (
                <EmptyState
                  icon={KeyRound}
                  title={
                    tokens.length
                      ? 'No matching admin tokens'
                      : readError.includes('Admin tokens:')
                        ? 'Admin tokens unavailable'
                        : 'No admin tokens'
                  }
                  description={
                    tokens.length
                      ? 'Try another search, scope or status.'
                      : readError.includes('Admin tokens:')
                        ? 'Refresh the list to retry.'
                        : 'Bootstrap credentials are managed separately in deployment configuration.'
                  }
                />
              )}
              <LoadMore
                shown={Math.min(limit, shown.length)}
                total={shown.length}
                noun="tokens"
                label="Show 50 more tokens"
                onLoad={() => setLimit((n) => n + 50)}
              />
            </ServerPanel>
          </section>
          {selected && (
            <Modal
              size="wide"
              title={selected.slug}
              busy={savingAccess}
              hasUnsavedChanges={accessDirty}
              onClose={() => {
                setAccessDirty(false)
                setSelected(null)
              }}
            >
              <div className="layout-stack">
                <p className="text-sm text-ink-muted">
                  {selected.description || 'No description provided.'}
                </p>
                <div className="grid gap-3 sm:grid-cols-3">
                  <SummaryTile
                    label="Access level"
                    value={level(selected.scope)}
                    detail={
                      selected.scope === 'read'
                        ? 'Assigned permissions'
                        : 'Full control-plane access'
                    }
                    icon={ShieldCheck}
                  />
                  <SummaryTile
                    label="Credential status"
                    value={tokenState(selected)}
                    detail="Expiry and revocation are enforced"
                    icon={KeyRound}
                  />
                  <SummaryTile
                    label="Expiry"
                    value={
                      <span className="text-sm">
                        {selected.expiresAt ? fmt(selected.expiresAt) : 'No expiry'}
                      </span>
                    }
                    detail="Configured token lifetime"
                    icon={Clock3}
                  />
                </div>
                <ServerPanel
                  headingLevel={3}
                  title="Token metadata"
                  description="Stored metadata only · secret values remain write-only"
                  icon={KeyRound}
                >
                  <dl className="divide-y divide-line panel-inset">
                    <DetailRow label="Prefix">
                      <span className="font-mono">{selected.tokenPrefix}…</span>
                    </DetailRow>
                    <DetailRow label="Created">{fmt(selected.createdAt)}</DetailRow>
                    <DetailRow label="Last used">
                      {selected.lastUsedAt ? fmt(selected.lastUsedAt) : 'Not recorded'}
                    </DetailRow>
                    <DetailRow label="Version">{selected.version}</DetailRow>
                    {selected.revokedAt && (
                      <DetailRow label="Revoked">{fmt(selected.revokedAt)}</DetailRow>
                    )}
                  </dl>
                </ServerPanel>
                {role === 'admin' && (
                  <TokenAccess token={selected} onDirty={setAccessDirty} onBusy={setSavingAccess} />
                )}
                <p className="text-xs text-ink-muted">
                  Admin API tokens authenticate control-plane integrations. Use agent keys or OAuth
                  access tokens to connect to virtual-server endpoints.
                </p>
              </div>
            </Modal>
          )}
          {form && (
            <Modal
              size="wide"
              busy={busy}
              title="New admin token"
              hasUnsavedChanges={dirty}
              onClose={() => setForm(null)}
            >
              <FormErrors validation={validation} />
              <p className="mb-5 text-sm text-ink-muted">
                Create a control-plane credential. The secret will be shown once after creation.
              </p>
              <div className="grid items-start layout-grid md:grid-cols-2">
                <ServerPanel
                  headingLevel={3}
                  title="Token details"
                  description="Name and purpose of this integration"
                  icon={KeyRound}
                >
                  <div className="space-y-4 panel-body">
                    <FormField
                      name="slug"
                      label="Name"
                      required
                      hint="Use up to 63 lowercase letters, numbers or hyphens. Underscores become hyphens."
                    >
                      <input
                        className={`${input} mt-2`}
                        value={form.slug}
                        onChange={(e) => setForm({ ...form, slug: slugInput(e.target.value) })}
                        placeholder="ci-pipeline"
                      />
                    </FormField>
                    <FormField
                      name="description"
                      label="Description"
                      hint="Optional. Explain the purpose in up to 1,000 characters."
                    >
                      <input
                        className={`${input} mt-2`}
                        value={form.description}
                        onChange={(e) => setForm({ ...form, description: e.target.value })}
                      />
                    </FormField>
                  </div>
                </ServerPanel>
                <ServerPanel
                  headingLevel={3}
                  title="Access & lifetime"
                  description="Choose the access level and optional expiry"
                  icon={ShieldCheck}
                >
                  <div className="space-y-4 panel-body">
                    <FormField
                      name="scope"
                      label="Access level"
                      required
                      help="Restricted access uses assigned roles. Full access grants platform administration. Use agent credentials for virtual-server endpoints."
                      hint="Access level cannot be changed here after creation."
                    >
                      <Select
                        className={`${input} mt-2`}
                        value={form.scope}
                        onChange={async (e) => {
                          const scope = e.target.value as 'admin' | 'read'
                          if (
                            scope === 'admin' &&
                            grants.current?.hasRows &&
                            !(await confirm('Discard role assignments and grant full access?'))
                          )
                            return
                          setForm({ ...form, scope })
                        }}
                      >
                        <option value="read">Restricted access</option>
                        <option disabled={role !== 'admin'} value="admin">
                          Full access
                        </option>
                      </Select>
                    </FormField>
                    <p className="text-xs leading-relaxed text-ink-muted">
                      {form.scope === 'read'
                        ? 'Only assigned roles grant resource access.'
                        : 'Full access includes role management and credential changes.'}
                    </p>
                    <DateTimeField
                      name="expiresAt"
                      label="Expires at"
                      value={form.expiresAt}
                      onChange={(value) => setForm({ ...form, expiresAt: value })}
                    />
                  </div>
                </ServerPanel>
              </div>
              {form.scope === 'read' && role === 'admin' && (
                <div className="mt-4">
                  <TokenAccess ref={grants} />
                </div>
              )}
              <div className="mt-6 flex justify-end gap-2 border-t border-line pt-4">
                <button className={btn} onClick={() => setForm(null)}>
                  Cancel
                </button>
                <Button variant="primary" loading={busy} disabled={busy} onClick={create}>
                  Create
                </Button>
              </div>
            </Modal>
          )}
          {secret && (
            <SecretModal
              title={secret.title}
              secret={secret.value}
              onClose={() => setSecret(null)}
            />
          )}
        </div>
      </FormScope>
    </ConfigurationFields.Provider>
  )
}
