import { LockKeyhole } from 'lucide-react'
import { useState } from 'react'
import { api, ApiError } from '../api'
import Button from '../Button'
import { useNotifications } from '../notifications'
import { input } from '../styles'
import { ErrorBox, Modal } from '../ui'

export default function PlaceLegalHold({ eventId }: { eventId: string }) {
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const { notify } = useNotifications()
  function close() {
    setOpen(false)
    setReason('')
    setError('')
  }
  async function submit() {
    if (busy || !reason.trim()) return
    setBusy(true)
    setError('')
    try {
      const { created } = await api.placeLegalHold(eventId, reason.trim())
      notify({
        title: created ? 'Legal hold placed' : 'A legal hold already exists',
        description: created
          ? 'The record is protected from automatic cleanup.'
          : 'The original reason was kept.',
        tone: created ? 'success' : 'info',
      })
      close()
    } catch (e) {
      setError(
        e instanceof ApiError && [403, 404, 412].includes(e.status)
          ? 'This record is unavailable or your permissions changed. Refresh the audit log.'
          : 'Unable to place the hold. Check the reason and try again.',
      )
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <Button onClick={() => setOpen(true)}>
        <LockKeyhole className="icon-inline" aria-hidden="true" />
        Place legal hold
      </Button>
      {open && (
        <Modal
          title="Place legal hold"
          description="Protect this record and retained evidence sharing its operation or request ID from automatic cleanup."
          busy={busy}
          onClose={close}
          initialFocus="textarea"
          footer={
            <div className="flex justify-end gap-2">
              <Button disabled={busy} onClick={close}>
                Cancel
              </Button>
              <Button
                variant="primary"
                type="submit"
                form="place-legal-hold"
                loading={busy}
                disabled={!reason.trim()}
              >
                Place legal hold
              </Button>
            </div>
          }
        >
          <form
            id="place-legal-hold"
            className="surface-card panel-body space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              void submit()
            }}
          >
            <p className="text-xs text-ink-muted">
              Event ID <span className="block break-all font-mono">{eventId}</span>
            </p>
            <label className="block text-sm font-medium">
              Reason
              <textarea
                required
                disabled={busy}
                maxLength={1000}
                rows={3}
                className={`${input} mt-2 w-full`}
                placeholder="Investigation or case reference"
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </label>
            <p className="supporting-copy text-ink-muted">
              Only a database administrator can release this hold.
            </p>
            {error && <ErrorBox title="Legal hold not confirmed">{error}</ErrorBox>}
          </form>
        </Modal>
      )}
    </>
  )
}
