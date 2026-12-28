import { useState } from 'react'
import MappingModal from './MappingModal'
import { Settings2, Trash2 } from 'lucide-react'
import Button from '../Button'
import { useConfirm } from '../confirmation'
import type { CallerContextConfig, CallerNamespace } from '../api'
import { Switch } from '../SelectionControls'
import { btn, input } from '../styles'

export default function CallerContextEditor({
  value,
  kind,
  onChange,
}: {
  value: CallerContextConfig
  kind: 'mcp' | 'rest'
  onChange?: (value: CallerContextConfig) => void
}) {
  const update = (patch: Partial<CallerContextConfig>) => onChange?.({ ...value, ...patch })
  const internal = value.namespaces.find((n) => n.metaKey === 'vmcp/internal')
  const total = value.namespaces.reduce((sum, group) => sum + group.fields.length, 0)
  return (
    <section aria-label="Caller context" className="surface-card panel-body space-y-4">
      <div>
        <h2 className="panel-title">Client metadata</h2>
        <p className="mt-1 text-xs text-ink-muted">
          Forward selected fields from each tool call’s _meta.{' '}
          {kind === 'rest'
            ? 'Virtual server metadata is configured separately from client values.'
            : 'The vmcp/internal namespace is reserved.'}{' '}
          The upstream validates tokens.
        </p>
      </div>
      <fieldset disabled={!onChange} className="min-w-0 space-y-4">
        {kind === 'rest' && (
          <div className="rounded-xl border border-line bg-canvas p-4 space-y-2">
            <h3 className="text-sm font-semibold">Virtual server metadata</h3>
            <p className="text-xs text-ink-muted">
              Map fields supplied by each virtual server to HTTP headers. These values are readable
              in virtual server configuration and exports. Clients cannot override them.
            </p>
            {internal ? (
              <p className="text-xs font-medium">
                {internal.fields.length} mapped · {internal.fields.filter((f) => f.required).length}{' '}
                required · {value.enabled ? 'Forwarding enabled' : 'Forwarding disabled'}
              </p>
            ) : (
              <Button
                disabled={total >= 16 || value.namespaces.length >= 16}
                onClick={() => {
                  update({
                    enabled: true,
                    namespaces: [...value.namespaces, { metaKey: 'vmcp/internal', fields: [] }],
                  })
                }}
              >
                Add virtual server metadata
              </Button>
            )}
            {!value.enabled && value.namespaces.length > 0 && (
              <p className="text-xs text-amber-800">
                Enabling forwarding also activates existing caller mappings.
              </p>
            )}
          </div>
        )}
        <Switch
          label="Forward caller context"
          checked={value.enabled}
          onChange={(e) =>
            update({
              enabled: e.target.checked,
              namespaces:
                e.target.checked && !value.namespaces.length
                  ? [{ metaKey: 'com.bank/caller-context', fields: [] }]
                  : value.namespaces,
            })
          }
        />
        {value.enabled && (
          <>
            {value.namespaces.map((group, i) => (
              <div
                key={i}
                role="group"
                aria-label={`Namespace ${i + 1}`}
                className="@container space-y-3 rounded-lg border border-line p-3"
              >
                <NamespaceEditor
                  kind={kind}
                  value={group}
                  position={i}
                  remove={() => update({ namespaces: value.namespaces.filter((_, j) => j !== i) })}
                  editable={!!onChange}
                  limit={16 - total + group.fields.length}
                  update={(patch) =>
                    update({
                      namespaces: value.namespaces.map((entry, j) =>
                        j === i ? { ...entry, ...patch } : entry,
                      ),
                    })
                  }
                />
              </div>
            ))}
            <button
              type="button"
              className={btn}
              disabled={total >= 16 || value.namespaces.length >= 16}
              onClick={() =>
                update({ namespaces: [...value.namespaces, { metaKey: '', fields: [] }] })
              }
            >
              Add namespace
            </button>
            <p className="text-xs text-ink-muted">
              {kind === 'mcp'
                ? 'Selected fields retain this namespace in the upstream tool call.'
                : 'Header names must not conflict with static headers or managed authentication. Bearer prefix is only supported for Authorization.'}{' '}
              Use up to 16 fields across all namespaces. Missing optional fields are omitted. Use
              string values up to 8 KiB per field; total metadata is limited to 32 KiB.
            </p>
          </>
        )}
      </fieldset>
    </section>
  )
}

function NamespaceEditor({
  kind,
  value,
  position,
  editable,
  limit,
  remove,
  update,
}: {
  kind: 'rest' | 'mcp'
  value: CallerNamespace
  position: number
  editable: boolean
  limit: number
  remove: () => void
  update: (patch: Partial<CallerNamespace>) => void
}) {
  const [editing, setEditing] = useState(false)
  const confirm = useConfirm()
  const rest = kind === 'rest'
  const namespace = value.metaKey || `Namespace ${position + 1}`
  const count = value.fields.length
  const internal = rest && value.metaKey === 'vmcp/internal'
  return (
    <>
      <div className="flex flex-wrap items-end gap-2">
        <details className="min-w-0 flex-[1_1_14rem] text-xs" open={!internal || undefined}>
          <summary className={internal ? 'cursor-pointer' : 'hidden'}>
            Advanced settings · Virtual server fields
          </summary>
          <label>
            {internal ? 'Namespace' : rest ? 'Client metadata namespace' : 'Metadata namespace'}
            <input
              aria-label={
                position === 0 ? 'Metadata namespace' : 'Metadata namespace ' + (position + 1)
              }
              className={input + ' mt-1'}
              value={value.metaKey}
              placeholder="com.bank/caller-context"
              onChange={(e) => update({ metaKey: e.target.value })}
            />
          </label>
        </details>
        {editable && (
          <div className="ml-auto flex items-center gap-2">
            <Button onClick={() => setEditing(true)}>
              <Settings2 aria-hidden="true" className="icon-control" />
              Configure fields ({count})
            </Button>
            <Button
              variant="ghost"
              iconOnly
              title="Remove namespace"
              aria-label={`Remove namespace ${position + 1}`}
              onClick={async () => {
                if (
                  await confirm({
                    title: 'Remove namespace?',
                    description: `Remove “${namespace}”${count ? ` and its ${count} ${count === 1 ? 'field' : 'fields'}` : ''} from this draft?`,
                    confirmLabel: 'Remove namespace',
                  })
                )
                  remove()
              }}
            >
              <Trash2 aria-hidden="true" className="icon-control" />
            </Button>
          </div>
        )}
      </div>
      {rest && value.metaKey === 'vmcp/internal' && (
        <p className="text-xs text-ink-muted">
          Values come from the virtual server. Clients cannot override them. Configure required
          values on every active server first.
        </p>
      )}
      {count > 0 && (
        <ul className="flex flex-wrap gap-2">
          {value.fields.map((field, i) => (
            <li
              key={i}
              className="flex min-w-0 flex-wrap items-center gap-x-2 rounded-md bg-canvas px-2 py-1 text-xs"
            >
              <code className="break-all">{field.name}</code>
              {rest && (
                <>
                  <span aria-label="maps to">→</span>
                  <code className="break-all">{field.header}</code>
                </>
              )}
              {field.required && <span className="text-ink-muted">Required</span>}
              {field.bearer && <span className="text-ink-muted">Bearer</span>}
            </li>
          ))}
        </ul>
      )}
      {editing && editable && (
        <MappingModal
          kind={kind}
          namespace={namespace}
          limit={limit}
          rows={value.fields.map(({ name, header, ...options }) => ({
            source: name,
            target: header ?? '',
            ...options,
          }))}
          onClose={() => setEditing(false)}
          onApply={(rows) => {
            update({
              fields: rows.map(({ source, target, ...options }) => ({
                name: source,
                ...(rest ? { header: target } : {}),
                ...options,
              })),
            })
            setEditing(false)
          }}
        />
      )}
    </>
  )
}
