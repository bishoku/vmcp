import { useEffect, useState } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { api } from '../api'
import { Pagination } from '../DataTable'
import { Modal } from '../ui'
import { btn, input, primary } from '../styles'

type Change = {
  id: string
  changedAt: string
  actorKey: string
  actor: { name: string; prefix?: string; subject?: string; issuer?: string }
  resourceType: string
  resourceName: string
  resourceId: string
  action: string
  operationId: string
  auditOperationId?: string
  changes: Record<string, { old?: unknown; new?: unknown; redacted?: boolean }>
}
type Page = { items: Change[]; total: number; through: string }
function useHistory<T>(path: string, refresh = 0) {
  const [result, set] = useState<{ path: string; data?: T; error?: string }>()
  useEffect(() => {
    const c = new AbortController()
    api.history<T>(path, c.signal).then(
      (data) => {
        if (!c.signal.aborted) set({ path, data })
      },
      () => {
        if (!c.signal.aborted) set({ path, error: 'Unable to load change history.' })
      },
    )
    return () => c.abort()
  }, [path, refresh])
  return result?.path === path ? result : undefined
}
function actor(c: Change) {
  return [c.actor.name, c.actor.prefix, c.actor.subject !== c.actor.name ? c.actor.subject : null]
    .filter(Boolean)
    .join(' · ')
}
export function RecentChanges({ type }: { type: string }) {
  const { slug } = useParams()
  const q = new URLSearchParams({ type, slug: slug ?? '' })
  const [revision, bump] = useState(0)
  useEffect(() => {
    const refresh = () => bump((n) => n + 1)
    window.addEventListener('vmcp:server-saved', refresh)
    return () => window.removeEventListener('vmcp:server-saved', refresh)
  }, [])
  const result = useHistory<Page>('?' + q + '&limit=5', revision)
  return (
    <section className="surface-card mt-4 p-4 text-sm">
      <div className="flex justify-between">
        <h2 className="font-semibold">Recent changes</h2>
        <Link className="text-accent-700" to={'/changes?' + q}>
          View all changes
        </Link>
      </div>
      {result?.data?.items.map((c) => (
        <Link
          className="block border-t border-line py-2 hover:underline"
          key={c.id}
          to={'/changes?' + q + '&detail=' + c.id}
        >
          {new Date(c.changedAt).toLocaleString()} · {actor(c)} · {c.action}
        </Link>
      ))}
      {result?.error ??
        (!result
          ? 'Loading…'
          : !result.data?.items.length
            ? 'No changes recorded since history tracking began.'
            : null)}
    </section>
  )
}
function Detail({ id, close }: { id: string; close: () => void }) {
  const result = useHistory<Change>('/' + encodeURIComponent(id)),
    c = result?.data
  return (
    <Modal title="Change details" onClose={close} size="wide">
      {c ? (
        <div className="space-y-3 break-words text-sm">
          <strong>
            {c.resourceType} / {c.resourceName} · {c.action}
          </strong>
          <p>
            {new Date(c.changedAt).toLocaleString()} · {actor(c)} {c.actor.issuer}
          </p>
          <p>Resource ID · {c.resourceId}</p>
          <p>Operation ID · {c.operationId}</p>
          <table className="w-full table-fixed text-left">
            <thead>
              <tr>
                <th>Field</th>
                <th>Previous</th>
                <th>New</th>
              </tr>
            </thead>
            <tbody>
              {Object.entries(c.changes).map(([key, v]) => (
                <tr className="border-t border-line align-top" key={key}>
                  <td className="py-2">{key}</td>
                  {(['old', 'new'] as const).map((k) => (
                    <td key={k} className="whitespace-pre-wrap break-all p-2">
                      {v.redacted ? 'Hidden' : (JSON.stringify(v[k], null, 2) ?? '—')}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
          {c.auditOperationId && (
            <Link className={btn} to={'/audit?detailOperation=' + c.auditOperationId}>
              View audit record
            </Link>
          )}
        </div>
      ) : (
        (result?.error ?? 'Loading…')
      )}
    </Modal>
  )
}
const fields = {
  actor: 'OIDC subject, token prefix or actor key',
  type: 'Resource type',
  resource: 'Resource ID',
  slug: 'Current server slug',
  action: 'Action',
  operation: 'Operation ID',
  from: 'From',
  until: 'Until',
}
export default function History() {
  const [params, set] = useSearchParams()
  const [refresh, reload] = useState(0)
  const detail = params.get('detail'),
    q = new URLSearchParams(params)
  q.delete('detail')
  const filters = new URLSearchParams(q)
  filters.delete('offset')
  filters.delete('through')
  for (const k of ['from', 'until']) {
    const v = q.get(k)
    if (v && Number.isFinite(Date.parse(v))) q.set(k, new Date(v).toISOString())
  }
  const result = useHistory<Page>('?' + q, refresh),
    page = result?.data
  return (
    <div className="page-layout">
      <h1 className="page-title">Change History</h1>
      <form
        key={filters.toString() + refresh}
        className="surface-card grid gap-3 p-4 sm:grid-cols-2 lg:grid-cols-4"
        onSubmit={(e) => {
          e.preventDefault()
          const p = new URLSearchParams()
          new FormData(e.currentTarget).forEach((v, k) => {
            if (String(v).trim()) p.set(k, String(v).trim())
          })
          reload((n) => n + 1)
          set(p)
        }}
      >
        {Object.entries(fields).map(([k, label]) => (
          <label key={k} className="text-xs">
            {label}
            <input
              className={input}
              name={k}
              type={['from', 'until'].includes(k) ? 'datetime-local' : 'text'}
              defaultValue={filters.get(k) ?? ''}
            />
          </label>
        ))}
        <div className="flex gap-2">
          <button className={primary}>Search</button>
          <button
            className={btn}
            type="button"
            onClick={() => {
              set({})
              reload((n) => n + 1)
            }}
          >
            Clear
          </button>
        </div>
      </form>
      {!page ? (
        (result?.error ?? 'Loading…')
      ) : (
        <section className="surface-card overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead>
              <tr>
                {['When', 'Actor', 'Resource', 'Action'].map((x) => (
                  <th className="p-3" key={x}>
                    {x}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {page.items.map((c) => (
                <tr key={c.id} className="border-t border-line">
                  <td className="p-3">{new Date(c.changedAt).toLocaleString()}</td>
                  <td className="p-3">
                    <button
                      title="Show all changes by this actor"
                      className="text-accent-700"
                      onClick={() => set({ actor: c.actorKey })}
                    >
                      {actor(c)}
                    </button>
                  </td>
                  <td className="p-3">
                    {c.resourceType} / {c.resourceName}
                  </td>
                  <td className="p-3">
                    <button
                      className={btn}
                      onClick={() => {
                        params.set('detail', c.id)
                        set(params)
                      }}
                    >
                      {c.action} ›
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {page.total === 0 ? (
            <p className="p-4">No changes match these filters.</p>
          ) : (
            <Pagination
              allowJump
              page={Number(params.get('offset') ?? 0) / 50}
              pageSize={50}
              total={page.total}
              onPage={(i) => {
                filters.set('offset', String(i * 50))
                filters.set('through', page.through)
                set(filters)
              }}
            />
          )}
        </section>
      )}
      {detail && (
        <Detail
          id={detail}
          close={() => {
            params.delete('detail')
            set(params)
          }}
        />
      )}
    </div>
  )
}
