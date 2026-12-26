import AuditConversations from '../connections/AuditConversations'
import { Badge } from '../Badge'
import { auditDateErrors, parseLocalDateTime } from '../date-time'
import { RadioGroup } from '../SelectionControls'
import { DataTable } from '../DataTable'
import { useTableSort } from '../table-sorting'
import { btn } from '../styles'
import { EmptyState, LoadingState } from '../Feedback'
import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { visibleAuditEvent } from '../connections/audit-visibility'
import { api, ApiError, type AuditEvent, type AuditQuery, type AuditConversation } from '../api'
import { ArrowUpRight, FileClock, MessagesSquare } from 'lucide-react'
import AuditFilters from '../connections/AuditFilters'
import AuditDetails from '../connections/AuditDetails'
import { auditOperationSummary, groupAuditOperations } from '../connections/audit-operations'
import { paramsFor, recent, restore, type View } from '../connections/audit-search'
import { fmt } from '../format'
import { ErrorBox, Pill } from '../ui'

const size = 50
const emptyParams = new URLSearchParams()
type Result = {
  filters: AuditQuery
  view: View
  page: number
  cursors: string[]
  next?: string | null
  items: AuditEvent[]
  conversations: AuditConversation[]
}
export default function Audit({
  initialServer,
  initialOperation,
  initialQuery,
  owner = 'default',
  params = emptyParams,
}: {
  initialServer?: string
  initialOperation?: string
  initialQuery?: AuditQuery
  owner?: string
  params?: URLSearchParams
}) {
  const key = 'vmcp.audit.search.v1.' + owner
  const [initial] = useState(() =>
    restore(key, params, {
      ...initialQuery,
      ...(initialServer ? { virtualServer: initialServer } : {}),
      ...(initialOperation ? { operationId: initialOperation } : {}),
    }),
  )
  const [filters, setFilters] = useState(initial.filters)
  const [rolling, setRolling] = useState(initial.rolling)
  const [view, setView] = useState<View>(initial.view)
  const [result, setResult] = useState<Result | null>(null)
  const [selected, setSelected] = useState<AuditEvent[] | null>(null)
  const [identityFilters, setIdentityFilters] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const request = useRef<AbortController | null>(null)
  const permission = useRef<AbortController | null>(null)
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
  const activity = useRef<HTMLElement>(null)
  const raw = result?.view === 'raw'
  const items = result?.items ?? []
  const changed = result && paramsFor(result.filters).toString() !== paramsFor(filters).toString()
  function permissions() {
    if (result) return
    permission.current?.abort()
    const c = (permission.current = new AbortController())
    void api
      .auditPermissions(c.signal)
      .then((r) => {
        if (!c.signal.aborted) setIdentityFilters(!!r.capabilities?.canFilterIdentities)
      })
      .catch(() => {
        if (!c.signal.aborted) setIdentityFilters(false)
      })
  }
  function clear() {
    request.current?.abort()
    permission.current?.abort()
    setSelected(null)
    setResult(null)
    setIdentityFilters(false)
    setLoading(false)
    setError('')
  }
  async function load(q: AuditQuery, mode: View, page = 1, remember = false, detail = false) {
    request.current?.abort()
    const c = (request.current = new AbortController())
    setLoading(true)
    setSelected(null)
    setError('')
    const cursors = page === 1 ? [] : [...(result?.cursors ?? [])]
    if (result && page > result.page && result.next) cursors[page - 2] = result.next
    const query = { ...q, cursor: cursors[page - 2], limit: String(size) }
    try {
      let next: Result
      let identities = false
      if (mode === 'conversation') {
        const r = await api.listAuditConversations(query, c.signal)
        identities = !!r.capabilities?.canFilterIdentities
        next = {
          filters: q,
          view: mode,
          page,
          items: [],
          conversations: r.items,
          cursors,
          next: r.nextCursor,
        }
      } else {
        const r = await api.listAudit(
          { ...query, ...(mode === 'operations' ? { groupBy: 'operation' } : {}) },
          c.signal,
        )
        identities = !!r.capabilities?.canFilterIdentities
        const events = r.items
          .map(visibleAuditEvent)
          .filter((e) => e.capabilities?.canReadMetadata !== false)
        next = {
          filters: q,
          view: mode,
          page,
          items: events,
          conversations: [],
          cursors,
          next: r.nextCursor,
        }
      }
      if (c.signal.aborted) return
      permission.current?.abort()
      setIdentityFilters(identities)
      setSelected(null)
      if (detail) {
        if (next.items.length) setSelected(next.items)
        else setError('This audit detail is unavailable or you do not have access.')
        return
      }
      if (result && page !== result.page) activity.current?.scrollIntoView?.({ block: 'start' })
      setResult(next)
      setView(mode)
      if (remember) {
        const saved = paramsFor(q)
        saved.set('view', mode)
        if (rolling) {
          saved.set('range', 'recent')
          saved.set('minutes', String(rolling))
          saved.delete('from')
          saved.delete('to')
        }
        try {
          localStorage.setItem(key, saved.toString())
        } catch {
          /* Search still works without storage. */
        }
      }
    } catch (e) {
      if (c.signal.aborted) return
      if (e instanceof ApiError && (e.status === 401 || e.status === 403)) clear()
      if (result) setView(result.view)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      if (!c.signal.aborted) setLoading(false)
    }
  }
  const detailEvent = params.get('detailEvent'),
    detailOperation = params.get('detailOperation')
  const openShared = useEffectEvent(() => {
    if (detailEvent) void load({ eventId: detailEvent }, 'raw', 1, false, true)
    else if (detailOperation)
      void load({ operationId: detailOperation }, 'operations', 1, false, true)
  })
  useEffect(() => {
    const timer = window.setTimeout(openShared, 0)
    window.addEventListener('vmcp:session-expired', clear)
    window.addEventListener('vmcp:claims-expired', clear)
    return () => {
      clearTimeout(timer)
      request.current?.abort()
      permission.current?.abort()
      window.removeEventListener('vmcp:session-expired', clear)
      window.removeEventListener('vmcp:claims-expired', clear)
    }
  }, [detailEvent, detailOperation])
  function set(k: keyof AuditQuery, v: string) {
    if (loading) {
      request.current?.abort()
      setLoading(false)
      if (result) setView(result.view)
    }
    if (k === 'from' || k === 'to') setRolling(0)
    setFilters((f) => ({ ...f, [k]: v || undefined }))
  }
  function search() {
    const q = rolling ? { ...filters, ...recent(rolling) } : filters
    if (Object.keys(auditDateErrors(q)).length) return
    setFilters(q)
    void load(q, view, 1, true)
  }
  const when = (k: 'from' | 'to', v: string) =>
    set(k, v ? (parseLocalDateTime(v)?.toISOString() ?? v) : '')
  const link = paramsFor(filters)
  if (!link.size) link.set('range', 'all')
  if (view !== 'operations') link.set('view', view)
  function switchView(mode: View) {
    setView(mode)
    if (result) void load(result.filters, mode)
  }
  const go = (index: number) => {
    if (result && !loading) void load(result.filters, result.view, index + 1)
  }
  const groups = raw ? items.map((event) => [event]) : groupAuditOperations(items)
  const rows = groups.map((events) => {
    const summary = auditOperationSummary(events)
    return { ...summary, events, missing: !raw && summary.missing }
  })
  const sorting = useTableSort(rows, {
    Time: (r) => Date.parse(r.event.time),
    'Virtual server': (r) => r.event.virtualServer,
    Identity: (r) => r.event.agentKey || r.event.actorId,
    'Tool / action': (r) => r.event.tool || r.event.action || r.event.method,
    Status: (r) => (r.missing ? 'outcome not loaded' : r.event.status),
    Redacted: (r) => r.event.redactions ?? 0,
    Duration: (r) => (!r.missing && r.event.stage === 'outcome' ? r.event.durationMs : null),
  })
  return (
    <div className="page-layout">
      <header className="flex items-center gap-2">
        <FileClock className="icon-feature" aria-hidden="true" />
        <div>
          <h1 className="page-title">Audit Log</h1>
          <p className="page-description text-sm text-ink-muted">
            Search stored activity by conversation, operation or individual event.
          </p>
        </div>
      </header>
      <AuditFilters
        filters={filters}
        set={set}
        when={when}
        zone={zone}
        canFilterIdentities={identityFilters}
        permissions={permissions}
        rolling={rolling}
        recent={(minutes) => {
          setRolling(minutes)
          setFilters((f) => ({ ...f, ...recent(minutes) }))
        }}
        reset={() => {
          setRolling(5)
          setFilters(recent())
        }}
        search={search}
        busy={loading}
        link={new URL('/audit?' + link, window.location.origin).href}
      />
      {error && (
        <ErrorBox title="Audit events could not be loaded">
          {error}
          {result ? ' Displayed events are from the previous successful query.' : ''}
        </ErrorBox>
      )}
      <section
        ref={activity}
        className="surface-card min-w-0 scroll-mt-4"
        aria-label="Stored activity"
      >
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-2">
          <h2 className="text-sm font-semibold">Stored activity</h2>
          <RadioGroup
            label="Audit view"
            disabled={loading}
            value={view}
            onChange={(v) => switchView(v as View)}
            options={[
              { value: 'conversation', label: 'Conversations' },
              { value: 'operations', label: 'Operations' },
              { value: 'raw', label: 'Raw events' },
            ]}
          />
        </div>
        {changed && (
          <p role="status" className="px-4 py-2 text-xs text-ink-muted">
            Filters changed. Select Search to update these results.
          </p>
        )}
        {loading && <LoadingState label="Loading audit events…" compact />}
        {!result && !loading && (
          <p className="p-4 text-sm text-ink-muted">Select Search to load audit records.</p>
        )}
        {result?.view === 'conversation' && !result.conversations.length ? (
          !loading && (
            <div role="status">
              <EmptyState
                compact
                icon={MessagesSquare}
                title="No conversations found"
                description="Only calls with a conversation ID appear here. Try a wider time range or view individual calls in Operations using the same filters."
                actions={
                  <button className={btn} onClick={() => switchView('operations')}>
                    View operations
                  </button>
                }
              />
            </div>
          )
        ) : result?.view === 'conversation' ? (
          <AuditConversations
            items={result.conversations}
            identityFilters={identityFilters}
            open={(id) => {
              const q = { ...result.filters, conversationGroupId: id }
              setRolling(0)
              setFilters(q)
              void load(q, 'operations')
            }}
          />
        ) : (
          <div role="region" aria-label="Audit events">
            {items.length > 0 ? (
              <DataTable
                caption={raw ? 'Raw audit events' : 'Audit operations'}
                columns={[
                  'Time',
                  'Virtual server',
                  'Identity',
                  'Tool / action',
                  'Status',
                  'Redacted',
                  'Duration',
                ]}
                sorting={sorting}
                minWidth={920}
                sortScope="Sorting applies to this page."
              >
                {sorting.rows.map(({ events, event: e, missing }) => {
                  const omitted = events.filter(
                    (record) => record.payloadState === 'omitted_overload',
                  ).length
                  return (
                    <tr
                      key={e.id}
                      className="border-t border-line hover:bg-canvas/50"
                      data-tooltip={[
                        e.clientIp,
                        e.reason,
                        e.operationId && `operation: ${e.operationId}`,
                        e.requestId && `request: ${e.requestId}`,
                        e.traceId && `trace: ${e.traceId}`,
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    >
                      <td className="whitespace-nowrap px-3 py-2">
                        <p className="text-xs text-ink-muted">{fmt(e.time)}</p>
                        <button
                          className="mt-2 inline-flex items-center gap-1 text-xs font-medium text-accent-700 hover:underline"
                          onClick={() => setSelected(events)}
                        >
                          Details
                          <ArrowUpRight aria-hidden="true" className="icon-inline" />
                        </button>
                        {omitted > 0 && (
                          <p className="mt-1 text-xs font-medium text-ink-muted">
                            {omitted} {omitted === 1 ? 'payload' : 'payloads'} omitted under load
                          </p>
                        )}
                        {events.length > 1 && (
                          <span className="ml-2 text-[11px] text-ink-muted">
                            {events.length} records
                          </span>
                        )}
                      </td>
                      <td className="max-w-40 break-all px-3 py-2 text-xs font-medium">
                        {e.virtualServer || '—'}
                      </td>
                      <td className="max-w-48 px-3 py-2">
                        <p className="break-all text-xs font-medium">
                          {e.capabilities?.canReadIdentities
                            ? e.agentKey || e.actorId || '—'
                            : 'Restricted'}
                        </p>
                        {e.subject && (
                          <p className="mt-1 break-all font-mono text-[11px] text-ink-muted">
                            sub: {e.subject}
                          </p>
                        )}
                        {e.actorType && (
                          <p className="mt-1 text-[11px] text-ink-muted">{e.actorType}</p>
                        )}
                      </td>
                      <td className="max-w-60 px-3 py-2">
                        <p className="break-all text-xs font-medium">
                          {e.tool || e.action || e.method || '—'}
                        </p>
                        <p className="mt-1 break-all text-[11px] text-ink-muted">
                          {e.action === 'omni/tools/call' ? 'Omni MCP · ' : ''}
                          {e.stage || 'event'}
                          {e.upstream ? ` · ${e.upstream}` : e.target ? ` · ${e.target}` : ''}
                        </p>
                      </td>
                      <td className="max-w-64 px-3 py-2">
                        <Pill status={missing ? 'outcome not loaded' : e.status} />
                        {e.reason && (
                          <p className="mt-2 break-words text-xs leading-relaxed text-ink-muted">
                            {e.reason}
                          </p>
                        )}
                      </td>
                      <td className="px-3 py-2 text-xs tabular-nums">
                        {e.redactions ? <Badge tone="info">{e.redactions}</Badge> : '—'}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2 text-xs tabular-nums text-ink-muted">
                        {!missing && e.stage === 'outcome' ? `${e.durationMs} ms` : '—'}
                      </td>
                    </tr>
                  )
                })}
              </DataTable>
            ) : result && !loading ? (
              <p className="p-4 text-sm">No events match.</p>
            ) : null}
          </div>
        )}
        {result && (result.next || result.page > 1) && (
          <nav
            aria-label="Audit pagination"
            className="flex items-center justify-end gap-3 border-t border-line px-4 py-2"
          >
            <button
              className={btn}
              disabled={loading || result.page === 1}
              onClick={() => go(result.page - 2)}
            >
              Previous
            </button>
            <span className="text-sm">Page {result.page}</span>
            <button
              className={btn}
              disabled={loading || !result.next}
              onClick={() => go(result.page)}
            >
              Next
            </button>
          </nav>
        )}
      </section>
      {result?.view === 'operations' && (
        <p className="text-xs text-ink-muted">
          Each row groups matching events linked by operation ID. A missing outcome may be pending,
          filtered out or unavailable.
        </p>
      )}
      {selected && <AuditDetails events={selected} zone={zone} close={() => setSelected(null)} />}
    </div>
  )
}
