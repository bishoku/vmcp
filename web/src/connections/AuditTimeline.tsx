import { Pill } from '../ui'
import { elapsed, operationLabel, timeline } from './audit-timeline'

export default function AuditTimeline({
  trace,
  selected,
  onSelect,
  count,
}: {
  trace: ReturnType<typeof timeline>
  selected: string
  onSelect: (id: string) => void
  count: number
}) {
  const { ordered, origin, range, byID } = trace
  const pct = (us: number) => Math.min(100, Math.max(0, (100 * us) / (range || 1))) + '%'
  return (
    <section aria-label="Operation flow" className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="panel-title">Operation timeline</h3>
        <span className="text-xs text-ink-muted">
          {ordered.length} {ordered.length === 1 ? 'span' : 'spans'} · {count} audit{' '}
          {count === 1 ? 'record' : 'records'}
        </span>
      </div>
      <div className="flex flex-wrap items-center gap-4 text-xs text-ink-muted">
        <span>
          <i className="mr-1 inline-block h-2 w-4 rounded-sm bg-indigo-400" />
          Admission to outcome
        </span>
        <span>
          <i className="mr-1 inline-block h-2 w-4 rounded-sm bg-teal-600" />
          HTTP request and response
        </span>
        <span>◆ Single timestamp</span>
      </div>
      <div className="overflow-hidden rounded-xl border border-line">
        <div className="grid gap-2 bg-canvas px-3 py-2 text-xs text-ink-muted sm:grid-cols-[minmax(0,36%)_1fr_6rem]">
          <span>Operation</span>
          <span className="flex justify-between font-mono">
            {[0, 0.25, 0.5, 0.75, 1].map((t) => (
              <span key={t} className={t === 0.25 || t === 0.75 ? 'hidden md:inline' : undefined}>
                {elapsed(t * range)}
              </span>
            ))}
          </span>
          <span className="hidden text-right sm:block">Elapsed</span>
        </div>
        {ordered.map((s) => {
          const r = s.record
          const parent = byID.get(r.parentOperationId ?? '')
          const legacy = r.method === 'composite/step' && !r.step
          const label = legacy
            ? 'Composite step · metadata'
            : r.step
              ? 'Composite · ' + (r.step.method ?? 'No HTTP attempt')
              : parent?.record.method === 'composite/step'
                ? 'HTTP ' + r.method
                : r.method || r.scope || 'Event'
          const http = s.outcome?.step
          const offset = s.start - origin
          const duration =
            s.duration === undefined
              ? s.outcome
                ? elapsed((r.durationMs ?? 0) * 1000) + ' reported'
                : s.admission
                  ? 'Pending / missing'
                  : 'Event'
              : elapsed(s.duration)
          return (
            <button
              key={s.id}
              type="button"
              aria-pressed={selected === s.id}
              onClick={() => onSelect(s.id)}
              className={
                'grid w-full items-center gap-2 border-t border-line px-3 py-2 text-left hover:bg-canvas sm:grid-cols-[minmax(0,36%)_1fr_6rem] ' +
                (selected === s.id
                  ? 'bg-accent-50 ring-1 ring-inset ring-accent-400'
                  : 'bg-surface')
              }
            >
              <span className="min-w-0" style={{ paddingLeft: Math.min(s.depth, 6) * 14 }}>
                <span className="block text-xs text-ink-muted">
                  {s.depth > 0 ? '↳ ' : ''}
                  {label}
                </span>
                <span className="block break-all text-sm font-medium">{operationLabel(r)}</span>
                <span className="mt-1 flex flex-wrap items-center gap-2 text-xs">
                  <Pill status={r.status} />
                  {http?.httpStatus && <span>HTTP {http.httpStatus}</span>}
                </span>
              </span>
              <span
                className="relative h-8 border-x border-line"
                title={'+' + elapsed(offset) + ' · ' + duration}
              >
                {[25, 50, 75].map((t) => (
                  <span
                    key={t}
                    aria-hidden
                    className="absolute inset-y-0 border-l border-dashed border-line"
                    style={{ left: t + '%' }}
                  />
                ))}
                {s.duration === undefined ? (
                  <span
                    aria-hidden
                    className="absolute top-1 -translate-x-1/2 text-indigo-600"
                    style={{ left: pct(offset) }}
                  >
                    ◆
                  </span>
                ) : (
                  <>
                    <span
                      className="absolute top-2 h-4 min-w-px rounded-sm bg-indigo-400"
                      style={{ left: pct(offset), width: pct(s.duration) }}
                    />
                    {http?.dispatched && (
                      <span
                        className="absolute top-3 h-2 min-w-px rounded-sm bg-teal-600"
                        title={'REST ' + elapsed(http.durationUs ?? 0)}
                        style={{
                          left: pct(offset + (http.offsetUs ?? 0)),
                          width: pct(http.durationUs ?? 0),
                        }}
                      />
                    )}
                  </>
                )}
              </span>
              <span className="text-right font-mono text-xs">
                {duration}
                <span className="block text-ink-muted">+{elapsed(offset)}</span>
              </span>
            </button>
          )
        })}
      </div>
      <p className="text-xs text-ink-muted">
        Offsets start at the earliest loaded event. Bars use recorded timestamps and can overlap.
        Select a span to inspect its attributes and payloads.
      </p>
    </section>
  )
}
