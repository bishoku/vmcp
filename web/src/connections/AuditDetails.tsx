import { useEffect, useRef, useState } from 'react'
import { api } from '../api'
import { visibleAuditEvent } from './audit-visibility'
import { Link } from 'react-router-dom'
import { ArrowUpRight, Clock3, FileClock, Fingerprint, Link2 } from 'lucide-react'
import type { AuditEvent } from '../api'
import { CopyButton, Modal, Pill } from '../ui'
import { fmt } from '../format'
import { DetailRow, ServerPanel } from './ServerPanels'
import { auditOperationSummary } from './audit-operations'

function operationLabel(record: AuditEvent) {
  return (
    (record.parentOperationId
      ? [record.upstream, record.tool].filter(Boolean).join('.')
      : record.tool) ||
    record.action ||
    record.method ||
    'Event'
  )
}

export default function AuditDetails(props: {
  events: AuditEvent[]
  zone: string
  close: () => void
}) {
  const events = props.events
    .map(visibleAuditEvent)
    .filter((e) => e.capabilities?.canReadMetadata !== false)
  return events.length ? (
    <AuthorizedAuditDetails {...props} events={events} />
  ) : (
    <Modal title="Audit details" onClose={props.close}>
      <p>Audit metadata access is unavailable.</p>
    </Modal>
  )
}

function AuthorizedAuditDetails({
  events: inputEvents,
  zone,
  close,
}: {
  events: AuditEvent[]
  zone: string
  close: () => void
}) {
  const events = inputEvents
    .filter((e) => e.capabilities?.canReadMetadata !== false)
    .map(visibleAuditEvent)
  const {
    event,
    operationId,
    incomplete: missing,
    missing: rootMissing,
  } = auditOperationSummary(events)
  const steps = new Map<string, AuditEvent[]>()
  for (const record of events) {
    const key = record.operationId || `event:${record.id}`
    steps.set(key, [...(steps.get(key) || []), record])
  }
  const ordered = [...steps.entries()].sort(([a, ar], [b, br]) =>
    a === operationId
      ? -1
      : b === operationId
        ? 1
        : Math.min(...ar.map((r) => Date.parse(r.time))) -
          Math.min(...br.map((r) => Date.parse(r.time))),
  )
  const [selection, setSelection] = useState<string>()
  const selected = ordered.find(([id]) => id === selection) || ordered[0]
  const selectedRecords = selected[1]
  const selectedEvent = selectedRecords.find((r) => r.stage === 'outcome') || selectedRecords[0]
  const logical = new Set(
    ordered.filter(([, rows]) => rows.some((r) => r.method === 'composite/step')).map(([id]) => id),
  )
  const attempts = ordered.filter(([, rows]) => logical.has(rows[0].parentOperationId ?? ''))
  const children = attempts.filter(([, rows]) => rows[0].parentOperationId === selected[0])
  const metadataOnly = logical.has(selected[0])
  const request = selectedRecords.find((r) => r.direction === 'request')
  const response = selectedRecords.find((r) => r.direction === 'response')
  return (
    <Modal title="Audit details" size="audit" onClose={close}>
      <div className="layout-stack">
        <section aria-label="Operation summary" className="space-y-3">
          <h3 className="text-lg font-semibold break-all">
            {event.tool || event.action || event.method || 'Audit operation'}
          </h3>
          <div className="flex flex-wrap items-center gap-3 text-xs">
            <span>
              {rootMissing ? 'Parent outcome not loaded' : <Pill status={event.status} />}
            </span>
            {!rootMissing && event.stage === 'outcome' && <span>{event.durationMs} ms total</span>}
            <span className="text-ink-muted">
              {event.virtualServer ||
                (event.scope?.startsWith('omni') ? 'Omni MCP' : 'Control plane')}{' '}
              · {fmt(event.time)} · {zone}
            </span>
          </div>
          {!rootMissing && event.reason && <p className="text-xs break-words">{event.reason}</p>}
        </section>
        {missing && (
          <div className="flex items-start gap-2 rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-relaxed text-amber-800">
            <Clock3 aria-hidden="true" className="mt-0.5 icon-control shrink-0" />
            <p>
              This selection is missing a parent or lifecycle outcome. Other records may be pending,
              outside the loaded page or filters, or unavailable; this does not confirm failure.
            </p>
          </div>
        )}
        {events
          .filter((record) => record.scope === 'omni_diagnostics')
          .map((record) => (
            <section
              key={record.id}
              aria-label="Discovery pipeline summary"
              className="surface-inset rounded-xl p-4 space-y-2"
            >
              <h3 className="panel-title">Discovery pipeline</h3>
              <p className="text-xs break-words">{record.reason || 'No stage counts recorded.'}</p>
              <p className="text-xs text-ink-muted">
                Detailed capture: {record.payloadState}. Candidate samples can be incomplete;
                omitted counts are shown in the stored payload.
              </p>
              <button
                className="text-sm text-accent-700"
                onClick={() => setSelection(record.operationId ?? `event:${record.id}`)}
              >
                Inspect discovery pipeline
              </button>
            </section>
          ))}
        <section aria-label="Operation flow" className="space-y-3">
          <h3 className="panel-title">Operation flow</h3>
          {logical.size > 0 && (
            <p className="text-sm text-ink-muted">
              Loaded composite steps: {logical.size} · HTTP attempts: {attempts.length} · Audit
              records: {events.length}. Admission and outcome are separate records.
            </p>
          )}
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {ordered.map(([id, records]) => {
              const outcome = records.find((r) => r.stage === 'outcome')
              const record = outcome || records[0]
              return (
                <button
                  type="button"
                  key={id}
                  aria-pressed={selected[0] === id}
                  onClick={() => setSelection(id)}
                  className={`min-w-0 rounded-xl border p-4 text-left ${selected[0] === id ? 'border-accent-400 bg-accent-50' : 'border-line bg-surface'}`}
                >
                  <span className="block text-xs text-ink-muted">
                    {logical.has(id)
                      ? 'Composite step · metadata'
                      : logical.has(record.parentOperationId ?? '')
                        ? 'HTTP ' + (record.method ?? 'attempt')
                        : id === operationId
                          ? 'Root operation'
                          : record.parentOperationId
                            ? 'Linked child operation'
                            : 'Stored event'}{' '}
                    · {record.boundary || record.scope || 'Boundary not recorded'}
                  </span>
                  <span className="mt-2 block break-all font-medium">{operationLabel(record)}</span>
                  {record.parentOperationId && (
                    <span className="mt-1 block break-all text-xs text-ink-muted">
                      Parent: {record.parentOperationId}
                    </span>
                  )}
                  <span className="mt-3 flex flex-wrap items-center gap-3 text-xs">
                    <Pill status={record.status} />
                    <span>
                      {outcome
                        ? `${outcome.durationMs} ms`
                        : record.stage === 'admission'
                          ? 'Outcome not loaded'
                          : 'Event'}
                    </span>
                  </span>
                </button>
              )
            })}
          </div>
        </section>
        <section aria-label="Selected step payloads" className="space-y-3">
          <div aria-live="polite" className="space-y-1">
            <h3 className="panel-title break-all">
              {operationLabel(selectedEvent)} · {metadataOnly ? 'Composite step' : 'Payloads'}
            </h3>
            <p className="text-xs break-all text-ink-muted">{selected[0]}</p>
            {selectedEvent.reason && <p className="text-xs break-words">{selectedEvent.reason}</p>}
          </div>
          {metadataOnly ? (
            <div className="space-y-2 text-sm">
              <p>
                This step records status and timing only. Request and response bodies belong to the
                HTTP attempt when captured.
              </p>
              {children.length ? (
                children.map(([id, rows], index) => (
                  <button
                    type="button"
                    key={id}
                    className="block text-accent-700 underline"
                    onClick={() => setSelection(id)}
                  >
                    View HTTP attempt {index + 1} · {operationLabel(rows[0])}
                  </button>
                ))
              ) : (
                <p>No linked HTTP attempt is visible in the loaded records.</p>
              )}
            </div>
          ) : (
            <>
              <div className="grid gap-4 lg:grid-cols-2">
                <PayloadView key={`request:${selected[0]}`} event={request} label="Request" />
                <PayloadView key={`response:${selected[0]}`} event={response} label="Response" />
              </div>
              {!request &&
                !response &&
                selectedRecords.map((record) => (
                  <PayloadView key={record.id} event={record} label="Event payload" />
                ))}
            </>
          )}
        </section>
        <details>
          <summary className="cursor-pointer text-xs font-medium text-accent-700">
            Technical context &amp; raw events · {events.length}
          </summary>
          <div className="layout-stack mt-4">
            <ServerPanel
              headingLevel={3}
              title="Event context"
              description="Parent operation context when loaded"
              icon={Fingerprint}
            >
              <dl className="divide-y divide-line panel-inset">
                {event.conversationId && (
                  <DetailRow label="Conversation ID">
                    <span className="break-all">{event.conversationId}</span>
                  </DetailRow>
                )}
                {event.rootConversationId && (
                  <DetailRow label="Root conversation ID">
                    <span className="break-all">{event.rootConversationId}</span>
                  </DetailRow>
                )}
                {event.turnId && <DetailRow label="Turn ID">{event.turnId}</DetailRow>}
                {event.conversationGroupId && (
                  <DetailRow label="Conversation group">
                    <Link
                      className="text-accent-700 break-all"
                      to={`/audit?conversationGroupId=${encodeURIComponent(event.conversationGroupId)}`}
                      onClick={close}
                    >
                      View conversation operations
                    </Link>
                  </DetailRow>
                )}
                {event.correlationStatus && (
                  <DetailRow label="Correlation capture">
                    {event.correlationStatus} · client supplied
                  </DetailRow>
                )}
                <DetailRow label="Virtual server">{event.virtualServer || '—'}</DetailRow>
                <DetailRow label="Identity">
                  <span className="break-all">
                    {event.capabilities?.canReadIdentities
                      ? event.agentKey || event.actorId || '—'
                      : 'Restricted'}
                  </span>
                </DetailRow>
                {event.subject && (
                  <DetailRow label="Subject">
                    <span className="break-all font-mono">{event.subject}</span>
                  </DetailRow>
                )}
                <DetailRow label="Method / action">{event.method || event.action || '—'}</DetailRow>
                {event.tool && (
                  <DetailRow label="Tool">
                    <span className="break-all font-mono">{event.tool}</span>
                  </DetailRow>
                )}
                {event.upstream && <DetailRow label="Upstream">{event.upstream}</DetailRow>}
                {event.clientIp && <DetailRow label="Client IP">{event.clientIp}</DetailRow>}
                <DetailRow label="Recorded status">
                  <Pill status={event.status} />
                </DetailRow>
              </dl>
            </ServerPanel>
            {operationId && (
              <ServerPanel
                headingLevel={3}
                title="Operation correlation"
                description="Parent operation and explicitly linked upstream calls"
                icon={Link2}
              >
                <div className="space-y-3 panel-body">
                  <p className="break-all surface-inset p-3 font-mono text-xs">{operationId}</p>
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <CopyButton label="Copy operation ID" value={operationId} />
                    <Link
                      className="inline-flex items-center gap-1 text-xs font-medium text-accent-700"
                      to={`/audit?operationId=${encodeURIComponent(operationId)}`}
                      onClick={close}
                    >
                      Open operation
                      <ArrowUpRight aria-hidden="true" className="icon-inline" />
                    </Link>
                  </div>
                </div>
              </ServerPanel>
            )}
            <div>
              <h3 className="panel-title">Stored records</h3>
              <p className="supporting-copy mt-1 text-xs text-ink-muted">
                Admission and outcome stages remain individually inspectable.
              </p>
            </div>
            {events.map((record) => (
              <ServerPanel
                key={record.id}
                title={`${record.stage || 'event'} · ${fmt(record.time)}`}
                description={record.eventId || `Record ${record.id}`}
                icon={FileClock}
              >
                <dl className="divide-y divide-line panel-inset">
                  <DetailRow label="Status">
                    <Pill status={record.status} />
                  </DetailRow>
                  <DetailRow label="Boundary">{record.boundary || record.scope || '—'}</DetailRow>
                  {record.operationId && (
                    <DetailRow label="Operation ID">
                      <span className="break-all font-mono">{record.operationId}</span>
                    </DetailRow>
                  )}
                  {record.parentOperationId && (
                    <DetailRow label="Parent operation ID">
                      <span className="break-all font-mono">{record.parentOperationId}</span>
                    </DetailRow>
                  )}
                  {record.reason && (
                    <DetailRow label="Reason">
                      <span className="break-words">{record.reason}</span>
                    </DetailRow>
                  )}
                  <DetailRow label="Duration">
                    {record.stage === 'outcome' ? `${record.durationMs} ms` : 'Not an outcome'}
                  </DetailRow>
                  <DetailRow label="Redactions">{record.redactions ?? 0}</DetailRow>
                  <DetailRow label="Audit mode">{record.auditMode ?? 'Unknown'}</DetailRow>
                  <DetailRow label="Payload state">{record.payloadState ?? 'disabled'}</DetailRow>
                  <DetailRow label="Configuration revision">
                    {record.configRevision ?? '—'}
                  </DetailRow>
                  {record.requestId && (
                    <DetailRow label="Request ID">
                      <span className="mb-2 block break-all font-mono">{record.requestId}</span>
                      <CopyButton label="Copy request ID" value={record.requestId} />
                    </DetailRow>
                  )}
                  {record.traceId && (
                    <DetailRow label="Trace ID">
                      <span className="mb-2 block break-all font-mono">{record.traceId}</span>
                      <CopyButton label="Copy trace ID" value={record.traceId} />
                    </DetailRow>
                  )}
                </dl>
                <details className="border-t border-line panel-inset py-4">
                  <summary className="cursor-pointer text-xs font-medium text-accent-700">
                    Raw stored metadata
                  </summary>
                  <pre className="mt-3 overflow-x-auto whitespace-pre-wrap break-all surface-inset p-3 font-mono text-[11px] leading-relaxed">
                    {JSON.stringify(record, null, 2)}
                  </pre>
                </details>
              </ServerPanel>
            ))}
          </div>
        </details>
      </div>
    </Modal>
  )
}

function PayloadView({ event, label }: { event?: AuditEvent; label: string }) {
  const allowed =
    !!event &&
    event.capabilities?.canReadMetadata === true &&
    (label === 'Request'
      ? event.capabilities?.canReadRequestPayload === true
      : label === 'Response'
        ? event.capabilities?.canReadResponsePayload === true
        : event.capabilities?.canReadPayload === true)
  const authority = `${event?.eventId}:${allowed}:${event?.capabilities?.authorizationRevision}:${event?.payloadState}`
  return <PayloadPanel key={authority} event={event} label={label} allowed={allowed} />
}

function PayloadPanel({
  event,
  label,
  allowed,
}: {
  event?: AuditEvent
  label: string
  allowed: boolean
}) {
  const [body, setBody] = useState<unknown>(),
    [state, setState] = useState(''),
    [busy, setBusy] = useState(false),
    [expired, setExpired] = useState(false)
  const pending = useRef<AbortController | null>(null)
  useEffect(() => {
    const onExpired = () => {
      pending.current?.abort()
      pending.current = null
      setExpired(true)
      setBody(undefined)
      setState('Sign in again to view payloads.')
      setBusy(false)
    }
    window.addEventListener('vmcp:session-expired', onExpired)
    window.addEventListener('vmcp:claims-expired', onExpired)
    return () => {
      pending.current?.abort()
      pending.current = null
      window.removeEventListener('vmcp:session-expired', onExpired)
      window.removeEventListener('vmcp:claims-expired', onExpired)
    }
  }, [])
  const load = async () => {
    if (!event?.eventId || !allowed || expired || pending.current) return
    const controller = new AbortController()
    pending.current = controller
    setBusy(true)
    setBody(undefined)
    setState('')
    try {
      const p = await api.auditPayload(event.eventId, controller.signal)
      if (controller.signal.aborted || pending.current !== controller) return
      setState(p.state)
      setBody(p.content)
    } catch {
      if (!controller.signal.aborted)
        setState('Payload unavailable or access changed. Refresh audit events.')
    } finally {
      if (pending.current === controller) {
        pending.current = null
        setBusy(false)
      }
    }
  }
  const recorded = event?.payloadState || 'disabled'
  return (
    <section
      aria-label={`${label} payload`}
      className="min-w-0 rounded-xl border border-line bg-surface"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line p-3">
        <h4 className="text-xs font-semibold">{label}</h4>
        <span className="text-xs text-ink-muted">
          {event ? state || recorded : 'Record not loaded'}
        </span>
      </div>
      <div className="space-y-3 p-4 text-xs">
        {!event ? (
          <p className="text-ink-muted">No {label.toLowerCase()} record in this selection.</p>
        ) : recorded === 'omitted_overload' ? (
          <p className="text-ink-muted">
            The audit queue was under load. Metadata was saved without this payload.
          </p>
        ) : !allowed ? (
          <p className="text-ink-muted">
            You do not have permission to view this {label.toLowerCase()} payload.
          </p>
        ) : recorded === 'disabled' ? (
          <p className="text-ink-muted">Payload capture was disabled for this record.</p>
        ) : (
          <button
            className="text-xs font-medium text-accent-700"
            disabled={busy || expired}
            onClick={() => void load()}
          >
            {busy ? 'Loading payload…' : 'Load audit payload'}
          </button>
        )}
        {state && <p role="status">{state}</p>}
        {allowed && !expired && body !== undefined && event?.scope === 'omni_diagnostics' && (
          <OmniPipeline body={body} />
        )}
        {allowed && !expired && body !== undefined && (
          <pre className="max-h-[32rem] overflow-auto whitespace-pre-wrap break-all surface-inset p-3 font-mono text-xs">
            {JSON.stringify(body, null, 2)}
          </pre>
        )}
      </div>
    </section>
  )
}

function OmniPipeline({ body }: { body: unknown }) {
  if (!body || typeof body !== 'object') return null
  const pipeline = body as {
    counts?: Record<string, number>
    stages?: {
      name: string
      count?: number
      status?: string
      durationMs?: number
      omitted?: number
      originalBytes?: number
      details?: unknown
    }[]
  }
  return (
    <section aria-label="Discovery pipeline stages" className="space-y-3">
      <h4 className="font-semibold">Discovery stages</h4>
      <div className="grid gap-2 sm:grid-cols-2">
        {Object.entries(pipeline.counts ?? {}).map(([name, count]) => (
          <p key={name} className="surface-inset p-2 break-all">
            {name}: {count}
          </p>
        ))}
      </div>
      {pipeline.stages?.map((stage, n) => (
        <details key={n} className="rounded-lg border border-line p-3">
          <summary className="cursor-pointer break-words">
            {stage.name} · {stage.status || 'recorded'} · {stage.count ?? 0} candidates ·{' '}
            {stage.durationMs ?? 0} ms
          </summary>
          {!!stage.omitted && (
            <p className="mt-2">{stage.omitted} details omitted by capture limits.</p>
          )}
          {stage.details !== undefined && (
            <pre className="mt-2 max-h-72 overflow-auto whitespace-pre-wrap break-all">
              {JSON.stringify(stage.details, null, 2)}
            </pre>
          )}
        </details>
      ))}
    </section>
  )
}
