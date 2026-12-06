import { SearchField } from '../SearchControls'
import { useState } from 'react'
import { btn, primary } from '../styles'
import { Checkbox } from '../SelectionControls'
import {
  matchesField,
  containerType,
  displayPath,
  isPrefix,
  objectProperties,
  pathKey,
  projectionObject,
  responseProjection,
  schemaAtPath,
  togglePath,
  type FieldPath,
} from './response-projection'

export default function ResponseFieldSelector({
  schema,
  fields = [],
  onChange,
}: {
  schema: unknown
  fields?: FieldPath[]
  onChange: (fields: FieldPath[]) => void
}) {
  const [query, setQuery] = useState('')
  const available = objectProperties(schema) ?? {}
  const filtering = fields.length > 0
  const { error, schema: projected } = responseProjection(schema, [], fields)
  const roots = Object.keys(available).map((name) => [name])
  const missing = fields.filter((path) => schemaAtPath(schema, path) === undefined)
  return (
    <section
      aria-label="Fields returned to the agent"
      className="layout-stack border-t border-line pt-4"
    >
      <div>
        <h3 className="text-sm font-semibold">Fields returned to the agent</h3>
      </div>
      <div className="flex flex-wrap gap-2" role="group" aria-label="Response field mode">
        <button
          type="button"
          className={filtering ? btn : primary}
          aria-pressed={!filtering}
          onClick={() => onChange([])}
        >
          Full response
        </button>
        <button
          type="button"
          className={filtering ? primary : btn}
          aria-pressed={filtering}
          disabled={!roots.length}
          onClick={() => {
            if (!filtering) onChange(roots.length > 256 ? roots.slice(0, 1) : roots)
          }}
        >
          Selected fields only
        </button>
      </div>
      {roots.length > 256 && !filtering && (
        <p className="text-xs text-ink-muted">
          This schema has more than 256 root fields. Selected fields mode starts with the first
          field; add up to 256 paths.
        </p>
      )}
      {!filtering && (
        <p className="text-xs text-ink-muted">
          The full response is returned, including fields not declared in the schema.
        </p>
      )}
      {!roots.length && (
        <p className="text-xs text-ink-muted">
          Define an object response schema or an array with object items to select fields. Complex
          branches can be selected whole from a parent object.
        </p>
      )}
      {filtering && (
        <>
          <p className="text-xs text-ink-muted">
            Selecting a parent returns everything inside it, including undeclared fields. Array
            selections apply to every item. Keep 1–256 paths or choose Full response.
          </p>
          <details>
            <summary className="cursor-pointer text-sm">Selected paths ({fields.length})</summary>
            <ul className="max-h-44 overflow-auto text-xs">
              {fields.map((path) => (
                <li
                  key={pathKey(path)}
                  className="flex items-center justify-between gap-2 border-b border-line py-1"
                >
                  <code className="break-all">{displayPath(schema, path)}</code>
                  <button
                    type="button"
                    className={btn}
                    disabled={fields.length === 1}
                    aria-label={'Remove path ' + displayPath(schema, path)}
                    onClick={() => onChange(fields.filter((item) => item !== path))}
                  >
                    Remove
                  </button>
                </li>
              ))}
            </ul>
          </details>
          <SearchField
            label="Find response fields"
            value={query}
            placeholder="Find a field by name or nested path"
            onChange={setQuery}
          />
          {missing.map((path) => (
            <div key={pathKey(path)} className="surface-inset p-3 text-xs">
              <p>Missing from schema: {displayPath(schema, path)}</p>
              <button
                className={btn}
                disabled={fields.length === 1}
                onClick={() => onChange(fields.filter((p) => pathKey(p) !== pathKey(path)))}
              >
                Remove missing selection {displayPath(schema, path)}
              </button>
            </div>
          ))}
          <SelectionRows
            schema={schema}
            value={schema}
            prefix={[]}
            fields={fields}
            onChange={onChange}
            query={query.trim().toLowerCase()}
          />
        </>
      )}
      {!error && projected !== undefined && (
        <details>
          <summary className="cursor-pointer text-sm">Preview returned JSON schema</summary>
          <pre className="mt-2 max-h-72 overflow-auto text-xs">
            {JSON.stringify(projected, null, 2)}
          </pre>
        </details>
      )}
      {error && (
        <p role="alert" className="text-xs text-red-700">
          {error}
        </p>
      )}
    </section>
  )
}
function SelectionRows({
  schema,
  value,
  prefix,
  fields,
  onChange,
  query,
  depth = 0,
}: {
  schema: unknown
  value: unknown
  prefix: FieldPath
  fields: FieldPath[]
  onChange: (paths: FieldPath[]) => void
  query: string
  depth?: number
}) {
  const properties = objectProperties(value)
  if (!properties || depth > 32) return null
  const matches = Object.entries(properties).filter(([name, child]) =>
    matchesField(child, displayPath(schema, [...prefix, name]), query),
  )
  if (!depth && !matches.length) return <p role="status">No matching response fields.</p>
  return (
    <div>
      {matches.map(([name, child]) => {
        const path = [...prefix, name],
          label = displayPath(schema, path)
        const checked = fields.some((p) => isPrefix(p, path))
        const partial = !checked && fields.some((p) => isPrefix(path, p))
        const next = togglePath(schema, fields, path, !checked)
        const limit = next.length > 256 || next.some((p) => p.length > 32)
        const blocked = (checked && !next.length) || limit
        const children = objectProperties(child)
        return (
          <div key={name} className="border-t border-line py-2 space-y-2 min-w-0">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="min-w-0 flex-1 basis-44 [overflow-wrap:anywhere]">
                <Checkbox
                  variant="row"
                  label={name}
                  aria-label={`Return field ${label}`}
                  checked={checked}
                  indeterminate={partial}
                  disabled={blocked}
                  description={`${label} · ${containerType(child) || 'schema'}${partial ? ' · partial selection' : ''}`}
                  onChange={(e) => onChange(togglePath(schema, fields, path, e.target.checked))}
                />
              </div>
              <button
                type="button"
                className={btn}
                aria-label={'Return only ' + label}
                disabled={
                  path.length > 32 ||
                  (checked && fields.length === 1 && fields[0].length === path.length)
                }
                onClick={() => onChange([path])}
              >
                Only this field
              </button>
            </div>
            {limit && (
              <p className="text-xs text-ink-muted">
                This change exceeds the limit of 256 paths or 32 property levels. Select a whole
                branch or reduce other selections first.
              </p>
            )}
            {typeof projectionObject(child).description === 'string' && (
              <p className="text-xs text-ink-muted">
                {String(projectionObject(child).description)}
              </p>
            )}
            {children && Object.keys(children).length > 0 && (
              <SelectionBranch
                schema={schema}
                value={child}
                prefix={path}
                fields={fields}
                onChange={onChange}
                query={query}
                depth={depth + 1}
              />
            )}
          </div>
        )
      })}
    </div>
  )
}
function SelectionBranch(props: Parameters<typeof SelectionRows>[0]) {
  const [open, setOpen] = useState(false)
  return (
    <details
      open={!!props.query || open}
      onToggle={(e) => {
        if (!props.query) setOpen(e.currentTarget.open)
      }}
      className={
        (props.depth ?? 0) < 5 ? 'min-w-0 border-l border-line pl-3 break-all' : 'min-w-0 break-all'
      }
    >
      <summary className="cursor-pointer py-1 text-xs font-medium">
        Choose fields inside {displayPath(props.schema, props.prefix)}
        {containerType(props.value) === 'array' ? ' · every array item' : ''}
      </summary>
      {(open || props.query) && <SelectionRows {...props} />}
    </details>
  )
}
