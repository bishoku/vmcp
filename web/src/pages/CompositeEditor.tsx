import { useState, useEffect } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { api, type CompositeDraft, type CompositeOptions, type Team, type Upstream } from '../api'
import { useConfigurationChecks } from '../configuration-access'
import { useConfirm, discardConfirmation } from '../confirmation'
import { useDraft } from '../interaction'
import { optionalSource, source, useSources } from '../requests'
import { btn, input, primary } from '../styles'
import { ErrorBox } from '../ui'
import { TeamField } from './composite-ui'
import { problem } from './composite-errors'

type Definition = CompositeDraft['definition']
type Binding = Definition['tools'][number]['bindings'][number]
function Mapping({
  binding: b,
  targets,
  change,
}: {
  binding: Binding
  targets: CompositeOptions['targets']
  change: (b: Binding) => void
}) {
  const ops = targets.find((x) => x.upstream === b.upstream)?.operations ?? []
  return (
    <div className="grid items-end gap-3 border-t border-line py-3 sm:grid-cols-3">
      <strong className="break-all py-2">{b.dependency}</strong>
      <label>
        REST upstream for {b.dependency}
        <select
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
        </select>
      </label>
      <label>
        Operation for {b.dependency}
        <select
          required
          disabled={!ops.length}
          className={input}
          value={b.operation}
          onChange={(e) => change({ ...b, operation: e.target.value })}
        >
          <option value="">Select operation</option>
          {b.operation && !ops.includes(b.operation) && (
            <option disabled value={b.operation}>
              {b.operation} (unavailable)
            </option>
          )}
          {ops.map((x) => (
            <option key={x}>{x}</option>
          ))}
        </select>
      </label>
    </div>
  )
}

export function CompositeEditor({
  saved,
  close,
  onSaved,
}: {
  saved?: CompositeDraft
  close?: () => void
  onSaved?: (d: CompositeDraft) => void
}) {
  const navigate = useNavigate()
  const confirm = useConfirm()
  const [manualTeam, setManualTeam] = useState('')
  const [d, set, reset, , dirty] = useDraft<Definition>(
    saved?.definition ?? { slug: '', name: '', pluginId: '', tools: [] },
    () => saved?.version,
  )
  const [teams, setTeams] = useState<Team[]>([]),
    [busy, wait] = useState(false),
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
    void api
      .compositeOptions(slug, scope, c.signal)
      .then((data) => {
        if (!c.signal.aborted) choose({ scope, data })
      })
      .catch((e) => {
        if (!c.signal.aborted) choose({ scope, error: problem(e) })
      })
    return () => c.abort()
  }, [scope, slug, retry])
  const current = choices?.scope === scope ? choices : undefined
  const options = current?.data
  const plugin = options?.items.find((x) => x.id === d.pluginId)
  const targets = options?.targets ?? []
  const valid =
    (!manualTeam.trim() || manualTeam.trim() === scope) &&
    !!plugin &&
    d.tools.length > 0 &&
    d.tools.every(
      (t) =>
        plugin.tools.some((x) => x.name === t.name) &&
        t.bindings.every((b) =>
          targets.some((x) => x.upstream === b.upstream && x.operations.includes(b.operation)),
        ),
    )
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
  async function cancel() {
    if (dirty && !(await confirm(discardConfirmation))) return
    reset(d)
    if (close) close()
    else navigate('/upstreams')
  }
  async function save() {
    if (!valid || busy) return
    wait(true)
    fail('')
    try {
      const result = await api.saveComposite(d, saved?.version)
      reset(result.definition)
      if (onSaved) onSaved(result)
      else navigate('/upstreams/' + encodeURIComponent(result.definition.slug), { replace: true })
    } catch (e) {
      fail(problem(e))
    } finally {
      wait(false)
    }
  }
  return (
    <form
      className="page-layout"
      onSubmit={(e) => {
        e.preventDefault()
        void save()
      }}
    >
      <header>
        <h1 className="page-title">{saved ? 'Edit composite mappings' : 'Add composite REST'}</h1>
        <p className="page-description">
          Choose a package version, then map each selected tool to existing REST operations.
        </p>
      </header>
      <fieldset disabled={busy} className="space-y-5">
        <section className="surface-card grid gap-4 p-5 sm:grid-cols-2">
          <label>
            Identifier
            <input
              className={input}
              required
              disabled={!!saved}
              value={d.slug}
              onChange={(e) => set({ ...d, slug: e.target.value })}
            />
          </label>
          <label>
            Name
            <input
              className={input}
              required
              maxLength={120}
              value={d.name}
              onChange={(e) => set({ ...d, name: e.target.value })}
            />
          </label>
          <label className="sm:col-span-2">
            Description
            <textarea
              className={input}
              maxLength={1000}
              value={d.description ?? ''}
              onChange={(e) => set({ ...d, description: e.target.value })}
            />
          </label>
          <TeamField
            teams={teams}
            value={scope}
            disabled={!!saved}
            onChange={(team) => void changeSelection(team, '')}
          />
          {!saved && (
            <details className="sm:col-span-2">
              <summary>Use a team identifier outside the visible list</summary>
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
          <label>
            Plugin version
            <select
              className={input}
              required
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
            </select>
          </label>
          <p className="text-sm text-ink-muted sm:col-span-2">
            Ownership is fixed after creation. Changing scope or version clears the tool selections
            in this form.
          </p>
          {plugin && (
            <code className="break-all text-xs sm:col-span-2">SHA-256 {plugin.sha256}</code>
          )}
        </section>
        {readError && <ErrorBox onRetry={load}>{readError}</ErrorBox>}
        {current?.error ? (
          <ErrorBox onRetry={() => reload(retry + 1)}>{current.error}</ErrorBox>
        ) : !options ? (
          <p role="status">Loading eligible versions and operations…</p>
        ) : !options.items.length ? (
          <p>
            No enabled versions are available for this scope. Ask an administrator to upload or
            enable a matching package.
          </p>
        ) : null}
        {plugin && (
          <>
            <div>
              <h2 className="font-semibold">Tools and dependencies</h2>
              <p className="text-sm">
                Bind every dependency, including conditional calls. Only accessible GET operations
                marked read-only on the REST operation are eligible. An effective Not read-only
                override excludes the operation. Operations requiring identity, step-up or approval
                are excluded.
              </p>
              {!targets.length && <p role="status">No eligible REST operations in this scope.</p>}
            </div>
            {plugin.tools.map((tool) => {
              const selected = d.tools.find((t) => t.name === tool.name)
              return (
                <section key={tool.name} className="surface-card space-y-3 p-5">
                  <label className="font-semibold">
                    <input
                      type="checkbox"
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
                    />{' '}
                    {tool.name}
                  </label>
                  <p className="text-sm">{tool.description}</p>
                  <details>
                    <summary>Input and output schemas</summary>
                    <pre className="overflow-auto text-xs">
                      {JSON.stringify(
                        { input: tool.inputSchema, output: tool.outputSchema },
                        null,
                        2,
                      )}
                    </pre>
                  </details>
                  {selected?.bindings.map((b) => (
                    <Mapping
                      key={b.dependency}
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
          </>
        )}
      </fieldset>
      <p>
        {saved
          ? 'Saving pins the current contracts and preserves activation. Removed tools disappear from discovery. Changed implementations revoke affected approvals and pending requests.'
          : 'New composite upstreams start disabled. Enable the upstream and select its tools on a virtual server after saving.'}
      </p>
      {error && <ErrorBox>{error}</ErrorBox>}
      <div className="flex gap-2">
        <button className={primary} disabled={busy || !valid}>
          {busy ? 'Saving…' : saved ? 'Save and pin mappings' : 'Create composite'}
        </button>
        <button type="button" className={btn} disabled={busy} onClick={() => void cancel()}>
          Cancel
        </button>
      </div>
    </form>
  )
}

export function CompositeDetails({ upstream }: { upstream: Upstream }) {
  const [draft, set] = useState<CompositeDraft>(),
    [editing, edit] = useState(false),
    [busy, wait] = useState(false),
    [error, fail] = useState(''),
    [notice, tell] = useState('')
  const [current, update] = useState(upstream)
  const slug = encodeURIComponent(upstream.slug)
  const enabled = draft?.enabled ?? current.enabled
  const { allowed } = useConfigurationChecks([
    { method: 'PUT', path: '/composite-upstreams/' + slug },
    { method: 'PATCH', path: '/upstreams/' + slug, body: { enabled: !enabled } },
  ])
  const { load, loading, readError } = useSources(() => [
    source('Composite mappings', (s) => api.getCompositeDraft(upstream.slug, s), set),
    source('Upstream', (s) => api.getUpstream(upstream.slug, s), update),
  ])
  useEffect(() => {
    void load()
  }, [load])
  async function toggle() {
    wait(true)
    fail('')
    tell('')
    try {
      const next = await api.patchUpstream(
        upstream.slug,
        { enabled: !enabled },
        draft?.version ?? current.version,
      )
      update(next)
      set(undefined)
      await load()
    } catch (e) {
      fail(problem(e))
    } finally {
      wait(false)
    }
  }
  if (editing && draft)
    return (
      <CompositeEditor
        saved={draft}
        close={() => edit(false)}
        onSaved={(next) => {
          set(next)
          edit(false)
          tell('Mappings saved.')
          fail('')
        }}
      />
    )
  return (
    <div className="page-layout">
      <Link className={btn} to="/upstreams">
        Back to upstreams
      </Link>
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="page-title">{draft?.definition.name ?? current.name}</h1>
          <p className="page-description">
            Composite REST · {enabled ? 'Publication requested' : 'Disabled'}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <button
            className={btn}
            disabled={loading || busy}
            onClick={() => {
              fail('')
              tell('')
              void load()
            }}
          >
            Refresh status
          </button>
          {allowed[0] && draft && (
            <button
              className={btn}
              disabled={busy || loading || !!readError}
              onClick={() => edit(true)}
            >
              Edit mappings
            </button>
          )}
          {allowed[1] && (
            <button className={primary} disabled={busy || loading} onClick={() => void toggle()}>
              {enabled ? 'Disable upstream' : 'Enable upstream'}
            </button>
          )}
        </div>
      </header>
      <p>
        Configuration status reflects saved mappings and visible virtual servers. Discovery requires
        each gateway to prepare the plugin. Check the gateway readiness endpoint for live status.
      </p>
      {error && <ErrorBox>{error}</ErrorBox>}
      {notice && <p role="status">{notice}</p>}
      {readError && (
        <ErrorBox onRetry={load} busy={loading}>
          {readError}
        </ErrorBox>
      )}
      {draft && (
        <>
          <section className="surface-card space-y-2 p-5">
            {draft.needsReview && (
              <p role="status" className="font-semibold">
                Review required. Check affected tools and save the reviewed mappings again.
              </p>
            )}
            {draft.pluginEligible === false && (
              <p>Plugin disabled or outside the owner scope. All selected tools are affected.</p>
            )}
            <h2 className="font-semibold">
              {draft.pluginName} {draft.pluginVersion} · revision {draft.version}
            </h2>
            <p>{draft.definition.description}</p>
            <dl className="grid gap-2 sm:grid-cols-[auto_1fr]">
              <dt>Owner team</dt>
              <dd>{draft.definition.ownerTeam || 'Tenant-wide'}</dd>
              <dt>Plugin version ID</dt>
              <dd className="break-all">{draft.definition.pluginId}</dd>
              <dt>Package SHA-256</dt>
              <dd className="break-all font-mono text-sm">{draft.sha256}</dd>
            </dl>
          </section>
          {draft.definition.tools.map((tool) => (
            <section key={tool.name} className="surface-card space-y-3 p-5">
              <h2 className="break-all font-semibold">{tool.name}</h2>
              {tool.bindings.map((b) => (
                <div
                  key={b.dependency}
                  className="grid gap-2 break-all border-t border-line py-2 sm:grid-cols-3"
                >
                  <span>{b.dependency}</span>
                  <Link className="underline" to={'/upstreams/' + encodeURIComponent(b.upstream)}>
                    {b.upstream}
                  </Link>
                  <span>{b.operation}</span>
                  {draft.issues
                    ?.filter((x) => x.tool === tool.name && x.dependency === b.dependency)
                    .map((x) => (
                      <p key={x.reason} className="font-semibold sm:col-span-3">
                        {x.reason}
                      </p>
                    ))}
                </div>
              ))}
            </section>
          ))}
          <section className="surface-card space-y-3 p-5">
            <h2 className="font-semibold">Virtual server selections</h2>
            {!draft.selections?.length && <p>No visible server selects these tools.</p>}
            {draft.selections?.map((x) => (
              <div
                key={x.server + '/' + x.exposed}
                className="flex flex-wrap justify-between gap-2 border-t border-line py-2"
              >
                <Link className="underline" to={'/virtual-servers/' + encodeURIComponent(x.server)}>
                  {x.server} / {x.exposed}
                </Link>
                <span>
                  {x.tool} · {x.status}
                </span>
              </div>
            ))}
            <Link className={btn} to="/virtual-servers">
              Manage virtual servers
            </Link>
          </section>
        </>
      )}
    </div>
  )
}
