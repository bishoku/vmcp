import type { AuditEvent } from '../api'

// PostgreSQL stores microseconds. Date.parse alone collapses short local calls.
function micros(time: string) {
  const ms = Date.parse(time)
  const fraction = time.match(/\.(\d+)/)?.[1] ?? ''
  return ms * 1000 + Number(fraction.padEnd(6, '0').slice(3, 6))
}
export function elapsed(us: number) {
  if (us < 1000) return Math.round(us) + ' µs'
  if (us < 1000000) return Number((us / 1000).toFixed(3)) + ' ms'
  return Number((us / 1000000).toFixed(3)) + ' s'
}
export function operationLabel(record: AuditEvent) {
  return (
    (record.parentOperationId
      ? [record.upstream, record.tool].filter(Boolean).join('.')
      : record.tool) ||
    record.action ||
    record.method ||
    'Event'
  )
}
export function timeline(groups: [string, AuditEvent[]][]) {
  const spans = groups
    .map(([id, rows]) => {
      const admission = rows.find((r) => r.stage === 'admission')
      const outcome = rows.find((r) => r.stage === 'outcome')
      const record = outcome ?? admission ?? rows[0]
      const start = micros((admission ?? record).time)
      const end = outcome ? micros(outcome.time) : start
      const duration = admission && outcome && end >= start ? end - start : undefined
      return { id, record, start, duration, admission, outcome, depth: 0 }
    })
    .sort((a, b) => a.start - b.start)
  const byID = new Map(spans.map((s) => [s.id, s]))
  const children = new Map<string, typeof spans>()
  for (const s of spans) {
    const parent = s.record.parentOperationId
    if (parent) children.set(parent, [...(children.get(parent) ?? []), s])
  }
  const ordered: typeof spans = []
  const visited = new Set<string>()
  function visit(s: (typeof spans)[number], depth: number) {
    if (visited.has(s.id)) return
    visited.add(s.id)
    ordered.push({ ...s, depth })
    for (const child of children.get(s.id) ?? []) visit(child, depth + 1)
  }
  for (const s of spans) if (!byID.has(s.record.parentOperationId ?? '')) visit(s, 0)
  for (const s of spans) visit(s, 0)
  const origin = spans[0]?.start ?? 0
  const range = Math.max(0, ...spans.map((s) => s.start - origin + (s.duration ?? 0)))
  return { ordered, origin, range, byID }
}
