import { Switch } from './SelectionControls'
import RegexEditor from './RegexEditor'
import ConfigurationGroup from './connections/ConfigurationGroup'
import { useConfirm } from './confirmation'
import { useUpstreamSection } from './pages/upstream-edit-session'
import { useEffect, useState } from 'react'
import { api, type AuditRule, type AuditPreview, type LocalAuditSettings } from './api'
import { useConfigurationChecks, configurationPath } from './configuration-access'
import { useDraft, useOperation } from './interaction'
import { ServerPanel } from './connections/ServerPanels'
import { ErrorBox } from './ui'
import { ShieldCheck } from 'lucide-react'
import { btn, input, primary } from './styles'

export default function LocalAuditSettingsPanel({
  scope,
  slug,
  grouped = false,
}: {
  scope: 'virtual' | 'upstream'
  slug: string
  grouped?: boolean
}) {
  const path =
    configurationPath(scope === 'virtual' ? 'virtual_servers' : 'upstreams', slug) +
    '/audit-settings'
  const access = useConfigurationChecks([
    { method: 'GET', path },
    { method: 'PUT', path, body: { revision: 0, rules: [] } },
    { method: 'POST', path: path + '/preview' },
  ])
  const readable = access.allowed[0] === true
  if (!readable) return null
  return (
    <LocalEditor
      grouped={grouped}
      key={path}
      path={path}
      writable={access.allowed[1] === true}
      previewable={access.allowed[2] === true}
    />
  )
}
function LocalEditor({
  grouped,
  path,
  writable,
  previewable,
}: {
  grouped: boolean
  path: string
  writable: boolean
  previewable: boolean
}) {
  const [draft, setDraft, resetDraft, , dirty, isDirty, discardDraft] =
    useDraft<LocalAuditSettings | null>(null, () => path)
  const [error, setError] = useState(''),
    [notice, setNotice] = useState(''),
    [generation, setGeneration] = useState(0)
  const [request, setRequest] = useState('{}'),
    [response, setResponse] = useState('{}')
  const [previews, setPreviews] = useState<AuditPreview[] | null>(null)
  const { busy, run } = useOperation()
  useEffect(() => {
    const controller = new AbortController()
    void api
      .localAuditSettings(path, controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) {
          setNames(undefined)
          resetDraft(value)
          setError('')
          setPreviews(null)
        }
      })
      .catch((error) => {
        if (!controller.signal.aborted) setError(String(error))
      })
    return () => controller.abort()
    // A new source or explicit reload discards the old draft and samples.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [path, generation])
  const [names, setNames] = useState<string[]>()
  useEffect(() => {
    const controller = new AbortController()
    const refresh = (event: Event) => {
      if (
        !path.endsWith(
          '/' + encodeURIComponent((event as CustomEvent<string>).detail) + '/audit-settings',
        )
      )
        return
      void api
        .localAuditSettings(path, controller.signal)
        .then((v) => setNames(v.toolNames ?? []))
        .catch((e) => {
          if (!controller.signal.aborted) setError(String(e))
        })
    }
    window.addEventListener('vmcp:tools-refreshed', refresh)
    return () => {
      controller.abort()
      window.removeEventListener('vmcp:tools-refreshed', refresh)
    }
  }, [path])
  const save = async () => {
    if (!draft || !writable) throw new Error('Audit masking is unavailable.')
    setError('')
    try {
      const result = await api.saveLocalAuditSettings(path, draft)
      setNames(undefined)
      resetDraft(result)
      setPreviews(null)
      setNotice(
        'Local audit settings saved. New operations use the updated policy after configuration refresh.',
      )
    } catch (error) {
      setError(String(error))
      throw error
    }
  }
  const session = useUpstreamSection('audit', {
    label: 'Audit payload capture and masking',
    isDirty,
    writable,
    dirty,
    blocked: !draft || busy,
    save,
    discard: () => {
      discardDraft()
      setPreviews(null)
      setError('')
      setNotice('')
      setRequest('{}')
      setResponse('{}')
    },
  })
  const editable = writable && (!session || (session.editing && !session.saving))
  const confirm = useConfirm()
  const rules = draft?.rules ?? []
  const change = (rules: AuditRule[]) => {
    if (!draft || !editable) return
    setDraft({ ...draft, rules })
    setPreviews(null)
    setNotice('')
  }
  const panel = (
    <ServerPanel
      title="Audit payload capture and masking"
      description="Capture requires global permission and local selection. Audit metadata is unaffected."
      icon={ShieldCheck}
    >
      <div className="space-y-5 panel-body">
        {error && (
          <ErrorBox>
            {error}
            <button
              className={btn}
              disabled={busy}
              onClick={async () => {
                if (dirty && !(await confirm('Discard unsaved audit masking changes and reload?')))
                  return
                setDraft(null)
                setRequest('{}')
                setResponse('{}')
                setGeneration((value) => value + 1)
              }}
            >
              Reload local audit settings
            </button>
          </ErrorBox>
        )}
        {notice && (
          <p role="status" className="text-sm">
            {notice}
          </p>
        )}
        {!draft ? (
          <p role="status">Loading local audit settings…</p>
        ) : (
          <>
            {draft.capture && (
              <CaptureChoices
                upstream={path.includes('/upstreams/')}
                names={names ?? draft.toolNames ?? []}
                value={draft.capture}
                global={draft.global}
                disabled={!editable || busy}
                change={(capture) => {
                  setDraft({ ...draft, capture })
                  setNotice('')
                }}
              />
            )}
            <p className="text-xs text-ink-muted">
              Local rules apply to both request and response payloads. Global rules and mandatory
              secret filters always apply.
            </p>
            {session && !session.editing ? (
              <div className="space-y-3">
                <h3 className="text-sm font-medium">Local masking rules · {rules.length}</h3>
                {rules.length ? (
                  <dl className="divide-y divide-line">
                    {rules.map((rule, index) => (
                      <div key={index} className="py-3 space-y-1">
                        <dt className="text-sm font-medium break-words">{rule.name}</dt>
                        <dd className="font-mono text-xs break-all text-ink-muted">
                          {rule.pattern}
                        </dd>
                      </div>
                    ))}
                  </dl>
                ) : (
                  <p className="text-sm text-ink-muted">
                    No local masking rules. Global rules and mandatory secret filters still apply.
                  </p>
                )}
              </div>
            ) : (
              <fieldset disabled={!editable || busy} className="m-0 space-y-3 border-0 p-0">
                <legend className="text-sm font-medium">Local RE2 masking rules</legend>
                {rules.map((rule, index) => (
                  <div key={index} className="flex flex-wrap gap-2">
                    <input
                      aria-label={`Audit rule ${index + 1} name`}
                      className={input}
                      value={rule.name}
                      onChange={(event) =>
                        change(
                          rules.map((r, i) =>
                            i === index ? { ...r, name: event.target.value } : r,
                          ),
                        )
                      }
                    />
                    <div className="flex min-w-0 gap-2">
                      <input
                        aria-label={`Audit rule ${index + 1} regex`}
                        className={input}
                        value={rule.pattern}
                        onChange={(event) =>
                          change(
                            rules.map((r, i) =>
                              i === index ? { ...r, pattern: event.target.value } : r,
                            ),
                          )
                        }
                      />
                      <RegexEditor
                        kind="audit"
                        name={rule.name}
                        pattern={rule.pattern}
                        onApply={(pattern) =>
                          change(rules.map((r, i) => (i === index ? { ...r, pattern } : r)))
                        }
                      />
                    </div>
                    <button
                      className={btn}
                      onClick={() => change(rules.filter((_, i) => i !== index))}
                    >
                      Remove rule {index + 1}
                    </button>
                  </div>
                ))}
                <button
                  className={btn}
                  disabled={rules.length >= 20 || busy}
                  onClick={() => change([...rules, { name: '', pattern: '' }])}
                >
                  Add masking rule
                </button>
              </fieldset>
            )}
            {previewable && (!session || session.editing) && (
              <details>
                <summary className="cursor-pointer text-sm font-medium">
                  Test request / response audit payload
                </summary>
                <div className="mt-4 space-y-4">
                  <p className="text-xs text-ink-muted">
                    Synthetic samples only. The server adds current global rules and fixes the
                    resource context; no stored messages are read.
                  </p>
                  <label className="block text-sm">
                    Request JSON
                    <textarea
                      aria-label="Example audit request"
                      className={input}
                      value={request}
                      onChange={(event) => {
                        setRequest(event.target.value)
                        setPreviews(null)
                      }}
                    />
                  </label>
                  <label className="block text-sm">
                    Response JSON
                    <textarea
                      aria-label="Example audit response"
                      className={input}
                      value={response}
                      onChange={(event) => {
                        setResponse(event.target.value)
                        setPreviews(null)
                      }}
                    />
                  </label>
                  <button
                    className={btn}
                    disabled={busy}
                    onClick={() =>
                      void run(async () => {
                        setError('')
                        setPreviews(null)
                        try {
                          const samples = [JSON.parse(request), JSON.parse(response)]
                          const results = await Promise.all(
                            (['request', 'response'] as const).map((direction, index) =>
                              api.previewLocalAudit(path, {
                                ...draft,
                                direction,
                                payload: samples[index],
                              }),
                            ),
                          )
                          setPreviews(results)
                        } catch (error) {
                          setError(String(error))
                        }
                      })
                    }
                  >
                    Preview audit payloads
                  </button>
                  {previews?.map((preview, index) => (
                    <pre className="whitespace-pre-wrap break-all text-xs" key={index}>
                      {index === 0 ? 'request' : 'response'} · {preview.state} ·{' '}
                      {JSON.stringify(preview.content)}
                    </pre>
                  ))}
                </div>
              </details>
            )}
            <div className="flex flex-wrap items-center justify-between gap-3">
              <span className="text-xs text-ink-muted">
                Policy revision {draft.revision}
                {dirty ? ' · Unsaved audit changes' : ''}
              </span>
              {!session && (
                <button
                  className={primary}
                  disabled={!writable || busy || !dirty}
                  onClick={() =>
                    void run(async () => {
                      try {
                        await save()
                      } catch {
                        /* Error is shown above. */
                      }
                    })
                  }
                >
                  Save audit settings
                </button>
              )}
            </div>
          </>
        )}
      </div>
    </ServerPanel>
  )
  if (!grouped) return panel
  const capture = draft?.capture?.server
  return (
    <ConfigurationGroup
      key={String(session?.editing)}
      title="Audit payload capture and masking"
      modified={dirty}
      description={
        error
          ? 'Audit settings unavailable'
          : !draft
            ? 'Loading audit settings…'
            : `${capture ? 'Local request capture ' + (capture.request ? 'on' : 'off') + ' · Response capture ' + (capture.response ? 'on' : 'off') : 'Inherited capture settings'} · ${rules.length} masking rules`
      }
    >
      {panel}
    </ConfigurationGroup>
  )
}

type Preferences = NonNullable<LocalAuditSettings['capture']>
function CaptureChoices({
  upstream,
  names,
  value,
  global,
  disabled,
  change,
}: {
  upstream: boolean
  names: string[]
  value: Preferences
  global: LocalAuditSettings['global']
  disabled: boolean
  change: (v: Preferences) => void
}) {
  const [query, search] = useState('')
  const available = new Set(names)
  const filtered = upstream
    ? [...new Set([...names, ...Object.keys(value.tools ?? {})])].filter((n) =>
        n.toLowerCase().includes(query.trim().toLowerCase()),
      )
    : ['All tools on this virtual server']
  return (
    <section className="space-y-3">
      <h3 className="text-sm font-medium">Payload capture</h3>
      <p className="text-xs text-ink-muted">
        {upstream
          ? 'Choose what to store for each upstream call across all virtual servers. Discovery refreshes keep preferences by tool name.'
          : 'These choices cover client calls. Upstream tools have independent settings.'}
      </p>
      {global && (!global.request || !global.response) && (
        <p className="text-xs text-ink-muted">
          Off in global settings ·{' '}
          {[!global.request && 'Request', !global.response && 'Response']
            .filter(Boolean)
            .join(', ')}
          . Selections for these directions stay inactive until allowed globally.
        </p>
      )}
      {upstream && (names.length > 0 || Object.keys(value.tools ?? {}).length > 0) && (
        <input
          className={input}
          type="search"
          aria-label="Find tool"
          placeholder="Find tool"
          value={query}
          onChange={(e) => search(e.target.value)}
        />
      )}
      <div className="max-h-80 overflow-auto rounded-xl border border-line divide-y divide-line">
        {!filtered.length && (
          <p className="p-3 text-sm text-ink-muted">
            {query
              ? 'No matching tools.'
              : 'No direct upstream calls to configure. For MCP, refresh tool discovery. For composite calls, select the underlying REST operations on their upstreams.'}
          </p>
        )}
        {filtered.map((n) => {
          const absent = upstream && !available.has(n)
          const flags = upstream ? value.tools?.[n] : value.server
          return (
            <div key={n} className="flex flex-wrap items-center gap-4 px-3 py-2 text-sm">
              <span className="min-w-0 flex-auto break-all">
                {n}
                {absent && ' (unavailable)'}
              </span>
              <div className="flex gap-4">
                {(['request', 'response'] as const).map((d) => (
                  <Switch
                    key={d}
                    variant="plain"
                    label={d === 'request' ? 'Request' : 'Response'}
                    aria-label={n + ' ' + d}
                    checked={!!flags?.[d]}
                    disabled={disabled || (absent && !flags?.[d])}
                    onChange={(e) => {
                      const next = {
                        request: !!flags?.request,
                        response: !!flags?.response,
                        [d]: e.target.checked,
                      }
                      if (!upstream) return change({ ...value, server: next })
                      const tools = { ...value.tools, [n]: next }
                      if (!next.request && !next.response) delete tools[n]
                      change({ ...value, tools })
                    }}
                  />
                ))}
              </div>
            </div>
          )
        })}
      </div>
    </section>
  )
}
