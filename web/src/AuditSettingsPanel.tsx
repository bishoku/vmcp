import RegexEditor from './RegexEditor'
import { Checkbox } from './SelectionControls'
import Select from './Select'
import LocalAuditSettingsPanel from './LocalAuditSettingsPanel'
import { useConfigurationPermissions } from './configuration-access'
import { useEffect, useEffectEvent, useState } from 'react'
import { discardConfirmation, useConfirm } from './confirmation'
import { Database, ListChecks, ShieldCheck, FlaskConical, Search, Send } from 'lucide-react'
import { api, type AuditSettings, type AuditRule, type AuditPreview } from './api'
import { useDraft, useOperation } from './interaction'
import { ErrorBox } from './ui'
import { ServerPanel } from './connections/ServerPanels'
import { btn, input, primary } from './styles'

const scopes = [
  'virtual',
  'upstream',
  'control',
  'system',
  'reads',
  'omni',
  'omni_diagnostics',
  'omni_embedding',
  'omni_rerank',
] as const
const labels: Record<string, string> = {
  virtual: 'Virtual-server calls',
  upstream: 'Upstream calls',
  control: 'Management API',
  system: 'System payload scope',
  reads: 'Read API calls',
  omni: 'Omni MCP calls',
  omni_diagnostics: 'Omni discovery pipeline',
  omni_embedding: 'Omni embedding provider',
  omni_rerank: 'Omni reranker provider',
}
export default function AuditSettingsPanel({
  scope = 'global',
  slug = '',
}: {
  scope?: 'global' | 'virtual' | 'upstream'
  slug?: string
}) {
  if (scope !== 'global') return <LocalAuditSettingsPanel scope={scope} slug={slug} />
  return <GlobalAuditSettingsPanel />
}
function GlobalAuditSettingsPanel() {
  const access = useConfigurationPermissions('audit', '', [
    'settings.read',
    'durability.update',
    'retention.update',
    'capture.update',
    'redaction.global.update',
    'export_policy.update',
    'diagnostics.update',
    'redaction.local.update',
  ])
  const readable = access.can('settings.read')
  const writable = [
    'durability.update',
    'retention.update',
    'capture.update',
    'redaction.global.update',
    'export_policy.update',
    'diagnostics.update',
    'redaction.local.update',
  ].every(access.can)
  if (!readable) return null

  return <AuditEditor writable={writable} />
}

const sections = {
  storage: {
    title: 'Storage & durability',
    icon: Database,
    description: 'Choose when calls wait for audit storage and how long payloads are kept.',
  },
  capture: {
    title: 'Payload capture',
    icon: ListChecks,
    description:
      'Virtual servers and upstream tools also require local opt-in for each direction. Turning a direction off here stops capture and preserves local preferences.',
  },
  masking: {
    title: 'Masking rules',
    icon: ShieldCheck,
    description:
      'Global RE2 patterns protect both requests and responses. Server-specific rules add to these protections.',
  },
  preview: {
    title: 'Test policy',
    icon: FlaskConical,
    description:
      'Preview both directions with the current draft and the production masking engine. Use synthetic JSON. Samples are sent for testing and are not saved.',
  },
  omni: {
    title: 'Omni diagnostics',
    icon: Search,
    description:
      'Choose how much detail to retain from discovery. Model inputs and outputs have separate capture settings.',
  },
  exports: {
    title: 'Payload export',
    icon: Send,
    description:
      'Only enabled consumers can receive stored payloads. Other consumers receive metadata only. Export requires the encryption key.',
  },
} as const
type Section = keyof typeof sections
const keys = Object.keys(sections) as Section[]
function sample(text: string, label: string): unknown {
  try {
    return JSON.parse(text)
  } catch {
    throw new Error(label + ' JSON is invalid. Check the sample and try again.')
  }
}
function AuditEditor({ writable }: { writable: boolean }) {
  const [section, setSection] = useState<Section>('storage')
  const [requested, setRequested] = useState(false)
  const select = (next: Section) => {
    setSection(next)
    if (next === 'preview') setRequested(true)
  }
  const confirm = useConfirm()
  const [draft, setDraft, resetDraft, , dirty, , discard] = useDraft<AuditSettings | null>(
    null,
    () => 'global',
  )
  const [baseline, setBaseline] = useState<AuditSettings | null>(null)
  const accept = (value: AuditSettings) => {
    resetDraft(value)
    setBaseline(value)
  }
  const received = useEffectEvent(accept)
  const [previewError, setPreviewError] = useState('')
  const [contextError, setContextError] = useState(false)
  const [error, setError] = useState(''),
    [notice, setNotice] = useState('')
  const { busy, run } = useOperation()
  const [vs, setVs] = useState(''),
    [up, setUp] = useState('')
  const [servers, setServers] = useState<string[]>([]),
    [upstreams, setUpstreams] = useState<string[]>([])
  const [previewScope, setPreviewScope] = useState('control')
  const [requestText, setRequestText] = useState(
    '{\n  "email": "person@example.com",\n  "token": "example-secret"\n}',
  )
  const [responseText, setResponseText] = useState('{\n  "result": "person@example.com"\n}')
  const [results, setResults] = useState<{ request: AuditPreview; response: AuditPreview } | null>(
    null,
  )
  const [consumer, setConsumer] = useState('')
  useEffect(() => {
    const controller = new AbortController()
    api
      .auditSettings(controller.signal)
      .then((v) => {
        if (!controller.signal.aborted) received(v)
      })
      .catch((e) => {
        if (!controller.signal.aborted) setError(String(e))
      })
    return () => controller.abort()
  }, [])
  useEffect(() => {
    if (!requested) return
    const controller = new AbortController()
    api
      .listUpstreams(controller.signal)
      .then((v) => {
        if (!controller.signal.aborted) setUpstreams(v.map((x) => x.slug))
      })
      .catch(() => {
        if (!controller.signal.aborted) setContextError(true)
      })
    api
      .listVirtualServers(controller.signal)
      .then((v) => {
        if (!controller.signal.aborted) setServers(v.map((x) => x.slug))
      })
      .catch(() => {
        if (!controller.signal.aborted) setContextError(true)
      })
    return () => controller.abort()
  }, [requested])
  const change = (next: AuditSettings) => {
    setDraft(next)
    setResults(null)
    setPreviewError('')
    setNotice('')
  }

  const rules = draft?.rules ?? []
  const setRules = (next: AuditRule[]) => {
    if (draft) change({ ...draft, rules: next })
  }
  const test = async () => {
    if (!draft) return

    setResults(null)
    setPreviewError('')
    await run(async () => {
      try {
        const request = sample(requestText, 'Request'),
          response = sample(responseText, 'Response')
        const common = {
          editScope: 'global' as const,
          settings: draft,
          scope: previewScope,
          virtualServer: vs,
          upstream: up,
        }
        const [a, b] = await Promise.all([
          api.previewAudit({ ...common, direction: 'request', payload: request }),
          api.previewAudit({ ...common, direction: 'response', payload: response }),
        ])
        setResults({ request: a, response: b })
      } catch (e) {
        setPreviewError(e instanceof Error ? e.message : String(e))
      }
    })
  }
  const save = async () => {
    if (!draft) return
    setError('')
    await run(async () => {
      try {
        const saved = await api.saveAuditSettings(draft)
        accept(saved)
        setResults(null)
        setPreviewError('')
        setNotice(
          'Audit settings saved. New operations use the updated policy after configuration refresh.',
        )
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e))
      }
    })
  }

  const reload = async () => {
    if (dirty && !(await confirm(discardConfirmation))) return
    await run(async () => {
      try {
        accept(await api.auditSettings())
        setError('')
        setNotice('')
        setResults(null)
        setPreviewError('')
      } catch (e) {
        setError(String(e))
      }
    })
  }
  const failure = error && (
    <ErrorBox>
      {error}{' '}
      <button className={btn} disabled={busy} onClick={() => void reload()}>
        Reload audit settings
      </button>
    </ErrorBox>
  )
  if (!draft) return failure || <p role="status">Loading audit settings…</p>
  const captured = scopes.filter(
    (s) => draft.scopes[s]?.request || draft.scopes[s]?.response,
  ).length
  const diagnostics = draft.scopes.omni_diagnostics?.response
  const summaries: Record<Section, string> = {
    storage:
      (draft.mode || 'Default') +
      ' · ' +
      draft.retentionDays +
      (draft.retentionDays === 1 ? ' day' : ' days'),
    capture: captured + ' of ' + scopes.length + ' scopes enabled',
    masking: rules.length + ' of 20 global rules',
    preview: results ? 'Preview ready' : 'Try sample payloads',
    omni: diagnostics ? 'Stage capture enabled' : 'Stage capture off',
    exports: Object.values(draft.exportPayloads ?? {}).filter(Boolean).length + ' enabled',
  }
  const changed = baseline
    ? keys.filter((key) => {
        const fields: Record<Section, (keyof AuditSettings)[]> = {
          storage: ['mode', 'retentionDays', 'maxPayloadBytes'],
          capture: ['scopes'],
          masking: ['rules'],
          preview: [],
          omni: ['omni'],
          exports: ['exportPayloads'],
        }
        return fields[key].some(
          (field) => JSON.stringify(draft[field]) !== JSON.stringify(baseline[field]),
        )
      })
    : []
  const current = sections[section]
  return (
    <div className="layout-stack">
      <div className="grid items-start gap-4 lg:grid-cols-[15rem_minmax(0,1fr)]">
        <nav
          aria-label="Audit policy sections"
          className="hidden lg:block lg:sticky lg:top-4 surface-card p-2"
        >
          {keys.map((key) => {
            const { title, icon: Icon } = sections[key]
            return (
              <button
                key={key}
                aria-label={title}
                aria-pressed={section === key}
                onClick={() => select(key)}
                className={
                  'flex w-full items-start gap-3 rounded-xl px-3 py-3 text-left text-sm ' +
                  (section === key ? 'bg-accent-50 text-accent-700' : 'hover:bg-canvas')
                }
              >
                <Icon aria-hidden="true" className="icon-control mt-0.5" />
                <span className="font-medium">
                  {title}
                  <span className="mt-0.5 block text-xs font-normal text-ink-muted">
                    {summaries[key]}
                    {changed.includes(key) && ' · Edited'}
                  </span>
                </span>
              </button>
            )
          })}
        </nav>
        <label className="min-w-0 lg:hidden text-sm">
          Audit policy section
          <Select value={section} onChange={(e) => select(e.target.value as Section)}>
            {keys.map((key) => (
              <option key={key} value={key}>
                {sections[key].title} · {summaries[key]}
                {changed.includes(key) && ' · Edited'}
              </option>
            ))}
          </Select>
        </label>
        <ServerPanel title={current.title} description={current.description} icon={current.icon}>
          <fieldset disabled={busy || !writable} className="min-w-0 space-y-4 panel-body">
            {section === 'storage' && (
              <>
                <label className="block text-sm">
                  Audit mode
                  <Select
                    aria-label="Audit mode"
                    className={input}
                    value={draft.mode}
                    onChange={(e) =>
                      change({ ...draft, mode: e.target.value as AuditSettings['mode'] })
                    }
                  >
                    <option value="">Deployment default (relax unless configured otherwise)</option>
                    <option value="strict">Strict — wait for durable audit storage</option>
                    <option value="relax">Relax — asynchronous, records may be lost</option>
                  </Select>
                </label>
                <p className="text-xs text-ink-muted">
                  Strict can block calls when storage fails. Relax writes asynchronously and
                  prioritizes metadata under load. Payloads may be dropped and queued records can be
                  lost if the process stops.
                </p>
                <div className="grid gap-4 md:grid-cols-2">
                  <label className="text-sm">
                    Payload retention (days)
                    <input
                      aria-label="Payload retention days"
                      type="number"
                      min={1}
                      max={3650}
                      className={input}
                      value={draft.retentionDays}
                      onChange={(e) => change({ ...draft, retentionDays: Number(e.target.value) })}
                    />
                  </label>
                  <label className="text-sm">
                    Maximum stored payload (bytes)
                    <input
                      aria-label="Maximum audit payload bytes"
                      type="number"
                      min={256}
                      max={1048576}
                      className={input}
                      value={draft.maxPayloadBytes}
                      onChange={(e) =>
                        change({ ...draft, maxPayloadBytes: Number(e.target.value) })
                      }
                    />
                  </label>
                </div>

                <p className="text-xs text-ink-muted">
                  Retention applies to payloads (1–3,650 days). Each stored body can be limited to
                  256–1,048,576 bytes.
                </p>
              </>
            )}
            {section === 'capture' && <CaptureMatrix draft={draft} change={change} />}
            {section === 'omni' && (
              <>
                <p className="surface-inset p-3 text-sm">
                  Discovery response capture is {diagnostics ? 'on' : 'off'}. Stage details require
                  this capture setting.{' '}
                  <button className="underline" onClick={() => select('capture')}>
                    Review payload capture
                  </button>
                </p>
                <Checkbox
                  label="Include candidate identities, rankings and scores"
                  checked={draft.omni?.candidates ?? false}
                  onChange={(e) =>
                    change({ ...draft, omni: { ...draft.omni, candidates: e.target.checked } })
                  }
                />
                <Checkbox
                  label="Include unauthorized candidate samples (administrator payload access only)"
                  checked={draft.omni?.includeDenied ?? false}
                  onChange={(e) =>
                    change({ ...draft, omni: { ...draft.omni, includeDenied: e.target.checked } })
                  }
                />
                <label className="block text-sm">
                  Maximum candidate samples per stage
                  <input
                    aria-label="Maximum Omni candidate samples"
                    className={input}
                    type="number"
                    min={1}
                    max={200}
                    value={draft.omni?.maxCandidates ?? 100}
                    onChange={(e) =>
                      change({
                        ...draft,
                        omni: { ...draft.omni, maxCandidates: Number(e.target.value) },
                      })
                    }
                  />
                </label>
                <p className="text-xs text-ink-muted">
                  Only future operations use saved changes. Payloads use existing encryption,
                  retention, byte limits and administrator access. Omni applies global and local
                  masking rules conservatively across its discovery context. Traces are bounded;
                  omitted details are reported explicitly.
                </p>
              </>
            )}
            {section === 'exports' && (
              <>
                {Object.keys(draft.exportPayloads ?? {}).length === 0 && (
                  <p className="surface-inset p-3 text-sm">
                    No consumers configured. All exports contain metadata only.
                  </p>
                )}
                {Object.entries(draft.exportPayloads ?? {}).map(([name, enabled]) => (
                  <Checkbox
                    key={name}
                    label={name}
                    checked={enabled}
                    onChange={(e) =>
                      change({
                        ...draft,
                        exportPayloads: { ...draft.exportPayloads, [name]: e.target.checked },
                      })
                    }
                  />
                ))}
                <div className="flex flex-wrap gap-2">
                  <input
                    aria-label="Exporter consumer name"
                    className={input}
                    value={consumer}
                    placeholder="Consumer name"
                    onChange={(e) => setConsumer(e.target.value)}
                  />
                  <button
                    className={btn}
                    disabled={
                      !consumer.trim() ||
                      busy ||
                      Object.hasOwn(draft.exportPayloads ?? {}, consumer.trim())
                    }
                    onClick={() => {
                      change({
                        ...draft,
                        exportPayloads: { ...draft.exportPayloads, [consumer.trim()]: true },
                      })
                      setConsumer('')
                    }}
                  >
                    Add consumer
                  </button>
                </div>

                {Object.hasOwn(draft.exportPayloads ?? {}, consumer.trim()) && (
                  <p className="text-sm">
                    This consumer is already listed. Use its checkbox above.
                  </p>
                )}
              </>
            )}
            {section === 'masking' && (
              <>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-sm">{rules.length} of 20 global rules</span>
                  <button className={btn} onClick={() => select('preview')}>
                    Test current draft
                  </button>
                </div>
                {!rules.length && (
                  <p className="surface-inset p-3 text-sm">
                    No custom global rules. Add a pattern to mask sensitive values such as customer
                    identifiers.
                  </p>
                )}
                {rules.map((rule, i) => (
                  <div
                    className="surface-inset p-3 grid items-end gap-3 xl:grid-cols-[1fr_2fr_auto]"
                    key={i}
                  >
                    <label className="text-sm">
                      Rule name
                      <input
                        aria-label={`Audit rule ${i + 1} name`}
                        className={input}
                        value={rule.name}
                        placeholder="Rule name"
                        onChange={(e) =>
                          setRules(
                            rules.map((r, j) => (i === j ? { ...r, name: e.target.value } : r)),
                          )
                        }
                      />
                    </label>
                    <div className="min-w-0">
                      <label htmlFor={`pattern-${i}`} className="text-sm">
                        RE2 pattern
                      </label>
                      <div className="flex min-w-0 gap-2">
                        <input
                          id={`pattern-${i}`}
                          aria-label={`Audit rule ${i + 1} regex`}
                          className={`${input} font-mono`}
                          value={rule.pattern}
                          placeholder="RE2 regex"
                          onChange={(e) =>
                            setRules(
                              rules.map((r, j) =>
                                i === j ? { ...r, pattern: e.target.value } : r,
                              ),
                            )
                          }
                        />
                        <RegexEditor
                          kind="audit"
                          name={rule.name}
                          pattern={rule.pattern}
                          onApply={(pattern) =>
                            setRules(rules.map((r, j) => (j === i ? { ...r, pattern } : r)))
                          }
                        />
                      </div>
                    </div>
                    <button
                      className={btn}
                      onClick={() => setRules(rules.filter((_, j) => j !== i))}
                    >
                      Remove rule {i + 1}
                    </button>
                  </div>
                ))}
                <button
                  className={btn}
                  disabled={rules.length >= 20 || busy}
                  onClick={() => setRules([...rules, { name: '', pattern: '' }])}
                >
                  Add masking rule
                </button>
              </>
            )}
            {section === 'preview' && (
              <>
                {contextError && (
                  <p role="status">
                    Some server choices could not be loaded. Check the selected context before
                    relying on the preview.
                  </p>
                )}
                <p className="text-sm">
                  Choose a scope and optional server context to include local rules. Results show
                  the payload before encryption.
                </p>
                <div className="grid gap-3 md:grid-cols-3">
                  <label className="text-sm">
                    Capture scope
                    <Select
                      aria-label="Preview capture scope"
                      className={input}
                      value={previewScope}
                      onChange={(e) => {
                        setPreviewScope(e.target.value)
                        setResults(null)
                        setPreviewError('')
                      }}
                    >
                      {scopes.map((s) => (
                        <option key={s} value={s}>
                          {labels[s]}
                        </option>
                      ))}
                    </Select>
                  </label>
                  <label className="text-sm">
                    Virtual server
                    <Select
                      aria-label="Preview virtual server"
                      className={input}

                      value={vs}
                      onChange={(e) => {
                        setVs(e.target.value)
                        setResults(null)
                        setPreviewError('')
                      }}
                    >
                      <option value="">No virtual-server context</option>
                      {servers.map((s) => (
                        <option key={s}>{s}</option>
                      ))}
                    </Select>
                  </label>
                  <label className="text-sm">
                    Upstream
                    <Select
                      aria-label="Preview upstream"
                      className={input}

                      value={up}
                      onChange={(e) => {
                        setUp(e.target.value)
                        setResults(null)
                        setPreviewError('')
                      }}
                    >
                      <option value="">No upstream context</option>
                      {upstreams.map((s) => (
                        <option key={s}>{s}</option>
                      ))}
                    </Select>
                  </label>
                </div>
                <div className="grid gap-4 md:grid-cols-2">
                  <label className="text-sm">
                    Request JSON
                    <textarea
                      aria-label="Example audit request"
                      className={`${input} min-h-40 font-mono`}
                      value={requestText}
                      onChange={(e) => {
                        setRequestText(e.target.value)
                        setResults(null)
                        setPreviewError('')
                      }}
                    />
                  </label>
                  <label className="text-sm">
                    Response JSON
                    <textarea
                      aria-label="Example audit response"
                      className={`${input} min-h-40 font-mono`}
                      value={responseText}
                      onChange={(e) => {
                        setResponseText(e.target.value)
                        setResults(null)
                        setPreviewError('')
                      }}
                    />
                  </label>
                </div>
                <button className={btn} disabled={busy} onClick={() => void test()}>
                  Preview audit payloads
                </button>
                {previewError && <ErrorBox>{previewError}</ErrorBox>}
                {results && (
                  <div className="grid gap-4 md:grid-cols-2">
                    {(['request', 'response'] as const).map((direction) => (
                      <div className="min-w-0" key={direction}>
                        <h4 className="text-sm font-medium">
                          {direction} · {results[direction].state}
                        </h4>
                        <p className="text-xs text-ink-muted">
                          {results[direction].originalBytes} original bytes ·{' '}
                          {results[direction].storedBytes} stored bytes ·{' '}
                          {results[direction].redactions} redactions
                        </p>
                        <pre className="mt-2 overflow-auto whitespace-pre-wrap break-all surface-inset p-3 text-xs">
                          {JSON.stringify(results[direction].content ?? null, null, 2)}
                        </pre>
                        {results[direction].matches.map((m) => (
                          <p className="text-xs" key={`${m.source}:${m.name}`}>
                            {m.source} / {m.name}: {m.count}
                          </p>
                        ))}
                      </div>
                    ))}
                  </div>
                )}
              </>
            )}
          </fieldset>
        </ServerPanel>
      </div>
      <div className="sticky bottom-0 z-10 surface-card p-3 sm:p-4 space-y-2">
        {failure}
        {notice && (
          <p role="status" className="text-sm">
            {notice}
          </p>
        )}
        <div className="flex flex-wrap items-center justify-between gap-3">
          <span className="text-sm">
            Policy revision {draft.revision} ·{' '}
            {!writable
              ? 'Read only'
              : dirty
                ? 'Unsaved · ' + changed.map((key) => sections[key].title).join(', ')
                : 'No pending changes'}
          </span>
          {writable && (
            <div className="flex flex-wrap gap-2">
              {dirty && (
                <button
                  className={btn}
                  disabled={busy}
                  onClick={async () => {
                    if (await confirm(discardConfirmation)) {
                      discard()
                      setError('')
                      setNotice('')
                      setResults(null)
                      setPreviewError('')
                    }
                  }}
                >
                  Discard changes
                </button>
              )}
              <button className={primary} disabled={busy || !dirty} onClick={() => void save()}>
                Save audit settings
              </button>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}

function CaptureMatrix({
  draft,
  change,
}: {
  draft: AuditSettings
  change: (next: AuditSettings) => void
}) {
  return (
    <>
      {(['Gateway', 'Omni'] as const).map((group) => (
        <table
          aria-label={group + ' payload capture'}
          key={group}
          className="w-full table-fixed text-sm"
        >
          <thead>
            <tr>
              <th scope="col" className="text-left">
                {group}
              </th>
              {['Request', 'Response'].map((d) => (
                <th key={d} scope="col" className="w-[30%] sm:w-28 text-xs font-medium">
                  {d}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {scopes
              .filter((s) => s.startsWith('omni') === (group === 'Omni'))
              .map((s) => (
                <tr key={s} className="border-t border-line">
                  <th scope="row" className="py-2 text-left font-normal">
                    {labels[s]}
                  </th>
                  {(['request', 'response'] as const).map((direction) => (
                    <td key={direction} className="text-center">
                      {s === 'omni_diagnostics' && direction === 'request' ? (
                        <span aria-label="Not applicable">—</span>
                      ) : (
                        <label className="inline-flex size-11 cursor-pointer items-center justify-center">
                          <input
                            type="checkbox"
                            className="size-4 accent-accent-700"
                            aria-label={`${labels[s]} ${direction} capture`}
                            checked={draft.scopes[s]?.[direction] ?? false}
                            onChange={(e) =>
                              change({
                                ...draft,
                                scopes: {
                                  ...draft.scopes,
                                  [s]: {
                                    ...(draft.scopes[s] ?? {
                                      request: false,
                                      response: false,
                                    }),
                                    [direction]: e.target.checked,
                                  },
                                },
                              })
                            }
                          />
                        </label>
                      )}
                    </td>
                  ))}
                </tr>
              ))}
          </tbody>
        </table>
      ))}
      <p className="text-xs text-ink-muted">
        Background upstream discovery and subscription maintenance use logs and metrics.
        Agent-initiated Omni discovery uses the Omni MCP audit scopes. System catalog changes
        contain audit metadata only; enabling system payload capture does not record routine
        maintenance.
      </p>
    </>
  )
}
