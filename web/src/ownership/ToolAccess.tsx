import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { api, type ToolGrant } from '../api'
import { useConfigurationPermissions } from '../configuration-access'
import { useOperation } from '../interaction'
import { useConfirm } from '../confirmation'
import { useNotifications } from '../notifications'
import { Badge } from '../Badge'
import { Checkbox } from '../SelectionControls'
import Select from '../Select'
import Button from '../Button'
import { btn, input, primary } from '../styles'
import { DetailRow } from '../connections/ServerPanels'
import { ErrorBox, Modal } from '../ui'
import { Pagination, DataTable } from '../DataTable'
import { SearchField } from '../SearchControls'
import { EmptyState, LoadingState } from '../Feedback'
import AccessRequest from './AccessRequest'
import BulkGrantDialog from './BulkGrantDialog'
import { groupGrants } from './grants'
const grantTone = {
  pending: 'info',
  approved: 'success',
  rejected: 'warning',
  revoked: 'danger',
} as const
const grantKey = (grant: ToolGrant) =>
  JSON.stringify([grant.virtualServer, grant.upstream, grant.tool])
const actions = ['approved', 'rejected', 'revoked'] as const
const verbs = { approved: 'Approve', rejected: 'Reject', revoked: 'Revoke' }
const eligible = (g: ToolGrant, status: ToolGrant['status']) =>
  status === 'approved'
    ? g.status !== 'approved'
    : status === 'rejected'
      ? g.status === 'pending'
      : status === 'revoked' && g.status === 'approved'
const title = (s: string) => s[0].toUpperCase() + s.slice(1)

export default function ToolAccess({ upstream = '' }: { upstream?: string }) {
  const [params, setParams] = useSearchParams()
  const queue = upstream ? '' : (params.get('queue') ?? '')
  const server = params.get('server') ?? ''
  const status = params.get('status') ?? (upstream ? 'pending' : '')
  const page = Math.max(0, Number.parseInt(params.get('page') ?? '1', 10) - 1 || 0)
  const [search, setSearch] = useState('')
  const [query, setQuery] = useState('')
  const [revision, setRevision] = useState(0)
  const [selected, setSelected] = useState<string[]>([])
  const [review, setReview] = useState<ToolGrant | null>(null)
  const [decisionReason, setDecisionReason] = useState('')
  const [error, setError] = useState('')
  const [bulk, setBulk] = useState<{ items: ToolGrant[]; status: ToolGrant['status'] }>()
  const [requesting, setRequesting] = useState(false)
  const request = useConfigurationPermissions('tool_grants', '', ['request'])
  const { busy, run } = useOperation(),
    confirm = useConfirm(),
    { notify } = useNotifications()
  function filter(value: string, index = 0, clearServer = false) {
    const next = new URLSearchParams(params)
    next.set('status', value)
    if (index) next.set('page', String(index + 1))
    else next.delete('page')
    if (clearServer) next.delete('server')
    setParams(next, { replace: true })
    setSelected([])
  }
  useEffect(() => {
    const t = setTimeout(() => setQuery(search.trim()), 250)
    return () => clearTimeout(t)
  }, [search])
  const args = new URLSearchParams({ limit: '50', offset: String(page * 50) })
  if (queue) args.set('queue', queue)
  if (upstream) args.set('upstream', upstream)
  if (server) args.set('server', server)
  if (status) args.set('status', status)
  if (query) args.set('q', query)
  const key = args.toString() + '&refresh=' + revision
  type Result = Awaited<ReturnType<typeof api.grantPage>>
  const [result, setResult] = useState<{ key: string; data?: Result; error?: string }>()
  useEffect(() => {
    const c = new AbortController()
    const q = new URLSearchParams(key)
    q.delete('refresh')
    void api
      .grantPage(q, c.signal)
      .then((data) => {
        if (!c.signal.aborted) setResult({ key, data })
      })
      .catch((e) => {
        if (!c.signal.aborted) setResult({ key, error: String(e) })
      })
    return () => c.abort()
  }, [key])
  const current = result?.key === key ? result : undefined
  useEffect(() => {
    const total = current?.data?.total
    if (page > 0 && total !== undefined && page * 50 >= total) {
      const next = new URLSearchParams(params)
      const last = Math.ceil(total / 50)
      if (last > 1) next.set('page', String(last))
      else next.delete('page')
      setParams(next, { replace: true })
    }
  }, [current, page, params, setParams])
  const rows = current?.data?.items ?? [],
    counts = current?.data?.counts ?? {},
    total = current?.data?.total ?? 0
  const allowed = (g: ToolGrant, next: ToolGrant['status']) =>
    eligible(g, next) && current?.data?.decisions?.[g.upstream]?.[next] === true
  const actionable = (g: ToolGrant) => actions.some((a) => allowed(g, a))
  const editable = rows.filter(actionable)
  const chosen = editable.filter((g) => selected.includes(grantKey(g)))
  const toggle = (items: ToolGrant[], checked: boolean) =>
    setSelected((previous) => {
      const ids = items.map(grantKey)
      return checked
        ? [...new Set([...previous, ...ids])]
        : previous.filter((id) => !ids.includes(id))
    })
  const reload = () => {
    setRevision((v) => v + 1)
    setSelected([])
  }
  const changed = async () => {
    window.dispatchEvent(new Event('vmcp:ownership-changed'))
    reload()
  }
  const saved = async (message: string) => {
    setReview(null)
    setRequesting(false)
    notify({ title: message })
    await changed()
  }
  const canEdit = !!review && actionable(review)
  const decisionAllowed = (next: ToolGrant['status']) => !!review && allowed(review, next)
  const decide = (grant: ToolGrant, next: ToolGrant['status']) =>
    run(async () => {
      if ((next === 'rejected' || next === 'revoked') && !decisionReason.trim()) {
        setError('Enter a decision reason.')
        return
      }
      if (!decisionAllowed(next)) return
      if (
        !(await confirm({
          title: `${next === 'approved' ? 'Approve' : next === 'rejected' ? 'Reject' : 'Revoke'} tool access?`,
          description: `${grant.virtualServer} → ${grant.upstream} / ${grant.tool}. ${next === 'approved' ? 'This grants permission to expose the tool on this virtual server.' : 'The tool will no longer be available through this grant after the configuration updates.'}`,
          confirmLabel:
            next === 'approved'
              ? 'Approve access'
              : next === 'rejected'
                ? 'Reject request'
                : 'Revoke access',
          tone: next === 'revoked' ? 'danger' : 'warning',
        }))
      )
        return
      setError('')
      try {
        await api.saveToolGrant({
          ...grant,
          status: next,
          reason: decisionReason.trim() || grant.reason,
        })
        await saved(`Tool access ${next}`)
      } catch (failure) {
        setError(failure instanceof Error ? failure.message : String(failure))
      }
    })
  const header = (
    <header
      className={
        'flex flex-wrap items-center justify-between gap-3' +
        (upstream ? ' panel-header border-b border-line' : '')
      }
    >
      <div>
        {upstream ? (
          <h2 className="text-sm font-semibold">Tool access</h2>
        ) : (
          <h1 className="page-title">Tool access</h1>
        )}
        <p className={upstream ? 'mt-1 text-xs text-ink-muted' : 'supporting-copy'}>
          Review which virtual servers can expose {upstream ? 'these' : 'upstream'} tools.
        </p>
      </div>
      <div className="flex flex-wrap gap-2">
        <button
          className={btn}
          onClick={() => {
            reload()
            window.dispatchEvent(new Event('vmcp:ownership-changed'))
          }}
        >
          Refresh list
        </button>
        {!upstream && request.can('request') && (
          <button className={primary} onClick={() => setRequesting(true)}>
            Request access
          </button>
        )}
      </div>
    </header>
  )
  return (
    <div className={upstream ? 'layout-stack' : 'page-layout'}>
      {!upstream && header}
      <section className="surface-card overflow-hidden">
        {upstream && header}
        <div className="panel-body flex flex-wrap items-center justify-between gap-3 border-b border-line">
          <div className="flex flex-wrap gap-1" role="group" aria-label="Access request status">
            {(queue === 'review' ? [''] : ['pending', 'approved', 'rejected', 'revoked', '']).map(
              (s) => (
                <button
                  key={s}
                  className={
                    btn +
                    ' aria-pressed:bg-accent-50 aria-pressed:text-accent-700 aria-pressed:border-accent-200'
                  }
                  aria-pressed={status === s}
                  onClick={() => filter(s)}
                >
                  {s ? title(s) : queue === 'review' ? 'Pending' : 'All'}{' '}
                  <span className="tabular-nums">
                    {s ? (counts[s] ?? 0) : Object.values(counts).reduce((a, b) => a + b, 0)}
                  </span>
                </button>
              ),
            )}
          </div>
          {!upstream && (
            <Select
              aria-label="Request queue"
              className={input + ' w-full sm:w-52'}
              value={queue}
              onChange={(e) => {
                const next = new URLSearchParams(params)
                if (e.target.value) next.set('queue', e.target.value)
                else next.delete('queue')
                next.delete('status')
                next.delete('page')
                setParams(next, { replace: true })
                setSelected([])
              }}
            >
              <option value="">All visible requests</option>
              <option value="review">Needs my review</option>
              <option value="outgoing">My servers’ requests</option>
            </Select>
          )}
          <SearchField
            label="Search tool access"
            placeholder="Tool, server, team, project or reason"
            value={search}
            onChange={(v) => {
              setSearch(v)
              filter(status)
            }}
            className="w-full sm:max-w-xs"
          />
          {server && (
            <button className={btn} onClick={() => filter(status, 0, true)}>
              Server: {server} ×
            </button>
          )}
          {(search || status) && (
            <button
              className={btn}
              onClick={() => {
                setSearch('')
                filter('')
              }}
            >
              Clear filters
            </button>
          )}
        </div>
        {!current ? (
          <LoadingState compact label="Loading tool access…" />
        ) : current.error ? (
          <ErrorBox onRetry={reload}>{current.error}</ErrorBox>
        ) : !rows.length ? (
          <EmptyState
            title={
              upstream && status === 'pending' && !query
                ? 'No pending requests'
                : status || query || page
                  ? 'No matching results'
                  : 'No access requests yet'
            }
            description={
              upstream && status === 'pending' && !query
                ? 'New requests will appear here. Select All to see previous decisions.'
                : status || query || page
                  ? 'Try another status or adjust your search.'
                  : 'Requests appear here when a virtual server asks to expose an upstream tool.'
            }
          />
        ) : (
          <>
            {editable.length > 0 && (
              <div className="panel-body flex flex-wrap items-center gap-3 border-b border-line">
                <Checkbox
                  variant="plain"
                  label={'Select page · ' + chosen.length + ' selected'}
                  checked={chosen.length === editable.length}
                  indeterminate={chosen.length > 0 && chosen.length < editable.length}
                  onChange={(e) => toggle(editable, e.target.checked)}
                />
                {actions.map((a) => {
                  const targets = chosen.filter((g) => allowed(g, a))
                  return (
                    editable.some((g) => allowed(g, a)) && (
                      <button
                        key={a}
                        className={btn}
                        disabled={!targets.length}
                        onClick={() => setBulk({ items: targets, status: a })}
                      >
                        {verbs[a]} selected ({targets.length})
                      </button>
                    )
                  )
                })}
                {Array.from(groupGrants(editable))
                  .filter(([, group]) => group.length > 1)
                  .map(([label, group]) => (
                    <Checkbox
                      variant="plain"
                      key={label}
                      label={label + ' · ' + group.length + ' requests'}
                      checked={group.every((g) => selected.includes(grantKey(g)))}
                      indeterminate={
                        group.some((g) => selected.includes(grantKey(g))) &&
                        !group.every((g) => selected.includes(grantKey(g)))
                      }
                      onChange={(e) => toggle(group, e.target.checked)}
                    />
                  ))}
              </div>
            )}
            <DataTable
              caption="Tool access requests"
              columns={['Tool', 'Virtual server', 'Team / project', 'Status', 'Details']}
            >
              {rows.map((g) => (
                <tr key={grantKey(g)} className="border-t border-line hover:bg-canvas/50">
                  <td className="panel-inset py-3">
                    <div className="flex items-center gap-2">
                      {actionable(g) && (
                        <Checkbox
                          variant="plain"
                          label=""
                          aria-label={'Select ' + g.virtualServer + ' ' + g.upstream + ' ' + g.tool}
                          checked={selected.includes(grantKey(g))}
                          onChange={(e) => toggle([g], e.target.checked)}
                        />
                      )}
                      <div className="break-all font-medium">
                        {g.tool}
                        {!upstream && <p className="text-xs text-ink-muted">{g.upstream}</p>}
                      </div>
                    </div>
                  </td>
                  <td className="panel-inset py-3">{g.virtualServer}</td>
                  <td className="panel-inset py-3">
                    {g.consumerTeam || 'Unmanaged'}
                    <p className="text-xs text-ink-muted">{g.consumerProject || '—'}</p>
                  </td>
                  <td className="panel-inset py-3">
                    <Badge tone={grantTone[g.status]}>{title(g.status)}</Badge>
                  </td>
                  <td className="panel-inset py-3">
                    <button
                      className={btn}
                      onClick={() => {
                        setReview(g)
                        setError('')
                        setDecisionReason('')
                      }}
                    >
                      {actionable(g) ? 'Review request' : 'View request'}
                    </button>
                  </td>
                </tr>
              ))}
            </DataTable>
          </>
        )}
        {current?.data && (total > 0 || page > 0) && (
          <Pagination
            allowJump
            page={page}
            pageSize={50}
            total={total}
            onPage={(i) => filter(status, i)}
          />
        )}
      </section>
      {requesting && <AccessRequest onClose={() => setRequesting(false)} onSaved={saved} />}
      {bulk && (
        <BulkGrantDialog {...bulk} onClose={() => setBulk(undefined)} onComplete={changed} />
      )}
      {review && (
        <Modal
          title="Tool access request"
          description="Review the consumer, upstream and reason before making a decision."
          size="wide"
          busy={busy}
          onClose={() => setReview(null)}
          footer={
            <div className="flex flex-wrap justify-end gap-2">
              <button className={btn} onClick={() => setReview(null)}>
                Close
              </button>
              {canEdit && (
                <>
                  {decisionAllowed('approved') && (
                    <Button
                      className={primary}
                      loading={busy}

                      onClick={() => void decide(review, 'approved')}
                    >
                      Approve
                    </Button>
                  )}
                  {decisionAllowed('rejected') && (
                    <Button
                      className={btn}
                      loading={busy}

                      onClick={() => void decide(review, 'rejected')}
                    >
                      Reject
                    </Button>
                  )}
                  {decisionAllowed('revoked') && (
                    <Button
                      className={`${btn} action-danger-outline`}
                      loading={busy}

                      onClick={() => void decide(review, 'revoked')}
                    >
                      Revoke
                    </Button>
                  )}
                </>
              )}
            </div>
          }
        >
          {canEdit && (
            <label className="surface-card panel-body block mb-4 text-sm">
              Decision reason (required for rejection or revocation)
              <textarea
                className={input}
                maxLength={2000}
                rows={3}
                value={decisionReason}
                onChange={(event) => setDecisionReason(event.target.value)}
              />
            </label>
          )}
          {error && (
            <ErrorBox>
              {error} Close this dialog and refresh the list if another owner has updated the
              request.
            </ErrorBox>
          )}
          <dl className="surface-card panel-body divide-y divide-line">
            <DetailRow label="Status">
              <Badge tone={grantTone[review.status]}>{review.status}</Badge>
            </DetailRow>
            <DetailRow label="Virtual server">{review.virtualServer}</DetailRow>
            <DetailRow label="Consumer project">
              {review.consumerProject || 'Not provided'}
            </DetailRow>
            <DetailRow label="Consumer team">
              {review.consumerTeam || 'Default — unmanaged'}
            </DetailRow>
            <DetailRow label="Upstream owner">
              {review.upstreamOwnerTeam || 'Default — unmanaged'}
            </DetailRow>
            <DetailRow label="Upstream">{review.upstream}</DetailRow>
            <DetailRow label="Tool">{review.tool}</DetailRow>
            <DetailRow label="Reason">
              <span className="whitespace-pre-wrap">{review.reason || 'No reason provided.'}</span>
            </DetailRow>
            <DetailRow label="Last changed by">{review.actor || 'Not recorded'}</DetailRow>
            <DetailRow label="Saved version">{review.version}</DetailRow>
          </dl>
          {!canEdit && (
            <p className="mt-5 supporting-copy text-ink-muted">
              Each decision requires its own scoped permission.
            </p>
          )}
        </Modal>
      )}
    </div>
  )
}
