import type { AuditQuery } from '../api'
export const labels: Partial<Record<keyof AuditQuery, string>> = {
  upstream: 'Upstream',
  method: 'Method',
  traceId: 'Trace ID',
  eventId: 'Event ID',
  conversationId: 'Conversation ID',
  rootConversationId: 'Root conversation ID',
  turnId: 'Turn ID',
  conversationGroupId: 'Conversation group ID',
  activity: 'Activity',
  virtualServer: 'Virtual server',
  agentKey: 'Agent key / oauth:binding',
  subject: 'Subject',
  tool: 'Tool',
  status: 'Status',
  from: 'From',
  to: 'To',
  operationId: 'Operation ID',
  actorId: 'Actor ID',
  requestId: 'Request ID',
  stage: 'Stage',
  incomplete: 'Incomplete operations only',
}

export type View = 'operations' | 'raw' | 'conversation'
export function recent() {
  const now = Date.now()
  return { from: new Date(now - 1800000).toISOString(), to: new Date(now).toISOString() }
}
export function paramsFor(filters: AuditQuery) {
  return new URLSearchParams(
    Object.entries(filters).filter(
      (pair): pair is [string, string] => !!pair[1] && Object.hasOwn(labels, pair[0]),
    ),
  )
}
export function restore(
  key: string,
  params: URLSearchParams,
  initial: AuditQuery,
): { filters: AuditQuery; rolling: boolean; view: View } {
  let source = params
  if (!params.size && !Object.keys(initial).length) {
    try {
      source = new URLSearchParams(localStorage.getItem(key) ?? '')
    } catch {
      /* Storage may be disabled. */
    }
  }
  const view = source.get('view')
  const rolling = source.get('range') === 'recent' || (!source.size && !Object.keys(initial).length)
  const filters: AuditQuery = {
    ...Object.fromEntries(paramsFor(Object.fromEntries(source))),
    ...initial,
    ...(rolling ? recent() : {}),
  }
  return {
    filters,
    rolling,
    view: view === 'raw' || view === 'conversation' ? view : 'operations',
  }
}
