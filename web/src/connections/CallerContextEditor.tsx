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
  const total = value.namespaces.reduce((sum, group) => sum + group.fields.length, 0)
  return (
    <section aria-label="Caller context" className="surface-card panel-body space-y-4">
      <div>
        <h2 className="panel-title">Caller context</h2>
        <p className="mt-1 text-xs text-ink-muted">
          Forward selected fields from each tool call’s _meta.{' '}
          {kind === 'rest'
            ? 'Use vmcp/internal for values configured on each virtual server.'
            : 'The vmcp/internal namespace is reserved.'}{' '}
          The upstream validates tokens.
        </p>
      </div>
      <fieldset disabled={!onChange} className="min-w-0 space-y-4">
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
                className="space-y-3 rounded-lg border border-line p-3"
              >
                <NamespaceEditor
                  kind={kind}
                  value={group}
                  position={i}
                  limit={total >= 16}
                  update={(patch) =>
                    update({
                      namespaces: value.namespaces.map((entry, j) =>
                        j === i ? { ...entry, ...patch } : entry,
                      ),
                    })
                  }
                />
                <button
                  type="button"
                  className={btn}
                  onClick={() => update({ namespaces: value.namespaces.filter((_, j) => j !== i) })}
                >
                  Remove namespace {i + 1}
                </button>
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
  limit,
  update,
}: {
  kind: 'rest' | 'mcp'
  value: CallerNamespace
  position: number
  limit: boolean
  update: (patch: Partial<CallerNamespace>) => void
}) {
  return (
    <>
      <label className="block text-xs">
        Metadata namespace
        <input
          aria-label={position === 0 ? 'Metadata namespace' : `Metadata namespace ${position + 1}`}
          className={`${input} mt-2 w-full`}
          value={value.metaKey}
          placeholder="com.bank/caller-context"
          onChange={(e) => update({ metaKey: e.target.value })}
        />
      </label>
      {kind === 'rest' && value.metaKey === 'vmcp/internal' && (
        <p className="text-xs text-ink-muted">
          Values come from the virtual server. Clients cannot override them. Configure required
          values on every active server first.
        </p>
      )}
      {value.fields.map((field, index) => (
        <div key={index} className="grid gap-3 rounded-lg border border-line p-3 sm:grid-cols-2">
          <label className="text-xs">
            Source field
            <input
              aria-label={`Context field ${index + 1}`}
              className={`${input} mt-2 w-full`}
              value={field.name}
              onChange={(e) =>
                update({
                  fields: value.fields.map((f, i) =>
                    i === index ? { ...f, name: e.target.value } : f,
                  ),
                })
              }
            />
          </label>
          {kind === 'rest' && (
            <label className="text-xs">
              Target HTTP header
              <input
                aria-label={`Context header ${index + 1}`}
                className={`${input} mt-2 w-full`}
                value={field.header ?? ''}
                onChange={(e) =>
                  update({
                    fields: value.fields.map((f, i) =>
                      i === index ? { ...f, header: e.target.value } : f,
                    ),
                  })
                }
              />
            </label>
          )}
          <Switch
            label={`Require context field ${index + 1}`}
            checked={!!field.required}
            onChange={(e) =>
              update({
                fields: value.fields.map((f, i) =>
                  i === index ? { ...f, required: e.target.checked } : f,
                ),
              })
            }
          />
          {kind === 'rest' && (
            <Switch
              label={`Bearer prefix for field ${index + 1}`}
              checked={!!field.bearer}
              onChange={(e) =>
                update({
                  fields: value.fields.map((f, i) =>
                    i === index ? { ...f, bearer: e.target.checked } : f,
                  ),
                })
              }
            />
          )}
          <button
            type="button"
            className={`${btn} justify-self-start`}
            onClick={() => update({ fields: value.fields.filter((_, i) => i !== index) })}
          >
            Remove context field {index + 1}
          </button>
        </div>
      ))}
      <button
        type="button"
        className={btn}
        disabled={limit}
        onClick={() =>
          update({
            fields: [...value.fields, { name: '', ...(kind === 'rest' ? { header: '' } : {}) }],
          })
        }
      >
        Add context field
      </button>
    </>
  )
}
