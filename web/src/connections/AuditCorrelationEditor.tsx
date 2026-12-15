import type { AuditCorrelation } from '../api'
import { FormField } from '../FormField'
import { btn, input } from '../styles'
import ConfigurationGroup from './ConfigurationGroup'

export default function AuditCorrelationEditor({
  value,
  onChange,
  disabled,
  defaultOpen,
}: {
  value: AuditCorrelation
  onChange: (mapping: AuditCorrelation) => void
  disabled: boolean
  defaultOpen: boolean
}) {
  return (
    <ConfigurationGroup
      compact
      title="Audit correlation"
      description={
        Object.values(value).some(Boolean)
          ? 'Client metadata mapping configured'
          : 'Optional client metadata mapping for audit events'
      }
      defaultOpen={defaultOpen}
    >
      <fieldset disabled={disabled} className="m-0 min-w-0 space-y-4 border-0 p-0">
        <p className="text-xs text-ink-muted">
          Paths are JSON Pointers relative to params._meta. Use ~1 for a slash in a metadata key.
          Empty paths disable extraction. Missing or invalid metadata never blocks a tool call. IDs
          are stored as searchable audit metadata even when payload capture is off; use
          non-sensitive identifiers. Use a distinct root ID for each conversation across all callers
          sharing this credential.
        </p>
        <div className="flex flex-wrap gap-2">
          <button
            type="button"
            className={btn}
            onClick={() =>
              onChange({
                conversationId: '/antigravity.google~1conversation_id',
                rootConversationId: '/antigravity.google~1root_conversation_id',
              })
            }
          >
            Use Antigravity mapping
          </button>
          <button type="button" className={btn} onClick={() => onChange({})}>
            Disable correlation
          </button>
        </div>
        {(['conversationId', 'rootConversationId', 'turnId'] as const).map((field) => (
          <FormField
            key={field}
            name={`auditCorrelation.${field}`}
            label={
              field === 'conversationId'
                ? 'Conversation ID path'
                : field === 'rootConversationId'
                  ? 'Root conversation ID path'
                  : 'Turn ID path'
            }
          >
            <input
              maxLength={512}
              className={`${input} mt-2`}
              value={value[field] ?? ''}
              onChange={(e) =>
                onChange({
                  ...value,
                  [field]: e.target.value,
                })
              }
            />
          </FormField>
        ))}
      </fieldset>
    </ConfigurationGroup>
  )
}
