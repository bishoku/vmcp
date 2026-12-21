import { useEffect, useLayoutEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { api, ApiError } from './api'
import { registerReviewer, type ChangeRequest, type Review } from './changes'
import { Modal } from './ui'
import Button from './Button'
import { input, btn } from './styles'
import DateTimeField from './DateTimeField'
import { parseLocalDateTime } from './date-time'

const format = (at: string) => new Date(at).toLocaleString()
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
                <span>
                  {i.slug} · {i.project}
                </span>
                <span>{i.tools} tools</span>
              </div>
            ))}
          </details>
        ))}
    </section>
  )
}
function Diff({ change: c }: { change: ChangeRequest }) {
  return (
    <div className="space-y-3 text-sm">
      <p className="font-medium capitalize">
        {c.operation} {label(c.kind)} · <span className="font-mono normal-case">{c.slug}</span>
      </p>
      {c.kind === 'upstream' && c.operation !== 'create' && c.status !== 'applied' && (
        <Impact slug={c.slug} />
      )}
      <div className="divide-y divide-line rounded-xl border border-line">
        {Object.entries(c.changes ?? {}).map(([name, d]) => (
          <div key={name} className="p-3">
            <strong className="capitalize">
              {label(name.replace(/([a-z])([A-Z])/g, '$1 $2'))}
            </strong>
            {d.redacted ? (
              <span className="ml-3 text-ink-muted">Changed · hidden value</span>
            ) : (
              <div className="mt-1 grid gap-2 sm:grid-cols-2">
                {(['old', 'new'] as const).map((k) => (
                  <div key={k} className="min-w-0">
                    <span className="text-xs text-ink-muted">
                      {k === 'old' ? 'Before' : 'After'}
                    </span>
                    <pre className="max-h-48 overflow-auto text-xs whitespace-pre-wrap break-all">
                      {JSON.stringify(d[k], null, 2) ?? '—'}
                    </pre>
                  </div>
                ))}
              </div>
            )}
          </div>
        ))}
      </div>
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
      size="wide"
      title={saved ? 'Change request submitted' : 'Submit change request'}
      busy={busy}
      onClose={() => close(!!saved)}
      footer={
        saved ? (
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
        )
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
          <Diff change={review.preview} />
          <label className="block text-sm font-medium">
            Reason for change
            <textarea
              required
              className={input + ' mt-2'}
              rows={3}
              value={reason}
              onChange={(e) => describe(e.target.value)}
            />
          </label>
          <DateTimeField
            name="applyAt"
            label="Apply at"
            emptyLabel="Select date and time"
            value={at}
            onChange={schedule}
            hint={'Required · ' + Intl.DateTimeFormat().resolvedOptions().timeZone}
          />
          <p className="text-sm text-ink-muted">
            The current configuration stays live until the request is approved and the scheduled
            time arrives.
          </p>
          {error && <p role="alert">{error}</p>}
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
export function Requests({ target }: { target?: Target }) {
  const [status, filter] = useState(target ? '' : 'pending_approval'),
    [offset, page] = useState(0),
    [result, set] = useState<Awaited<ReturnType<typeof api.changes>>>(),
    [error, fail] = useState(''),
    [revision, reload] = useState(0)
  const query = new URLSearchParams({ ...target, status, offset: String(offset) }).toString()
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
        <h1 className="page-title">Change requests</h1>
        <Button onClick={() => reload(revision + 1)}>Refresh</Button>
      </header>
      <div className="flex flex-wrap gap-2">
        {['pending_approval', 'scheduled', 'history', ''].map((s) => (
          <Button
            key={s}
            aria-pressed={s === status}
            variant={s === status ? 'primary' : 'secondary'}
            className="capitalize"
            onClick={() => {
              if (s === status) {
                reload(revision + 1)
                return
              }
              filter(s)
              page(0)
              set(undefined)
            }}
          >
            {label(s) || 'All'}
          </Button>
        ))}
      </div>
      {error ? (
        <p role="alert">{error}</p>
      ) : !result ? (
        <p>Loading…</p>
      ) : (
        <div className="surface-card divide-y divide-line">
          {!result.items.length && (
            <p className="panel-body text-ink-muted">No matching change requests.</p>
          )}
          {result.items.map((c) => (
            <Link
              className="grid gap-3 p-4 text-sm hover:bg-accent-50 md:grid-cols-4"
              key={c.id}
              to={path(c.id)}
            >
              <div className="break-all">
                <strong>{c.slug}</strong>
                <p className="capitalize text-ink-muted">
                  {c.operation} {label(c.kind)}
                </p>
              </div>
              <div className="capitalize">{label(c.status)}</div>
              <div>By {c.requestedBy}</div>
              <div>Apply at {format(c.applyAt)}</div>
            </Link>
          ))}
        </div>
      )}
      <div className="flex gap-2">
        {offset > 0 && <Button onClick={() => page(offset - 50)}>Previous</Button>}
        {result?.more && <Button onClick={() => page(offset + 50)}>Next</Button>}
      </div>
    </section>
  )
}
export function RequestDetail() {
  const { id = '' } = useParams()
  return <Detail key={id} id={id} />
}
function Detail({ id }: { id: string }) {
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
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="page-title">Change request · {id.slice(0, 8)}</h1>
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
      <section className="surface-card panel-body space-y-3">
        <p className="font-semibold capitalize">{label(c.status)}</p>
        <p>
          Requested by {c.requestedBy} · Apply at {format(c.applyAt)}
        </p>
        <p className="whitespace-pre-wrap break-words">{c.reason}</p>
        <Diff change={c} />
      </section>
      <section className="surface-card panel-body space-y-3">
        <h2 className="font-semibold">Activity</h2>
        {c.events?.map((e, i) => (
          <div className="text-sm" key={i}>
            <span className="capitalize">{e.action}</span> · {e.actor} · {format(e.at)}{' '}
            <span>
              {e.externalReference} {e.comment}
            </span>
          </div>
        ))}
      </section>
      {!action && error && <p role="alert">{error}</p>}
      {action && (
        <Modal
          title={action[0].toUpperCase() + action.slice(1) + ' request'}
          busy={busy}
          onClose={() => select('')}
          footer={
            <>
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
            </>
          }
        >
          <div className="space-y-3">
            {late && (
              <p role="alert">
                The scheduled time has passed. Approval will apply the change immediately.
              </p>
            )}
            <label>
              Comment (optional)
              <textarea className={input} value={comment} onChange={(e) => note(e.target.value)} />
            </label>
            {error && <p role="alert">{error}</p>}
          </div>
        </Modal>
      )}
    </div>
  )
}
