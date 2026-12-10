import { Badge } from '../Badge'
import { ChevronRight, Filter, History as HistoryIcon } from 'lucide-react'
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
function ActionLabel({ action }: { action: string }) {
  const labels: Record<string, string> = {
    create: 'Created',
    update: 'Updated',
    delete: 'Deleted',
    rotate: 'Rotated',
    revoke: 'Revoked',
  }
  return <Badge icon={HistoryIcon}>{labels[action] ?? action}</Badge>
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
    <section className="surface-card overflow-hidden text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3">
        <h2 className="font-semibold">Recent changes</h2>
        <Link className="text-accent-700" to={'/changes?' + q}>
          View all changes
        </Link>
      </div>
      {result?.data?.items.map((c) => (
        <Link
          className="flex flex-wrap items-center gap-3 border-t border-line px-5 py-3 hover:bg-canvas"
          key={c.id}
          to={'/changes?' + q + '&detail=' + c.id}
        >
          <ActionLabel action={c.action} />
          <span>{actor(c)}</span>
          <time className="ml-auto text-xs text-ink-muted">
            {new Date(c.changedAt).toLocaleString()}
          </time>
          <ChevronRight aria-hidden className="icon-inline" />
        </Link>
      ))}
      {!result?.data?.items.length && (
        <p className="border-t border-line px-5 py-4 text-ink-muted">
          {result?.error ??
            (!result ? 'Loading…' : 'No changes recorded since history tracking began.')}
        </p>
      )}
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
          <section className="surface-card p-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="font-semibold">
                {c.resourceType} / {c.resourceName}
              </h2>
              <ActionLabel action={c.action} />
            </div>
            <dl className="mt-4 grid gap-4 sm:grid-cols-2">
              {[
                ['Changed by', actor(c)],
                ['Changed at', new Date(c.changedAt).toLocaleString()],
                ['Issuer', c.actor.issuer],
                ['Resource ID', c.resourceId],
                ['Operation ID', c.operationId],
              ].map(
                ([label, value]) =>
                  value && (
                    <div className="min-w-0" key={label}>
                      <dt className="text-xs text-ink-muted">{label}</dt>
                      <dd className="mt-1 break-all">{value}</dd>
                    </div>
                  ),
              )}
            </dl>
          </section>
          <section className="surface-card overflow-hidden">
            <h2 className="px-5 py-3 font-semibold">Changed fields</h2>
            <table className="w-full table-fixed text-left">
              <thead className="border-y border-line bg-canvas text-xs text-ink-muted [&_th]:px-4 [&_th]:py-2">
                <tr>
                  <th>Field</th>
                  <th>Previous</th>
                  <th>New</th>
                </tr>
              </thead>
              <tbody>
                {Object.entries(c.changes).map(([key, v]) => (
                  <tr className="border-t border-line align-top" key={key}>
                    <td className="break-all px-4 py-3">{key}</td>
                    {(['old', 'new'] as const).map((k) => (
                      <td key={k} className="whitespace-pre-wrap break-all px-4 py-3">
                        {v.redacted
                          ? 'Hidden'
                          : typeof v[k] === 'string' && v[k] !== ''
                            ? (v[k] as string)
                            : (JSON.stringify(v[k], null, 2) ?? '—')}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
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
                {['When', 'Actor', 'Resource', 'Change'].map((x) => (
                  <th className="p-3" key={x}>
                    {x}
                  </th>
                ))}
                <th>
                  <span className="sr-only">Details</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {page.items.map((c) => (
                <tr
                  key={c.id}
                  className="cursor-pointer border-t border-line hover:bg-canvas focus-within:bg-canvas"
                  onClick={(e) => {
                    if (!(e.target as Element).closest('button,a'))
                      set({ ...Object.fromEntries(params), detail: c.id })
                  }}
                >
                  <td className="p-3">{new Date(c.changedAt).toLocaleString()}</td>
                  <td className="p-3">
                    {actor(c)}{' '}
                    <button
                      aria-label={'Filter by ' + actor(c)}
                      title="Show all changes by this actor"
                      className="rounded p-1 align-middle text-ink-muted hover:text-accent-700"
                      onClick={() => set({ actor: c.actorKey })}
                    >
                      <Filter aria-hidden className="icon-inline" />
                    </button>
                  </td>
                  <td className="p-3">
                    {c.resourceType} / {c.resourceName}
                  </td>
                  <td className="p-3">
                    <ActionLabel action={c.action} />
                  </td>
                  <td className="w-10 p-2">
                    <button
                      className="rounded-lg p-2 text-ink-muted hover:text-accent-700"
                      aria-label={'View change details for ' + c.resourceName}
                      onClick={() => set({ ...Object.fromEntries(params), detail: c.id })}
                    >
                      <ChevronRight aria-hidden className="icon-control" />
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
