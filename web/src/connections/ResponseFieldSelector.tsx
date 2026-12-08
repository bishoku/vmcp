import { diagnostic } from './response-projection'
import { SearchField } from '../SearchControls'
import { useState } from 'react'
import { btn, primary } from '../styles'
import { Checkbox } from '../SelectionControls'
import {
  matchesField,
  fieldInfo,
  fieldShape,
  declaredPaths,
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
  empty = false,
  onClear,
  example,
  onChange,
}: {
  empty?: boolean
  onClear?: () => void
  example?: string
  schema: unknown
  fields?: FieldPath[]
  onChange: (fields: FieldPath[]) => void
}) {
  const [query, setQuery] = useState('')
  const available = objectProperties(schema) ?? {}
  const filtering = empty || fields.length > 0
  const [selected, setSelected] = useState(false),
    [expand, setExpand] = useState({ open: false, version: 0 })
  const leaves = declaredPaths(schema)
  const info = fieldInfo(schema)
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
          onClick={() => {
            setSelected(false)
            onChange([])
          }}
        >
          Full response
        </button>
        <button
          type="button"
          className={filtering ? primary : btn}
          aria-pressed={filtering}
          disabled={!roots.length}
          aria-describedby={!roots.length ? 'field-selection-reason' : undefined}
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
        <p id="field-selection-reason" data-reason={info.code} className="text-xs text-ink-muted">
          Field selection unavailable. {info.reason} Review the JSON tab.
        </p>
      )}
      {(roots.length > 0 || filtering) && (
        <>
          <p className="text-xs text-ink-muted">
            Selecting a parent returns everything inside it, including undeclared fields. Array
            selections apply to every item. Keep 1–256 paths or choose Full response.
          </p>
          {filtering && (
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
          )}
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              className={btn}
              disabled={!roots.length || leaves.length > 256 || leaves.some((p) => p.length > 32)}
              onClick={() => onChange(leaves)}
            >
              Select declared leaves
            </button>
            {onClear && (
              <button
                type="button"
                className={btn}
                onClick={() => {
                  setSelected(false)
                  onClear()
                }}
              >
                Clear selection
              </button>
            )}
            <button
              type="button"
              className={btn}
              aria-pressed={selected}
              onClick={() => setSelected(!selected)}
            >
              Selected only
            </button>
            {[true, false].map((open) => (
              <button
                key={String(open)}
                type="button"
                className={btn}
                onClick={() => setExpand({ open, version: expand.version + 1 })}
              >
                {open ? 'Expand all' : 'Collapse all'}
              </button>
            ))}
          </div>
          <p className="text-xs">
            Declared leaves exclude future siblings. Branches without selectable children are
            returned whole.
          </p>
          {empty && (
            <p role="alert">Select at least one field or choose Full response before applying.</p>
          )}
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
            key={expand.version}
            expanded={expand.open}
            selected={selected}
            full={!filtering}
            fields={filtering ? fields : roots}
            onChange={onChange}
            query={query.trim().toLowerCase()}
          />
        </>
      )}
      {!empty && !error && projected !== undefined && (
        <details>
          <summary className="cursor-pointer text-sm">Preview returned JSON schema</summary>
          <pre className="mt-2 max-h-72 overflow-auto text-xs">
            {JSON.stringify(projected, null, 2)}
          </pre>
        </details>
      )}
      {example?.trim() && !empty && !error && (
        <details>
          <summary>Preview filtered example</summary>
          <pre className="overflow-auto">{previewExample(example, fields)}</pre>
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
  full,
  depth = 0,
  selected,
  expanded,
}: {
  schema: unknown
  value: unknown
  prefix: FieldPath
  fields: FieldPath[]
  onChange: (paths: FieldPath[]) => void
  query: string
  full: boolean
  depth?: number
  selected: boolean
  expanded: boolean
}) {
  const properties = objectProperties(value)
  if (!properties || depth > 32) return null
  const required = new Set(fieldInfo(value).required)
  const matches = Object.entries(properties).filter(
    ([name, child]) =>
      (!selected ||
        fields.some((p) => isPrefix(p, [...prefix, name]) || isPrefix([...prefix, name], p))) &&
      matchesField(child, displayPath(schema, [...prefix, name]), query),
  )
  if (!depth && !matches.length) return <p role="status">No matching response fields.</p>
  return (
    <div>
      {matches.map(([name, child]) => {
        const path = [...prefix, name],
          label = displayPath(schema, path)
        const checked = full || fields.some((p) => isPrefix(p, path))
        const partial = !checked && fields.some((p) => isPrefix(path, p))
        const next =
          full && fields.length > 257 ? fields : togglePath(schema, fields, path, !checked)
        const limit = next.length > 256 || next.some((p) => p.length > 32)
        const blocked = (checked && !next.length) || limit
        const children = objectProperties(child)
        const shape = fieldShape(child)
        const detail = fieldInfo(child)
        const opaque =
          detail.reason &&
          (shape.oneOf ||
            shape[diagnostic] ||
            shape.anyOf ||
            shape.type === 'object' ||
            shape.type === 'array')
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
                  description={`${label} · ${String(shape.type ?? 'schema') + (required.has(name) ? ' · required' : '') + (checked && children ? ' · entire branch' : '') + (opaque ? ' · whole only · ' + detail.reason : '')}${partial ? ' · partial selection' : ''}`}
                  onChange={(e) => onChange(togglePath(schema, fields, path, e.target.checked))}
                />
              </div>
              <button
                type="button"
                className={btn}
                aria-label={'Return only ' + label}
                disabled={
                  path.length > 32 ||
                  (!full && checked && fields.length === 1 && fields[0].length === path.length)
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
                full={full}
                fields={fields}
                onChange={onChange}
                query={query}
                selected={selected}
                expanded={expanded}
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
  const [open, setOpen] = useState(props.expanded)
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
        {containerType(fieldShape(props.value)) === 'array' ? ' · every array item' : ''}
      </summary>
      {(open || props.query) && <SelectionRows {...props} />}
    </details>
  )
}

function previewExample(raw: string, paths: FieldPath[]) {
  function filter(value: unknown, paths: FieldPath[], depth: number): unknown {
    if (depth > 64) throw Error()
    if (!paths.length || paths.some((p) => !p.length) || value === null) return value
    if (Array.isArray(value)) return value.map((v) => filter(v, paths, depth + 1))
    if (typeof value !== 'object') throw Error()
    return Object.fromEntries(
      Object.entries(value)
        .filter(([k]) => paths.some((p) => p[0] === k))
        .map(([k, v]) => [
          k,
          filter(
            v,
            paths.filter((p) => p[0] === k).map((p) => p.slice(1)),
            depth + 1,
          ),
        ]),
    )
  }
  try {
    return JSON.stringify(filter(JSON.parse(raw), paths, 0), null, 2)
  } catch {
    return 'Check the example JSON and selected paths.'
  }
}
