import { useChangeMode } from '../changes'
import { Save } from 'lucide-react'
import Button from '../Button'

export default function EditorSaveBar({
  dirty = false,
  status,
  detail,
  attention,
  busy,
  disabled,
  onSave,
  onCancel,
  busyLabel = 'Saving…',
  saveLabel = 'Save',
}: {
  dirty?: boolean
  status: string
  detail: string
  attention?: { message: string; go: () => void }
  busy: boolean
  disabled: boolean
  onSave: () => void
  onCancel: () => void
  busyLabel?: string
  saveLabel?: string
}) {
  const enabled = useChangeMode()
  return (
    <div className="sticky top-0 z-20 flex flex-wrap items-center justify-between gap-2 surface-card px-3 py-2 sm:px-5 sm:py-3 shadow-floating">
      <div className="min-w-0 flex-1 basis-32">
        <p role="status" className={(attention ? 'hidden sm:block ' : '') + 'text-xs font-medium'}>
          {status} {dirty && <span className="text-amber-800"> · Unsaved changes</span>}
        </p>
        {attention ? (
          <button
            type="button"
            disabled={busy}
            onClick={attention.go}
            className="text-left text-xs font-medium text-amber-800 underline underline-offset-2"
          >
            {attention.message}
          </button>
        ) : (
          <p className="mt-1 hidden sm:block text-xs text-ink-muted">{detail}</p>
        )}
        {enabled && (
          <p className="text-xs text-ink-muted">
            Configuration changes require approval before they take effect.
          </p>
        )}
      </div>
      <div className="flex shrink-0 gap-1 sm:gap-2">
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
        <Button
          variant="primary"
          disabled={disabled}
          loading={busy}
          loadingLabel={busyLabel}
          onClick={onSave}
        >
          <Save aria-hidden="true" className="icon-inline" />
          {enabled ? 'Submit for approval' : saveLabel}
        </Button>
      </div>
    </div>
  )
}
