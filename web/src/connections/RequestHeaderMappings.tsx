import { useState } from 'react'
import type { RequestHeaderMapping } from '../api'
import MappingModal from './MappingModal'
import { FormGroup } from '../FormField'
import { btn } from '../styles'
import { ServerPanel } from './ServerPanels'
import { ArrowRightLeft } from 'lucide-react'

export default function RequestHeaderMappings({
  value,
  onChange,
}: {
  value: RequestHeaderMapping[]
  onChange?: (rules: RequestHeaderMapping[]) => void
}) {
  const [editing, setEditing] = useState(false)
  return (
    <FormGroup name="requestHeaderMappings" label="Request header mapping configuration">
      <ServerPanel
        title="Request header mappings"
        description="Forward selected HTTP headers from each tool call to this upstream"
        icon={ArrowRightLeft}
        actions={
          onChange && (
            <button className={btn} type="button" onClick={() => setEditing(true)}>
              Configure mappings
            </button>
          )
        }
      >
        <div className="panel-body layout-stack">
          {!value.length ? (
            <p className="text-sm text-ink-muted">No incoming HTTP headers are forwarded.</p>
          ) : (
            value.map((r, i) => (
              <div key={i} className="flex flex-wrap items-center gap-2 text-xs">
                <code className="break-all">{r.source}</code>
                <span aria-label="maps to">→</span>
                <code className="break-all">{r.target}</code>
                <span className="text-ink-muted">{r.required ? 'Required' : 'Optional'}</span>
              </div>
            ))
          )}
          <p className="text-xs text-ink-muted">
            Values are copied unchanged for the current tool call only. Transport and gateway
            authentication headers cannot be mapped.
          </p>
        </div>
        {editing && onChange && (
          <MappingModal
            kind="headers"
            rows={value}
            limit={16}
            onClose={() => setEditing(false)}
            onApply={(rows) => {
              onChange(rows)
              setEditing(false)
            }}
          />
        )}
      </ServerPanel>
    </FormGroup>
  )
}
