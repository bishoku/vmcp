import { useOpenRequest } from '../useOpenRequest'
import { Locked, Impact } from '../ChangeRequests'
import { ReviewClosed, requiresReview } from '../changes'
import { slugFromName } from '../form-validation'
import { UpstreamTabs } from './UpstreamViews'
import { useUpstreamView } from './upstream-view'
import { useState, useEffect, useRef } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { api, type CompositeDraft, type CompositeOptions, type Team, type Upstream } from '../api'
import { useConfigurationChecks } from '../configuration-access'
import { useConfirm, discardConfirmation } from '../confirmation'
import { useDraft, useOperation } from '../interaction'
import { optionalSource, source, useSources } from '../requests'
import { btn, input } from '../styles'
import { ErrorBox } from '../ui'
import { Boxes, Cable, Wrench, Server, RefreshCw, Link2 } from 'lucide-react'
import Button from '../Button'
import Select from '../Select'
import { Checkbox, Switch } from '../SelectionControls'
import { FormField } from '../FormField'
import { ServerPanel, SummaryTile, DetailRow } from '../connections/ServerPanels'
import ServerHeader from '../connections/ServerHeader'
import EditorSaveBar from '../connections/EditorSaveBar'
import ConfigurationGroup from '../connections/ConfigurationGroup'
import { DataTable } from '../DataTable'
import { LoadingState } from '../Feedback'
import { useNotifications } from '../notifications'
import { ToolSchemas, TeamField } from './composite-ui'
import { problem } from './composite-errors'

type Definition = CompositeDraft['definition']
type Binding = Definition['tools'][number]['bindings'][number]
function Mapping({
  tool,
  binding: b,
  targets,
  change,
}: {
  tool: string
  binding: Binding
  targets: CompositeOptions['targets']
  change: (b: Binding) => void
}) {
  const ops = targets.find((x) => x.upstream === b.upstream)?.operations ?? []
  return (
    <div className="grid items-end gap-3 border-t border-line py-3 md:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_minmax(0,2fr)]">
      <div className="min-w-0 py-2">
        <p className="meta-copy">Dependency</p>
        <strong className="break-all text-sm">{b.dependency}</strong>
      </div>
      <FormField name="upstream" label="REST upstream">
        <Select
          aria-label={`REST upstream for ${b.dependency} in ${tool}`}
          disabled={!targets.length}
          required
          className={input}
          value={b.upstream}
          onChange={(e) => change({ ...b, upstream: e.target.value, operation: '' })}
        >
          <option value="">Select upstream</option>
          {b.upstream && !targets.some((x) => x.upstream === b.upstream) && (
            <option disabled value={b.upstream}>
              {b.upstream} (unavailable)
            </option>
          )}
          {targets.map((x) => (
            <option key={x.upstream}>{x.upstream}</option>
          ))}
        </Select>
      </FormField>
      <FormField name="operation" label="REST operation">
        <Select
          aria-label={`Operation for ${b.dependency} in ${tool}`}
          required
          disabled={!ops.length}
          className={input}
          value={b.operation}
          onChange={(e) => change({ ...b, operation: e.target.value })}
        >
          <option value="">{b.upstream ? 'Select operation' : 'Choose upstream first'}</option>
          {b.operation && !ops.includes(b.operation) && (
            <option disabled value={b.operation}>
              {b.operation} (unavailable)
            </option>
          )}
          {ops.map((x) => (
            <option key={x}>{x}</option>
          ))}
        </Select>
      </FormField>
    </div>
  )
}

export function CompositeEditor({
  saved,
  close,
  onSaved,
  onPartial,
  canMap = true,
  canToggle = false,
}: {
  saved?: CompositeDraft
  close?: () => void
  canMap?: boolean
  canToggle?: boolean
  onPartial?: (d: CompositeDraft) => void
  onSaved?: (d: CompositeDraft) => void
}) {
  const navigate = useNavigate()
  const confirm = useConfirm()
  const form = useRef<HTMLFormElement>(null)
  const { busy, run } = useOperation()
  const [enabled, setEnabled, resetEnabled, , activationChanged] = useDraft(
    saved?.enabled ?? false,
    () => saved?.definition.slug,
  )
  const [customSlug, setCustomSlug] = useState(false)
  const [manualTeam, setManualTeam] = useState('')
  const [d, set, reset, , dirty] = useDraft<Definition>(
    saved?.definition ?? { slug: '', name: '', pluginId: '', tools: [] },
    () => saved?.version,
  )
  const [teams, setTeams] = useState<Team[]>([]),
    [error, fail] = useState(''),
    [retry, reload] = useState(0)
  const [choices, choose] = useState<{ scope: string; data?: CompositeOptions; error?: string }>()
  const scope = d.ownerTeam ?? '',
    slug = saved?.definition.slug ?? ''
  const { load, readError } = useSources(() =>
    saved ? [] : [optionalSource('Teams', async (s) => (await api.teams(s)).items, setTeams, [])],
  )
  useEffect(() => {
    void load()
  }, [load])
  useEffect(() => {
    const c = new AbortController()
    if (!canMap) return
    void api
      .compositeOptions(slug, scope, c.signal)
      .then((data) => {
        if (!c.signal.aborted) choose({ scope, data })
      })
      .catch((e) => {
        if (!c.signal.aborted) choose({ scope, error: problem(e) })
      })
    return () => c.abort()
  }, [scope, slug, retry, canMap])
  const current = choices?.scope === scope ? choices : undefined
  const options = current?.data
  const plugin = options?.items.find((x) => x.id === d.pluginId)
  const targets = options?.targets ?? []
  const mapped = (b: Binding) =>
    targets.some((x) => x.upstream === b.upstream && x.operations.includes(b.operation))
  const bindings = d.tools.flatMap((t) => t.bindings)
  const remaining = bindings.filter((b) => !mapped(b)).length
  const unavailable = d.tools.filter((t) => !plugin?.tools.some((x) => x.name === t.name))
  const blocked =
    manualTeam.trim() && manualTeam.trim() !== scope
      ? 'Apply the team identifier or clear it.'
      : !d.slug.trim() || !d.name.trim()
        ? 'Enter an identifier and name.'
        : !plugin
          ? 'Select an available plugin version.'
          : unavailable.length
            ? 'Remove unavailable tools or choose another version.'
            : !d.tools.length
              ? 'Select at least one tool.'
              : remaining
                ? `Map ${remaining} remaining ${remaining === 1 ? 'dependency' : 'dependencies'}.`
                : ''
  const writeMappings = canMap && (!saved || dirty || (!activationChanged && !!saved.needsReview))
  const valid =
    (!dirty || canMap) &&
    (!activationChanged || canToggle) &&
    (!writeMappings || !blocked) &&
    (writeMappings || activationChanged)
  const impact = activationChanged
    ? enabled
      ? 'Each gateway must have a positive VMCP_COMPOSITE_MEMORY_MIB budget and prepare the selected tools before serving them.'
      : 'Disabling withdraws this upstream’s tools from virtual servers.'
    : ''
  const detail =
    writeMappings && blocked
      ? blocked
      : activationChanged
        ? impact
        : !saved
          ? 'New composite upstreams start disabled. Enable the upstream after saving.'
          : writeMappings
            ? 'Save pins the current REST contracts. Removed tools disappear from discovery.'
            : 'Change a setting to save this draft.'
  async function changeSelection(ownerTeam: string, pluginId: string) {
    if (
      d.tools.length &&
      !(await confirm({
        title: 'Clear selected tools?',
        description:
          'Changing the owner or package clears the mappings in this form. Saved mappings stay unchanged until you save.',
        confirmLabel: 'Clear mappings',
        tone: 'warning',
      }))
    )
      return
    if (ownerTeam !== scope) choose(undefined)
    setManualTeam('')
    set({ ...d, ownerTeam: ownerTeam || undefined, pluginId, tools: [] })
  }
  async function cancel(toList = false) {
    if ((dirty || activationChanged) && !(await confirm(discardConfirmation))) return
    reset(d)
    resetEnabled(enabled)
    if (toList || !close) navigate('/upstreams')
    else close()
  }
  async function save() {
    if (!valid || busy) return
    if (
      activationChanged &&
      !(await confirm({
        title: (enabled ? 'Enable' : 'Disable') + ' upstream “' + d.name + '”?',
        description:
          impact +
          ' Visible virtual server selections: ' +
          (saved?.selections?.length ?? 0) +
          '.' +
          (writeMappings
            ? ' Availability and mappings are saved separately. ' +
              (enabled ? 'Mappings are saved first.' : 'The upstream is disabled first.')
            : ''),
        confirmLabel: enabled ? 'Enable upstream' : 'Disable upstream',
        tone: enabled ? 'warning' : 'danger',
      }))
    )
      return
    fail('')
    if (requiresReview() && activationChanged && writeMappings) {
      fail('Submit mappings and availability separately.')
      return
    }
    let submitted = false
    let latest = saved,
      partial = ''
    await run(async () => {
      async function activation() {
        if (!latest) return
        const result = await api.patchUpstream(latest.definition.slug, { enabled }, latest.version)
        latest = { ...latest, enabled: result.enabled, version: result.version }
        resetEnabled(result.enabled)
        partial = 'Availability saved. '
      }
      try {
        if (activationChanged && !enabled) await activation()
        if (writeMappings) {
          latest = await api.saveComposite(d, latest?.version)
          reset(latest.definition)
          partial = 'Mappings saved. '
        }
        if (activationChanged && enabled) await activation()
      } catch (e) {
        if (e instanceof ReviewClosed) {
          latest = undefined
          if (e.submitted) {
            reset(d)
            resetEnabled(enabled)
            submitted = true
          }
          return
        }
        if (partial && latest) onPartial?.(latest)
        fail(partial + problem(e))
        document.getElementById('main-content')?.scrollTo?.({ top: 0 })
        latest = undefined
      }
    })
    if (submitted) {
      navigate('/upstreams')
      return
    }
    if (!latest) return
    if (onSaved) onSaved(latest)
    else navigate('/upstreams/' + encodeURIComponent(latest.definition.slug), { replace: true })
  }
  return (
    <form
      ref={form}
      className="page-layout"
      noValidate={!writeMappings}
      onSubmit={(e) => {
        e.preventDefault()
        void save()
      }}
    >
      <ServerHeader
        slug={saved?.definition.slug}
        title={saved?.definition.name ?? 'Add composite REST'}
        description={
          saved?.definition.description ||
          'Choose a plugin version and map its tools to REST operations.'
        }
        version={saved?.version}
        enabled={enabled}
        editing
        canEdit
        busy={busy}
        close={() => void cancel(true)}
      />
      {saved && !requiresReview() && <Impact slug={saved.definition.slug} />}
      <EditorSaveBar
        status={saved ? 'Editing draft of saved version ' + saved.version : 'New upstream draft'}
        detail={detail}
        busy={busy}
        disabled={!valid}
        onSave={() => form.current?.requestSubmit()}
        onCancel={() => void cancel()}
      />
      {error && <ErrorBox>{error}</ErrorBox>}
      {saved && (
        <Switch
          label="Enabled"
          description="Changes require confirmation when you save. Disabling removes this upstream’s tools from discovery."
          checked={enabled}
          disabled={!canToggle || busy}
          onChange={(e) => setEnabled(e.target.checked)}
        />
      )}
      {canMap && (
        <fieldset disabled={busy} className="min-w-0 space-y-5">
          <ServerPanel
            title="Upstream details"
            description="Identify this composite upstream and choose its owner."
            icon={Cable}
          >
            <div className="panel-body grid items-start gap-5 sm:grid-cols-2">
              <FormField name="name" label="Name" required>
                <input
                  className={input}
                  required
                  maxLength={120}
                  value={d.name}
                  onChange={(e) =>
                    set({
                      ...d,
                      name: e.target.value,
                      ...(!saved && !customSlug && { slug: slugFromName(e.target.value) }),
                    })
                  }
                />
              </FormField>
              <FormField name="slug" label="Identifier" required>
                <input
                  className={input}
                  required
                  disabled={!!saved}
                  value={d.slug}
                  onChange={(e) => {
                    setCustomSlug(e.target.value !== '')
                    set({ ...d, slug: e.target.value })
                  }}
                />
              </FormField>
              <FormField name="description" className="sm:col-span-2" label="Description">
                <textarea
                  className={input}
                  maxLength={1000}
                  value={d.description ?? ''}
                  onChange={(e) => set({ ...d, description: e.target.value })}
                />
              </FormField>
              <TeamField
                teams={teams}
                value={scope}
                disabled={!!saved}
                onChange={(team) => void changeSelection(team, '')}
              />
              {!saved && (
                <details className="sm:col-span-2">
                  <summary className="cursor-pointer text-xs text-accent-700">
                    Use a team identifier outside the visible list
                  </summary>
                  <div className="mt-2 flex flex-wrap items-end gap-2">
                    <label>
                      Team identifier
                      <input
                        className={input}
                        value={manualTeam}
                        onChange={(e) => setManualTeam(e.target.value)}
                      />
                    </label>
                    <button
                      type="button"
                      className={btn}
                      disabled={!manualTeam.trim() || manualTeam.trim() === scope}
                      onClick={() => void changeSelection(manualTeam.trim(), '')}
                    >
                      Apply team
                    </button>
                  </div>
                </details>
              )}
            </div>
          </ServerPanel>
          <ServerPanel
            title="Plugin version"
            description="Changing the owner or version clears the tool selections and mappings in this draft."
            icon={Boxes}
          >
            <div className="panel-body space-y-3">
              <FormField name="pluginId" label="Plugin version" required>
                <Select
                  className={input}
                  required
                  disabled={!options?.items.length}
                  value={d.pluginId}
                  onChange={(e) => void changeSelection(scope, e.target.value)}
                >
                  <option value="">Select a version</option>
                  {d.pluginId && !plugin && (
                    <option value={d.pluginId} disabled>
                      Saved version unavailable
                    </option>
                  )}
                  {options?.items.map((x) => (
                    <option key={x.id} value={x.id}>
                      {x.name} · {x.version} · {x.sha256.slice(0, 12)}
                    </option>
                  ))}
                </Select>
              </FormField>
              {plugin && (
                <details className="text-xs">
                  <summary className="cursor-pointer text-accent-700">Package digest</summary>
                  <code className="mt-2 block break-all">SHA-256 {plugin.sha256}</code>
                </details>
              )}
              {readError && <ErrorBox onRetry={load}>{readError}</ErrorBox>}
              {current?.error ? (
                <ErrorBox onRetry={() => reload(retry + 1)}>{current.error}</ErrorBox>
              ) : !options ? (
                <p role="status">Loading eligible versions and operations…</p>
              ) : !options.items.length ? (
                <p>
                  No enabled versions are available for this scope. Ask an administrator to upload
                  or enable a matching package.
                </p>
              ) : null}
            </div>
          </ServerPanel>
          {plugin && (
            <ServerPanel
              title="Tools and dependencies"
              description="Select the tools to expose. Map every dependency, including conditional calls, to a REST operation."
              icon={Wrench}
              actions={
                <span className="text-xs text-ink-muted" aria-live="polite">
                  {d.tools.length} selected · {bindings.length - remaining} of {bindings.length}{' '}
                  mapped
                </span>
              }
            >
              <div className="panel-body space-y-4">
                {!targets.length && bindings.length > 0 && (
                  <p role="status" className="surface-inset p-3 text-sm">
                    No eligible REST operations in this scope. Check upstream ownership, access and
                    read-only settings.
                  </p>
                )}
                <details
                  open={(!targets.length && bindings.length > 0) || undefined}
                  className="supporting-copy text-ink-muted"
                >
                  <summary className="cursor-pointer text-accent-700">
                    Which REST operations can I use?
                  </summary>
                  <p className="mt-2">
                    Choose an accessible, enabled GET marked read-only on the REST operation. An
                    effective Not read-only override or a requirement for identity, step-up or
                    approval excludes the operation.
                  </p>
                </details>
                {unavailable.map((t) => (
                  <div
                    key={t.name}
                    className="flex flex-wrap items-center justify-between gap-2 text-sm"
                  >
                    {t.name} is unavailable.
                    <Button onClick={() => set({ ...d, tools: d.tools.filter((x) => x !== t) })}>
                      Remove unavailable tool
                    </Button>
                  </div>
                ))}
                {plugin.tools.map((tool) => {
                  const selected = d.tools.find((t) => t.name === tool.name)
                  return (
                    <section
                      key={tool.name}
                      className="min-w-0 space-y-3 rounded-xl border border-line p-4"
                    >
                      <Checkbox
                        variant="plain"
                        label={tool.name}
                        description={tool.description}
                        end={
                          <span className="text-xs text-ink-muted">
                            {selected ? selected.bindings.filter(mapped).length + ' / ' : ''}
                            {tool.dependencies.length}{' '}
                            {selected
                              ? 'mapped'
                              : tool.dependencies.length === 1
                                ? 'dependency'
                                : 'dependencies'}
                          </span>
                        }
                        checked={!!selected}
                        onChange={(e) =>
                          set({
                            ...d,
                            tools: e.target.checked
                              ? [
                                  ...d.tools,
                                  {
                                    name: tool.name,
                                    bindings: tool.dependencies.map((dependency) => ({
                                      dependency,
                                      upstream: '',
                                      operation: '',
                                    })),
                                  },
                                ]
                              : d.tools.filter((t) => t.name !== tool.name),
                          })
                        }
                      />
                      <ToolSchemas tool={tool} />
                      {selected?.bindings.map((b) => (
                        <Mapping
                          key={b.dependency}
                          tool={tool.name}
                          binding={b}
                          targets={targets}
                          change={(next) =>
                            set({
                              ...d,
                              tools: d.tools.map((t) =>
                                t === selected
                                  ? {
                                      ...t,
                                      bindings: t.bindings.map((old) => (old === b ? next : old)),
                                    }
                                  : t,
                              ),
                            })
                          }
                        />
                      ))}
                    </section>
                  )
                })}
              </div>
            </ServerPanel>
          )}
        </fieldset>
      )}
    </form>
  )
}

export function CompositeDetails({ upstream }: { upstream: Upstream }) {
  const { active } = useUpstreamView()
  const navigate = useNavigate()
  const { notify } = useNotifications()
  const [draft, set] = useState<CompositeDraft>(),
    [editing, edit] = useState(false)
  const pendingChange = useOpenRequest('upstream', upstream.slug)
  const slug = encodeURIComponent(upstream.slug)
  const enabled = draft?.enabled ?? upstream.enabled
  const { allowed } = useConfigurationChecks([
    { method: 'PUT', path: '/composite-upstreams/' + slug },
    { method: 'PATCH', path: '/upstreams/' + slug, body: { enabled: !enabled } },
    { method: 'GET', path: '/plugins' },
  ])
  const { load, loading, readError } = useSources(() => [
    source('Composite mappings', (s) => api.getCompositeDraft(upstream.slug, s), set),
  ])
  useEffect(() => {
    void load()
  }, [load])
  useEffect(() => {
    document.getElementById('main-content')?.scrollTo?.({ top: 0 })
  }, [editing])
  const definition = draft?.definition
  if (editing && draft)
    return (
      <CompositeEditor
        saved={draft}
        canMap={allowed[0]}
        canToggle={allowed[1]}
        onPartial={set}
        close={() => {
          edit(false)
          void load()
        }}
        onSaved={(next) => {
          set(next)
          edit(false)
          notify({ title: 'Upstream saved', description: next.definition.name })
          void load()
        }}
      />
    )
  const selections = draft?.selections ?? []
  const plugin = draft?.pluginName
    ? [draft.pluginName, draft.pluginVersion].join(' · ')
    : definition?.pluginId
  return (
    <div className="page-layout">
      <ServerHeader
        title={definition?.name ?? upstream.name}
        slug={upstream.slug}
        description={
          definition?.description || 'Composite REST tools backed by a versioned plugin.'
        }
        enabled={enabled}
        version={draft?.version ?? upstream.version}
        editing={false}
        canEdit={!pendingChange && !!(allowed[0] || allowed[1]) && !!draft && !readError}
        onEdit={() => edit(true)}
        close={() => navigate('/upstreams')}
        busy={loading}
        actions={
          <Button loading={loading} onClick={() => void load()}>
            <RefreshCw aria-hidden className="icon-inline" />
            Refresh
          </Button>
        }
      />
      {pendingChange && <Locked change={pendingChange} />}
      <UpstreamTabs />
      {readError && (
        <ErrorBox onRetry={load} busy={loading}>
          {readError}
        </ErrorBox>
      )}
      {loading && !draft && <LoadingState label="Loading saved configuration…" />}
      {draft && definition && (
        <>
          {active === 'configuration' && (
            <>
              {' '}
              {draft.needsReview && (
                <ErrorBox title="Review required">
                  Review the affected dependencies and save the mappings again to pin the current
                  REST contracts.
                </ErrorBox>
              )}
              {draft.pluginEligible === false && (
                <ErrorBox>
                  Plugin disabled or outside the owner scope. All selected tools are affected.
                </ErrorBox>
              )}
              <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
                <SummaryTile
                  label="Transport"
                  value="Composite REST"
                  detail="Embedded WASM plugin"
                  icon={Cable}
                />
                <SummaryTile
                  label="Defined tools"
                  value={definition.tools.length}
                  detail="Selected plugin tools"
                  icon={Wrench}
                />
                <SummaryTile
                  label="Dependencies"
                  value={definition.tools.reduce((n, t) => n + t.bindings.length, 0)}
                  detail="Saved REST mappings"
                  icon={Link2}
                />
                <SummaryTile
                  label="Virtual servers"
                  value={new Set(selections.map((x) => x.server)).size}
                  detail="Visible server selections"
                  icon={Server}
                />
              </div>
              <ConfigurationGroup
                title="Connection & identity"
                description={definition.slug + ' · ' + (definition.ownerTeam || 'Tenant-wide')}
                defaultOpen
              >
                <ServerPanel
                  title="Connection settings"
                  description="Saved ownership and plugin version"
                  icon={Cable}
                >
                  <dl className="panel-inset divide-y divide-line">
                    <DetailRow label="Identifier">{definition.slug}</DetailRow>
                    <DetailRow label="Owner scope">
                      {definition.ownerTeam || 'Tenant-wide'}
                    </DetailRow>
                    <DetailRow label="Plugin version">
                      {allowed[2] ? (
                        <Link
                          className="text-accent-700 hover:underline"
                          to={'/plugins/versions/' + encodeURIComponent(definition.pluginId)}
                        >
                          {plugin}
                        </Link>
                      ) : (
                        plugin
                      )}
                    </DetailRow>
                    <DetailRow label="Enabled">{enabled ? 'Yes' : 'No'}</DetailRow>
                  </dl>
                  {enabled && (
                    <p className="panel-body text-xs text-ink-muted">
                      If a published tool is missing, check the composite section of{' '}
                      <code>/readyz</code> on each gateway. A zero{' '}
                      <code>VMCP_COMPOSITE_MEMORY_MIB</code> budget disables execution. Restart the
                      gateway after changing its budget.
                    </p>
                  )}
                  <details className="panel-body text-xs">
                    <summary className="cursor-pointer text-accent-700">
                      Package identifiers
                    </summary>
                    <dl className="divide-y divide-line">
                      <DetailRow label="Version ID">{definition.pluginId}</DetailRow>
                      <DetailRow label="SHA-256">
                        <code className="break-all">{draft.sha256}</code>
                      </DetailRow>
                    </dl>
                  </details>
                </ServerPanel>
              </ConfigurationGroup>
            </>
          )}{' '}
          {active === 'tools' && (
            <>
              {' '}
              <ConfigurationGroup
                title="Tools and dependencies"
                description="REST operations used by each selected plugin tool. Configure audit payload capture on the upstream that provides each REST operation."
                defaultOpen
              >
                {definition.tools.map((t) => (
                  <ServerPanel
                    key={t.name}
                    title={t.name}
                    description={
                      t.bindings.length +
                      ' REST ' +
                      (t.bindings.length === 1 ? 'dependency' : 'dependencies')
                    }
                    icon={Wrench}
                  >
                    {t.bindings.length > 0 && (
                      <DataTable
                        caption={t.name + ' mappings'}
                        columns={['Dependency', 'REST upstream', 'Operation']}
                      >
                        {t.bindings.map((b) => (
                          <tr key={b.dependency}>
                            <td>{b.dependency}</td>
                            <td>
                              <Link
                                className="text-accent-700 hover:underline"
                                to={'/upstreams/' + encodeURIComponent(b.upstream)}
                              >
                                {b.upstream}
                              </Link>
                            </td>
                            <td>{b.operation}</td>
                          </tr>
                        ))}
                      </DataTable>
                    )}
                    {draft.issues
                      ?.filter((x) => x.tool === t.name)
                      .map((x) => (
                        <div className="panel-body" key={x.dependency + x.reason}>
                          <ErrorBox title={x.dependency || t.name}>{x.reason}</ErrorBox>
                        </div>
                      ))}
                  </ServerPanel>
                ))}
              </ConfigurationGroup>
              <ConfigurationGroup
                title="Virtual server selections"
                description={
                  selections.length +
                  ' visible selections · Gateway readiness determines live availability'
                }
                defaultOpen
              >
                <ServerPanel
                  title="Selected tools"
                  description="Saved names and configuration status on each virtual server"
                  icon={Server}
                  actions={
                    <Link className={btn} to="/virtual-servers">
                      Manage virtual servers
                    </Link>
                  }
                >
                  {selections.length ? (
                    <DataTable
                      caption="Virtual server selections"
                      columns={[
                        'Virtual server / exposed tool',
                        'Plugin tool',
                        'Configuration status',
                      ]}
                    >
                      {selections.map((x) => (
                        <tr key={x.server + '/' + x.exposed}>
                          <td>
                            <Link
                              className="text-accent-700 hover:underline"
                              to={'/virtual-servers/' + encodeURIComponent(x.server)}
                            >
                              {x.server} / {x.exposed}
                            </Link>
                          </td>
                          <td>{x.tool}</td>
                          <td>{x.status}</td>
                        </tr>
                      ))}
                    </DataTable>
                  ) : (
                    <p className="panel-body supporting-copy">
                      No visible server selects these tools.
                    </p>
                  )}
                </ServerPanel>
              </ConfigurationGroup>
            </>
          )}
        </>
      )}
    </div>
  )
}
