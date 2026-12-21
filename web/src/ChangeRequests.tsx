import { useEffect, useLayoutEffect, useState } from 'react'
import { Link, useParams, useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { api, ApiError } from './api'
import { registerReviewer, type ChangeRequest, type Review } from './changes'
import { ArrowLeft, ChevronRight, ClipboardList, RefreshCw } from 'lucide-react'
import { FormField } from './FormField'
import { StatusBadge } from './Badge'
import { ErrorBox, Modal } from './ui'
import Button from './Button'
import { input, btn } from './styles'
import DateTimeField from './DateTimeField'
import { parseLocalDateTime } from './date-time'

const format = (at: string) =>
  new Date(at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
const label = (s: string) => s.replaceAll('_', ' ')
const errorText = (e: unknown) =>
  e instanceof Error ? e.message : 'Unable to load change requests.'
const path = (id: string) => '/change-requests/' + id
type Target = { kind: ChangeRequest['kind']; slug: string }

export function Impact({ slug }: { slug: string }) {
  const [items, set] = useState<Awaited<ReturnType<typeof api.impact>>['items']>()
  const [error, fail] = useState('')
  useEffect(() => {
    let live = true
    api.impact(slug).then(
      (v) => {
        if (live) set(v.items)
      },
      (e) => {
        if (live) fail(errorText(e))
      },
    )
    return () => {
      live = false
    }
  }, [slug])
  return (
    <section className="surface-inset p-4 text-sm">
      <h3 className="font-semibold">Affected virtual servers</h3>
      {error ||
        (!items ? (
          'Checking dependencies…'
        ) : items.length === 0 ? (
          'No visible dependencies.'
        ) : (
          <details open={items.length <= 4}>
            <summary className="cursor-pointer py-1">{items.length} visible</summary>
            {items.map((i) => (
              <div className="flex flex-wrap justify-between gap-2 py-1" key={i.slug}>
                <span className="[overflow-wrap:anywhere]">
                  {i.slug} · {i.project}
                </span>
                <span>
                  {i.tools} {i.tools === 1 ? 'tool' : 'tools'}
                </span>
              </div>
            ))}
          </details>
        ))}
    </section>
  )
}
function Resource({ change: c }: { change: ChangeRequest }) {
  return (
    <div className="min-w-0 text-sm">
      <p className="font-semibold [overflow-wrap:anywhere]">{c.slug}</p>
      <p className="mt-1 text-xs text-ink-muted first-letter:uppercase">
        {label(c.operation)} {label(c.kind)}
      </p>
    </div>
  )
}
function Dependencies({ change: c }: { change: ChangeRequest }) {
  return c.kind === 'upstream' && c.operation !== 'create' && c.status !== 'applied' ? (
    <Impact slug={c.slug} />
  ) : null
}
function Diff({ change: c }: { change: ChangeRequest }) {
  const fields = Object.entries(c.changes ?? {})
  const columns =
    c.operation === 'create'
      ? (['new'] as const)
      : c.operation === 'delete'
        ? (['old'] as const)
        : (['old', 'new'] as const)
  return (
    <div className="divide-y divide-line text-sm">
      {!fields.length && <p className="py-3 text-ink-muted">No field changes to display.</p>}
      {fields.map(([name, d]) => (
        <div key={name} className="grid gap-2 py-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]">
          <div className="font-medium break-words first-letter:uppercase">
            {label(name.replace(/([a-z])([A-Z])/g, '$1 $2')).replace(/^url$/i, 'URL')}
          </div>
          {d.redacted ? (
            <span className="text-ink-muted">Changed · hidden value</span>
          ) : (
            <div className="grid min-w-0 gap-2 sm:grid-flow-col sm:auto-cols-fr">
              {columns.map((k) => (
                <div key={k} className="min-w-0">
                  {columns.length > 1 && (
                    <p className="mb-1 text-xs text-ink-muted">
                      {k === 'old' ? 'Before' : 'After'}
                    </p>
                  )}
                  <pre className="max-h-48 overflow-auto text-xs whitespace-pre-wrap [overflow-wrap:anywhere]">
                    {typeof d[k] === 'string' && d[k] !== ''
                      ? d[k]
                      : (JSON.stringify(d[k], null, 2) ?? '—')}
                  </pre>
                </div>
              ))}
            </div>
          )}
        </div>
      ))}
    </div>
  )
}
export function ChangeReview({ enabled }: { enabled: boolean }) {
  const [review, set] = useState<Review>()
  useLayoutEffect(() => {
    if (enabled) return registerReviewer(set)
  }, [enabled])
  return review ? (
    <Submission
      review={review}
      close={(ok) => {
        review.finish(ok)
        if (ok) window.dispatchEvent(new Event('vmcp:requests'))
        set(undefined)
      }}
    />
  ) : null
}
function Submission({ review, close }: { review: Review; close: (ok: boolean) => void }) {
  const [reason, describe] = useState(''),
    [at, schedule] = useState(''),
    [error, fail] = useState(''),
    [busy, wait] = useState(false),
    [saved, save] = useState<ChangeRequest>()
  const date = parseLocalDateTime(at)
  const submit = async () => {
    if (!date || !reason.trim()) return
    wait(true)
    try {
      save(await review.submit(reason.trim(), date.toISOString()))
    } catch (e) {
      fail(errorText(e))
    } finally {
      wait(false)
    }
  }
  return (
    <Modal
      whiteBody
      title={saved ? 'Change request submitted' : 'Submit change request'}
      busy={busy}
      onClose={() => close(!!saved)}
      footer={
        <div className="flex flex-wrap justify-end gap-2">
          {saved ? (
            <Button onClick={() => close(true)}>Done</Button>
          ) : (
            <>
              <Button disabled={busy} onClick={() => close(false)}>
                Cancel
              </Button>
              <Button
                variant="primary"
                loading={busy}
                disabled={!date || !reason.trim()}
                onClick={submit}
              >
                Submit for approval
              </Button>
            </>
          )}
        </div>
      }
    >
      {saved ? (
        <div className="space-y-4">
          <p>Waiting for approval · {format(saved.applyAt)}</p>
          <a className={btn} target="_blank" rel="noreferrer" href={path(saved.id)}>
            View request in new tab
          </a>
          <p className="text-sm text-ink-muted">
            Keep this link to track or cancel your request. Token users must sign in again in a new
            tab.
          </p>
        </div>
      ) : (
        <div className="space-y-5">
          <Resource change={review.preview} />
          <FormField name="reason" label="Reason for change" required>
            <textarea
              required
              className={input}
              rows={3}
              value={reason}
              placeholder="What needs to change and why?"
              onChange={(e) => describe(e.target.value)}
            />
          </FormField>
          <DateTimeField
            required
            name="applyAt"
            label="Apply at"
            emptyLabel="Clear"
            value={at}
            onChange={schedule}
            hint={'Local time · ' + zone}
          />
          <p className="supporting-copy text-ink-muted">
            Changes take effect at the scheduled time after approval. If approved later, they take
            effect immediately.
          </p>
          <Dependencies change={review.preview} />
          <details className="rounded-xl border border-line px-4">
            <summary className="cursor-pointer py-3 text-sm font-medium">
              Review changes ({Object.keys(review.preview.changes ?? {}).length})
            </summary>
            <Diff change={review.preview} />
          </details>
          {error && <ErrorBox>{error}</ErrorBox>}
        </div>
      )}
    </Modal>
  )
}
export function Locked({ change }: { change: ChangeRequest }) {
  return (
    <div className="surface-inset flex flex-wrap items-center justify-between gap-3 p-4 text-sm">
      <span>Editing is locked while this request is {label(change.status)}.</span>
      <Link className={btn} to={path(change.id)}>
        View request
      </Link>
    </div>
  )
}
const filters = [
  {
    value: 'pending_approval',
    title: 'Pending approval',
    empty: 'No requests are waiting for approval.',
  },
  { value: 'scheduled', title: 'Scheduled', empty: 'No changes are scheduled.' },
  { value: 'history', title: 'History', empty: 'No completed requests yet.' },
  { value: '', title: 'All', empty: 'No change requests yet.' },
]
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
export function Requests({ target }: { target?: Target }) {
  const [params, setParams] = useSearchParams()
  const [local, setLocal] = useState({ status: '', offset: 0 })
  const status = target ? local.status : (params.get('status') ?? 'pending_approval')
  const current = filters.find((f) => f.value === status) ?? filters[0]
  const rawOffset = Number(params.get('offset'))
  const offset = target
    ? local.offset
    : Number.isSafeInteger(rawOffset) && rawOffset > 0
      ? rawOffset
      : 0
  const show = (status: string, offset: number) => {
    if (target) setLocal({ status, offset })
    else setParams({ status, offset: String(offset) }, { replace: true })
    set(undefined)
    fail('')
  }
  const [result, set] = useState<Awaited<ReturnType<typeof api.changes>>>(),
    [error, fail] = useState(''),
    [revision, reload] = useState(0)
  const refresh = () => reload((r) => r + 1)
  const query = new URLSearchParams({
    ...target,
    status: current.value,
    offset: String(offset),
  }).toString()
  useEffect(() => {
    let live = true
    api.changes(query).then(
      (v) => {
        if (live) {
          set(v)
          fail('')
        }
      },
      (e) => {
        if (live) fail(errorText(e))
      },
    )
    return () => {
      live = false
    }
  }, [query, revision])
  return (
    <section className={target ? 'space-y-4' : 'page-layout'}>
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          {target ? (
            <h2 className="font-semibold">Change requests</h2>
          ) : (
            <>
              <h1 className="page-title">Change requests</h1>
              <p className="page-description mt-1">
                Review proposed changes to upstreams and virtual servers.
              </p>
            </>
          )}
        </div>
        <Button onClick={refresh}>
          <RefreshCw aria-hidden="true" className="icon-inline" />
          Refresh
        </Button>
      </header>
      <div className="surface-card overflow-hidden">
        <div className="panel-header flex flex-wrap items-center justify-between gap-3 border-b border-line">
          <div
            role="group"
            aria-label="Request status"
            className="grid w-full grid-cols-2 gap-2 sm:flex sm:w-auto sm:flex-wrap"
          >
            {filters.map((f) => (
              <Button
                key={f.value}
                aria-pressed={f === current}
                variant={f === current ? 'primary' : 'secondary'}
                onClick={() => (f === current ? refresh() : show(f.value, 0))}
              >
                {f.title}
              </Button>
            ))}
          </div>
          <span className="text-xs text-ink-muted">Local time · {zone}</span>
        </div>
        {error ? (
          <div className="panel-body">
            <ErrorBox onRetry={refresh}>{error}</ErrorBox>
          </div>
        ) : !result ? (
          <p role="status" className="panel-body text-sm text-ink-muted">
            Loading requests…
          </p>
        ) : !result.items.length ? (
          <div
            role="status"
            className="grid justify-items-center gap-3 px-4 py-12 text-sm text-ink-muted"
          >
            <ClipboardList aria-hidden="true" className="size-6" />
            {offset ? 'No more requests.' : current.empty}
          </div>
        ) : (
          <div className="divide-y divide-line">
            <div
              aria-hidden="true"
              className="hidden gap-4 bg-canvas px-5 py-3 text-xs font-medium text-ink-muted lg:grid lg:grid-cols-[1.5fr_1fr_1fr_1fr_1rem]"
            >
              <span>Resource</span>
              <span>Status</span>
              <span>Requested by</span>
              <span>Apply at</span>
            </div>
            {result.items.map((c) => (
              <Link
                key={c.id}
                to={path(c.id)}
                state={{ fromRequests: true }}
                className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-3 px-5 py-4 text-sm hover:bg-accent-50 focus-visible:outline-offset-[-2px] lg:grid-cols-[1.5fr_1fr_1fr_1fr_1rem] lg:gap-4"
              >
                <Resource change={c} />
                <StatusBadge status={c.status} className="justify-self-start capitalize" />
                <div className="col-span-2 min-w-0 [overflow-wrap:anywhere] lg:col-auto">
                  <span className="text-ink-muted lg:sr-only">Requested by </span>
                  {c.requestedBy}
                </div>
                <div className="col-span-2 flex items-center gap-1 lg:col-auto">
                  <span className="text-ink-muted lg:sr-only">Apply at </span>
                  <time dateTime={c.applyAt}>{format(c.applyAt)}</time>
                  <ChevronRight
                    aria-hidden="true"
                    className="icon-inline ml-auto shrink-0 text-ink-muted lg:hidden"
                  />
                </div>
                <ChevronRight
                  aria-hidden="true"
                  className="icon-inline hidden justify-self-end text-ink-muted lg:block"
                />
              </Link>
            ))}
          </div>
        )}
        {(offset > 0 || result?.more) && (
          <div className="panel-footer flex items-center justify-end gap-2 border-t border-line">
            <span className="mr-auto text-sm text-ink-muted">
              Page {Math.floor(offset / 50) + 1}
            </span>
            <Button
              disabled={!offset}
              onClick={() => show(current.value, Math.max(0, offset - 50))}
            >
              Previous
            </Button>
            <Button disabled={!result?.more} onClick={() => show(current.value, offset + 50)}>
              Next
            </Button>
          </div>
        )}
      </div>
    </section>
  )
}
export function RequestDetail() {
  const { id = '' } = useParams()
  return <Detail key={id} id={id} />
}
function Detail({ id }: { id: string }) {
  const location = useLocation()
  const navigate = useNavigate()
  const [c, set] = useState<ChangeRequest>(),
    [action, choose] = useState(''),
    [comment, note] = useState(''),
    [error, fail] = useState(''),
    [busy, wait] = useState(false),
    [late, warn] = useState(false)
  useEffect(() => {
    let live = true
    const load = () =>
      api.change(id).then(
        (v) => {
          if (live) set(v)
        },
        (e) => {
          if (live) fail(errorText(e))
        },
      )
    void load()
    const timer = setInterval(load, 30000)
    return () => {
      live = false
      clearInterval(timer)
    }
  }, [id])
  if (!c) return <p className="page-layout">{error || 'Loading…'}</p>
  const select = (a: string) => {
    choose(a)
    note('')
    fail('')
    warn(a === 'approve' && Date.parse(c.applyAt) <= Date.now())
  }
  const decide = async () => {
    wait(true)
    try {
      await api.decide(id, action, comment, late)
      choose('')
      set(await api.change(id))
      window.dispatchEvent(new Event('vmcp:requests'))
    } catch (e) {
      if (e instanceof ApiError && e.code === 'apply_time_passed') warn(true)
      else fail(errorText(e))
    } finally {
      wait(false)
    }
  }
  return (
    <div className="page-layout">
      {location.state?.fromRequests && (
        <Button variant="ghost" onClick={() => navigate(-1)}>
          <ArrowLeft aria-hidden="true" className="icon-inline" />
          Back to requests
        </Button>
      )}
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="page-title">Change request · {id.slice(0, 8)}</h1>
          <StatusBadge status={c.status} className="capitalize" />
        </div>
        <div className="flex flex-wrap gap-2">
          {c.canCancel && <Button onClick={() => select('cancel')}>Cancel request</Button>}
          {c.canManage && c.status === 'pending_approval' && (
            <Button variant="danger-outline" onClick={() => select('reject')}>
              Reject
            </Button>
          )}
          {c.canApprove && (
            <Button variant="primary" onClick={() => select('approve')}>
              Approve
            </Button>
          )}
        </div>
      </header>
      <section className="surface-card panel-body space-y-5">
        <div className="grid gap-4 text-sm sm:grid-cols-3">
          <Resource change={c} />
          <div className="break-words">
            <p className="mb-1 text-xs text-ink-muted">Requested by</p>
            {c.requestedBy}
          </div>
          <div>
            <p className="mb-1 text-xs text-ink-muted">Apply at · {zone}</p>
            {format(c.applyAt)}
          </div>
        </div>
        <div className="border-t border-line pt-4 text-sm">
          <h2 className="mb-2 font-semibold">Reason for change</h2>
          <p className="whitespace-pre-wrap break-words">{c.reason}</p>
        </div>
        <Dependencies change={c} />
      </section>
      <section className="surface-card">
        <h2 className="panel-header border-b border-line font-semibold">Changes</h2>
        <div className="panel-body">
          <Diff change={c} />
        </div>
      </section>
      <section className="surface-card">
        <h2 className="panel-header border-b border-line font-semibold">Activity</h2>
        <ol className="panel-body divide-y divide-line">
          {c.events?.map((e, i) => (
            <li className="py-3 text-sm break-words first:pt-0 last:pb-0" key={i}>
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <span>
                  <strong className="capitalize">{label(e.action)}</strong> · {e.actor}
                </span>
                <time dateTime={e.at} className="text-xs text-ink-muted">
                  {format(e.at)}
                </time>
              </div>
              {e.comment && <p className="mt-2 whitespace-pre-wrap">{e.comment}</p>}
              {e.externalReference && (
                <p className="mt-1 text-xs text-ink-muted">Reference · {e.externalReference}</p>
              )}
            </li>
          ))}
        </ol>
      </section>
      {!action && error && <ErrorBox>{error}</ErrorBox>}
      {action && (
        <Modal
          whiteBody
          title={action[0].toUpperCase() + action.slice(1) + ' request'}
          busy={busy}
          onClose={() => select('')}
          footer={
            <div className="flex flex-wrap justify-end gap-2">
              <Button disabled={busy} onClick={() => select('')}>
                Back
              </Button>
              <Button
                loading={busy}
                variant={action === 'approve' ? 'primary' : 'danger'}
                className="capitalize"
                onClick={decide}
              >
                {late ? 'Approve and apply now' : action[0].toUpperCase() + action.slice(1)}
              </Button>
            </div>
          }
        >
          <div className="space-y-3">
            <Resource change={c} />
            <p className="text-sm text-ink-muted">
              Apply at {format(c.applyAt)} · {zone}
            </p>
            {late && (
              <p
                role="alert"
                className="rounded-xl border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900"
              >
                The scheduled time has passed. Approval will apply the change immediately.
              </p>
            )}
            <label className="block text-sm font-medium">
              Comment (optional)
              <textarea
                rows={3}
                className={input + ' mt-2'}
                value={comment}
                onChange={(e) => note(e.target.value)}
              />
            </label>
            {error && <p role="alert">{error}</p>}
          </div>
        </Modal>
      )}
    </div>
  )
}
