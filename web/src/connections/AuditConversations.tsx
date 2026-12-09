import type { AuditConversation } from '../api'
import { fmt } from '../format'
import { btn } from '../styles'
export default function AuditConversations({
  items,
  identityFilters,
  open,
}: {
  items: AuditConversation[]
  identityFilters: boolean
  open: (id: string) => void
}) {
  return (
    <div className="divide-y divide-line">
      {items.map((v) => (
        <section key={v.conversationGroupId} className="px-4 py-2">
          <div className="flex flex-wrap justify-between gap-3">
            <div className="min-w-0">
              <h2 className="break-all font-semibold">{v.rootConversationId}</h2>
              {identityFilters && v.actorId && (
                <p className="text-xs break-all text-ink-muted">Credential: {v.actorId}</p>
              )}
            </div>
            <button className={btn} onClick={() => open(v.conversationGroupId)}>
              View operations
            </button>
          </div>
          <p className="mt-1 text-xs">
            {v.operations} root operations · {v.errors} errors/denials · {v.conversations}{' '}
            conversations · {v.records} records
          </p>
          <p className="mt-2 text-xs text-ink-muted">
            {fmt(v.firstTime)} — {fmt(v.lastTime)}
          </p>
        </section>
      ))}
      {!items.length && (
        <p>
          No matching conversation metadata. Calls without IDs are still available in Operations.
        </p>
      )}
    </div>
  )
}
