import { useChangeMode } from '../changes'
import { Save } from 'lucide-react'
import Button from '../Button'

export default function EditorSaveBar({
  dirty = false,
  status,
  detail,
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
  busy: boolean
  disabled: boolean
  onSave: () => void
  onCancel: () => void
  busyLabel?: string
  saveLabel?: string
}) {
  const enabled = useChangeMode()
  return (
    <div className="sticky top-0 z-20 flex flex-wrap items-center justify-between gap-3 surface-card panel-inset py-4 shadow-floating">
      <div className="min-w-0">
        <p role="status" className="text-xs font-medium">
          {status} {dirty && <span className="text-amber-800"> · Unsaved changes</span>}
        </p>
        <p className="mt-1 text-xs text-ink-muted">{detail}</p>
      </div>
      <div className="flex shrink-0 gap-2">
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
