import { useId } from 'react'
import { btn, input } from '../styles'
import Select from '../Select'
import type { RESTOperation } from '../api'
import { schemaObject } from './rest-tool-preview'
import { argumentKind, Literal } from './rest-arguments'
import { fieldRules } from './rest-operation-summary'

interface Props {
  schema: unknown
  value: unknown
  path: string[]
  change: (value: unknown) => void
  errors: Map<string, string>
  required?: boolean
  operation?: RESTOperation
  pathParameter?: boolean
}

function Fields({ schema, value, path, change, errors, operation }: Props) {
  const s = schemaObject(schema),
    fields = schemaObject(s.properties),
    data = schemaObject(value)
  const keys = [...new Set([...Object.keys(fields), ...Object.keys(data)])]
  const required = Array.isArray(s.required) ? s.required : []
  const locations = new Map(operation?.parameters.map((p) => [p.name, p.in]))
  const render = (k: string) => (
    <Argument
      key={k}
      pathParameter={locations.get(k) === 'path'}
      schema={Object.hasOwn(fields, k) ? fields[k] : undefined}
      value={Object.hasOwn(data, k) ? data[k] : undefined}
      path={[...path, k]}
      errors={errors}
      required={required.includes(k)}
      change={(next) => {
        const copy = { ...data, [k]: next }
        if (next === undefined) delete copy[k]
        change(copy)
      }}
    />
  )
  if (!keys.length) return <p className="text-sm text-ink-muted">No arguments required.</p>
  return (
    <>
      {(operation ? ['path', 'query', 'body'] : ['body']).map((location) => {
        const group = keys.filter((k) => (locations.get(k) ?? 'body') === location)
        if (!group.length) return null
        const optional = group.filter((k) => !required.includes(k))
        const active = optional.filter((k) => Object.hasOwn(data, k))
        const used = active.length > 0
        return (
          <section key={location} className="min-w-0 space-y-3">
            {operation && (
              <h3 className="text-sm font-semibold">
                {location === 'body' ? 'Request body' : location === 'path' ? 'Path' : 'Query'}
              </h3>
            )}
            {group.filter((k) => required.includes(k)).map(render)}
            {!!optional.length && (
              <details
                open={used || undefined}
                onToggle={(e) => {
                  if (used && !e.currentTarget.open) e.currentTarget.open = true
                }}
                className="space-y-3"
              >
                <summary className="cursor-pointer text-sm text-accent-700">
                  Optional parameters ({optional.length}){used && ` · ${active.length} included`}
                </summary>
                {optional.map(render)}
              </details>
            )}
          </section>
        )
      })}
    </>
  )
}

function Argument(props: Props) {
  const { schema, path, value, change, errors, required } = props
  const s = schemaObject(schema)
  const id = useId()
  const error = value === undefined ? undefined : errors.get(JSON.stringify(path))
  const kind = argumentKind(s, path.length)
  const name = path.at(-1)!
  const nullable = Array.isArray(s.type) && s.type.includes('null')
  const numeric = kind === 'integer' || kind === 'number'
  const values =
    kind === 'enum' ? (s.enum as unknown[]) : kind === 'boolean' ? [true, false] : undefined
  const mismatched =
    value !== undefined &&
    value !== null &&
    !(value instanceof Literal) &&
    (values
      ? !values.includes(value)
      : kind === 'array'
        ? !Array.isArray(value)
        : kind === 'object'
          ? Array.isArray(value) || typeof value !== 'object'
          : typeof value !== (numeric ? 'number' : kind))
  const attrs = {
    id,
    'aria-describedby': error ? id + '-error' : undefined,
    'aria-label': name,
    'aria-invalid': !!error,
    'aria-required': !!required,
  }
  const rules = fieldRules(s)
  const text =
    value instanceof Literal
      ? value.text
      : typeof value === 'string' || typeof value === 'number'
        ? String(value)
        : ''
  return (
    <div className="min-w-0 space-y-1 border-l-2 border-line pl-3 text-sm [overflow-wrap:anywhere]">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{name}</span>
        <span className="text-xs text-ink-muted">
          {String(s.type ?? kind)} · {required ? 'Required' : 'Optional'}
        </span>
        {value !== undefined && (
          <button
            type="button"
            className="ml-auto text-xs text-accent-700"
            aria-label={'Reset ' + name}
            onClick={() => change(undefined)}
          >
            Reset
          </button>
        )}
      </div>
      {typeof s.description === 'string' && (
        <p className="text-xs text-ink-muted">{s.description}</p>
      )}
      {rules && <p className="text-xs text-ink-muted">{rules}</p>}
      {kind === 'json' || mismatched ? (
        <>
          <p className="text-xs">Use JSON for this value to preserve its structure.</p>
          <textarea
            {...attrs}
            rows={3}
            className={input + ' font-mono'}
            value={value instanceof Literal ? value.text : (JSON.stringify(value, null, 2) ?? '')}
            onChange={(e) => change(new Literal(e.target.value))}
          />
          <details>
            <summary>Expected schema</summary>
            <pre className="overflow-auto">{JSON.stringify(s, null, 2)}</pre>
          </details>
        </>
      ) : value === null ? (
        <code>null</code>
      ) : values ? (
        <Select
          {...attrs}
          value={value === undefined ? '' : String(values.indexOf(value))}
          onChange={(e) =>
            change(e.target.value === '' ? undefined : values[Number(e.target.value)])
          }
        >
          <option value="">{required ? 'Choose…' : 'Not sent'}</option>
          {values.map((x, i) => (
            <option key={i} value={i}>
              {kind === 'boolean'
                ? x
                  ? 'Yes'
                  : 'No'
                : typeof x === 'string' && x !== '' && values.every((v) => typeof v === 'string')
                  ? x
                  : JSON.stringify(x)}
            </option>
          ))}
        </Select>
      ) : kind === 'object' ? (
        value === undefined ? (
          <button type="button" className={btn} onClick={() => change({})}>
            Add {name}
          </button>
        ) : (
          <Fields {...props} />
        )
      ) : kind === 'array' ? (
        value === undefined ? (
          <button type="button" className={btn} onClick={() => change([])}>
            Add {name}
          </button>
        ) : (
          Array.isArray(value) && (
            <>
              {value.map((item, i) => (
                <div className="surface-inset space-y-1 p-2" key={i}>
                  <Argument
                    required
                    schema={s.items}
                    value={item}
                    path={[...path, String(i)]}
                    errors={errors}
                    change={(next) => change(value.map((x, j) => (i === j ? next : x)))}
                  />
                  <button
                    type="button"
                    className="text-xs text-red-700"
                    onClick={() => change(value.filter((_, j) => i !== j))}
                  >
                    Remove item {i + 1}
                  </button>
                </div>
              ))}
              <button
                type="button"
                className={btn}
                disabled={value.length >= Number(s.maxItems)}
                onClick={() =>
                  change([
                    ...value,
                    argumentKind(schemaObject(s.items), path.length + 1) === 'object'
                      ? {}
                      : undefined,
                  ])
                }
              >
                Add item
              </button>
            </>
          )
        )
      ) : kind === 'null' ? (
        <button type="button" className={btn} onClick={() => change(null)}>
          Send null
        </button>
      ) : numeric ? (
        <input
          className={input}
          {...attrs}
          inputMode="decimal"
          value={text}
          onChange={(e) => change(e.target.value ? new Literal(e.target.value, true) : undefined)}
        />
      ) : (
        <>
          <textarea
            rows={text.includes('\n') ? 4 : 1}
            placeholder={props.pathParameter ? 'Enter ' + name : undefined}
            className={input}
            {...attrs}
            value={text}
            onChange={(e) => change(e.target.value)}
          />
          {value === undefined && !props.pathParameter && (
            <button type="button" className="text-xs text-accent-700" onClick={() => change('')}>
              Send empty string
            </button>
          )}
          {value === '' && <span className="text-xs">Sending empty string</span>}
        </>
      )}
      {nullable && value !== null && kind !== 'enum' && (
        <button type="button" className="text-xs text-accent-700" onClick={() => change(null)}>
          Send null
        </button>
      )}
      {error && (
        <p id={id + '-error'} className="text-xs text-red-700">
          {error}
        </p>
      )}
    </div>
  )
}
export default Fields
