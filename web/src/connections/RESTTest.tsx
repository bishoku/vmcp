import { useState, useEffect, useRef, useMemo } from 'react'
import { api, ApiError, type RESTOperation, type Upstream } from '../api'
import { useConfirm } from '../confirmation'
import { useOperation } from '../interaction'
import { btn, input, primary } from '../styles'
import { ErrorBox } from '../ui'
import { schemaObject, restToolPreview } from './rest-tool-preview'
import { CodeView } from './ToolViews'
import Fields from './RESTArguments'
import { Literal, readArguments } from './rest-arguments'

const pretty = (v: unknown) => JSON.stringify(v, null, 2)
export default function RESTTest({
  allowed,
  upstream,
  operation,
  changed,
  connectionChanged,
  value,
  change,
  onUseResponse,
}: {
  allowed: boolean
  upstream: Upstream
  operation: RESTOperation
  changed: boolean
  connectionChanged?: boolean
  value: unknown
  change: (v: unknown) => void
  onUseResponse?: (v: unknown) => void
}) {
  const { busy, run } = useOperation()
  const confirm = useConfirm()
  const [preview, setPreview] = useState<{ text: string; arguments: string }>()
  const [result, setResult] = useState<unknown>()
  const [error, setError] = useState('')
  const schema = useMemo(() => restToolPreview(operation).inputSchema, [operation])
  const { args, errors, incomplete } = readArguments(value, schema)
  const entries = Object.keys(schema.properties)
  const rawOnly =
    (!entries.length && operation.bodySchema !== undefined) ||
    entries.length > 200 ||
    schema.required.some((k) => !Object.hasOwn(schema.properties, k))
  const raw = value instanceof Literal || rawOnly
  const hidden = operation.parameters.some(
    (p) => p.exposeToMcp === false && Object.hasOwn(schemaObject(args), p.name),
  )
  const invalid = errors.size > 0 || hidden
  const clear = () => {
    setPreview(undefined)
    setError('')
    setResult(undefined)
  }
  const edit = (next: unknown) => {
    clear()
    change(next)
  }
  const mounted = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  const requiresServer =
    upstream.callerContext?.enabled &&
    upstream.callerContext.namespaces?.some(
      (g) => g.metaKey === 'vmcp/internal' && g.fields.some((f) => f.required),
    )
  const requiresClient =
    upstream.rest?.requireIdentity ||
    upstream.requestHeaderMappings?.some((m) => m.required) ||
    (upstream.callerContext?.enabled &&
      upstream.callerContext.namespaces?.some((group) => group.fields.some((f) => f.required)))
  const reason = !allowed
    ? 'REST execution permission required.'
    : !upstream.enabled
      ? 'Enable the upstream before execution.'
      : requiresServer
        ? 'Test required virtual server metadata through a virtual server tool call.'
        : requiresClient
          ? 'Required identity or caller information must be supplied through an authenticated MCP client.'
          : ''
  const ready = !!preview && !reason && !invalid && preview.arguments === JSON.stringify(args)
  const savedTarget = connectionChanged
    ? 'Unsaved connection changes do not apply. Saved base URL: ' + upstream.url
    : ''
  const perform = (action: 'preview' | 'test') =>
    run(async () => {
      if (!allowed || invalid || (action === 'test' && !ready)) return
      if (
        action === 'test' &&
        !(await confirm({
          title: 'Execute REST operation?',
          description:
            (savedTarget ? savedTarget + ' — ' : '') +
            `${upstream.name} · ${operation.name} · ${operation.method} ${operation.path}. This sends a real request with saved credentials and may change data. It will not be retried.`,
          confirmLabel: 'Execute request',
          tone: 'warning',
        }))
      )
        return
      if (!mounted.current) return
      clear()
      try {
        const response = await api.restOperation(
          upstream.slug,
          action,
          operation.name,
          args,
          upstream.version,
        )
        const envelope = schemaObject(response)
        if (envelope.isError) {
          const messages = Array.isArray(envelope.content)
            ? envelope.content
                .map((item) => schemaObject(item).text)
                .filter((t) => typeof t === 'string')
            : []
          setError(messages.join(' ') || 'The saved REST operation returned an error.')
          setResult(response)
        } else if (action === 'preview') {
          if (typeof envelope.method !== 'string' || !envelope.headers)
            throw Error('Invalid preview response.')
          setPreview({ text: pretty(response), arguments: JSON.stringify(args) })
        } else setResult(response)
      } catch (e) {
        setError(
          e instanceof ApiError && e.status === 412
            ? 'Configuration changed. Reload, review the inputs and preview again.'
            : action === 'test' && (!(e instanceof ApiError) || e.status >= 500)
              ? 'Request failed or timed out. The operation may have completed. Check before retrying.'
              : e instanceof Error
                ? e.message
                : 'Request failed',
        )
      }
    })
  const structured = schemaObject(schemaObject(result).structuredContent)
  const text = operation.responseFormat === 'text'
  const hasAgentResult = !error && Object.hasOwn(structured, 'result')
  const agentResult =
    text && typeof structured.result === 'string' ? structured.result : pretty(structured.result)
  return (
    <section aria-label="Operation preview & test" className="space-y-3 pt-4">
      <div className="surface-card space-y-1 panel-body text-sm">
        <code className="break-all">
          {operation.name} · {operation.method} {operation.path}
        </code>
        <p className="text-xs text-ink-muted">
          {changed && 'This operation has unsaved changes. '}Preview and test use the saved{' '}
          {text ? 'Plain text' : 'JSON'} operation.
        </p>
      </div>
      {savedTarget && (
        <p
          role="status"
          className="break-all rounded-lg border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900"
        >
          {savedTarget}
        </p>
      )}
      <fieldset disabled={busy} className="surface-card panel-body layout-stack min-w-0">
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            className={btn + ' aria-pressed:border-accent-500 aria-pressed:text-accent-700'}
            aria-pressed={!raw}
            disabled={
              hidden ||
              rawOnly ||
              incomplete ||
              !args ||
              typeof args !== 'object' ||
              Array.isArray(args)
            }
            onClick={() => {
              if (raw) change(args)
            }}
          >
            Form
          </button>
          <button
            type="button"
            className={btn + ' aria-pressed:border-accent-500 aria-pressed:text-accent-700'}
            aria-pressed={raw}
            disabled={incomplete}
            onClick={() => {
              if (!raw) change(new Literal(pretty(args)))
            }}
          >
            JSON
          </button>
          <button type="button" className={btn + ' ml-auto'} onClick={() => edit({})}>
            Reset inputs
          </button>
        </div>
        {rawOnly && <p>Use JSON for this large or open-ended argument schema.</p>}
        {raw ? (
          <label>
            Tool arguments (JSON)
            <textarea
              rows={8}
              className={input + ' font-mono'}
              value={value instanceof Literal ? value.text : pretty(value)}
              onChange={(e) => edit(new Literal(e.target.value))}
            />
          </label>
        ) : (
          <Fields
            operation={operation}
            schema={schema}
            value={value}
            path={[]}
            change={edit}
            errors={errors}
          />
        )}
        {hidden && <p role="alert">Remove fixed parameters from the tool arguments.</p>}
        {errors.size > 0 && (
          <p
            role="status"
            className={raw || incomplete ? 'text-xs text-red-700' : 'text-xs text-ink-muted'}
          >
            {Array.from(errors, ([k, message]) =>
              [(JSON.parse(k) as string[]).join('.'), message].filter(Boolean).join(' · '),
            )
              .slice(0, 5)
              .join(' / ')}
          </p>
        )}
      </fieldset>
      <div className="sticky bottom-0 z-10 flex flex-wrap items-center gap-2 border-t border-line bg-surface py-2">
        <button
          type="button"
          className={primary}
          disabled={!allowed || busy || invalid}
          onClick={() => void perform('preview')}
        >
          Preview request
        </button>
        <button
          type="button"
          className={btn}
          disabled={!ready || busy}
          onClick={() => void perform('test')}
        >
          Execute test request
        </button>
      </div>
      <p className="text-xs text-ink-muted">
        {reason ||
          (!preview
            ? 'Preview this request before each execution. Preview does not contact the upstream.'
            : 'Review this preview before sending a real request.')}
      </p>
      {error && <ErrorBox title="Request failed">{error}</ErrorBox>}
      {preview && (
        <section className="surface-card panel-body">
          <h3 className="font-semibold">Request preview</h3>
          <CodeView label="REST operation result" text={preview.text} />
        </section>
      )}
      {result !== undefined && (
        <>
          {!error && (
            <p role="status" className="font-medium text-emerald-700">
              Execution successful
            </p>
          )}
          {hasAgentResult && (
            <section className="surface-card panel-body">
              <h3 className="font-semibold">Agent result</h3>
              <CodeView
                label="Agent result"
                text={agentResult}
                copy={text ? 'Copy text' : 'Copy JSON'}
              />
            </section>
          )}
          <details className="surface-card panel-body">
            <summary>Full MCP response</summary>
            <CodeView label="REST operation result" text={pretty(result)} />
          </details>
          {hasAgentResult && !text && onUseResponse && (
            <button
              type="button"
              className={btn}
              onClick={() => {
                try {
                  onUseResponse(structured.result)
                } catch (e) {
                  setError((e as Error).message)
                }
              }}
            >
              Use test response as schema
            </button>
          )}
        </>
      )}
    </section>
  )
}
