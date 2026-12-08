import Select from '../Select'
import { api } from '../api'
import { SearchField } from '../SearchControls'
import { useState } from 'react'
import { btn, primary } from '../styles'
import { Checkbox } from '../SelectionControls'
import {
  diagnostic,
  scalarLabel,
  variantDetails,
  variantExample,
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
          {fields.length && /"(oneOf|anyOf)":/.test(JSON.stringify(schema) ?? '') ? (
            <VariantPreview
              key={JSON.stringify([schema, example, fields])}
              schema={schema}
              example={example}
              fields={fields}
            />
          ) : (
            <pre className="overflow-auto">{previewExample(example, fields)}</pre>
          )}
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
  const [variant, setVariant] = useState('all')
  const variants = variantDetails(value)
  const properties = objectProperties(value)
  if (!properties || depth > 32) return null
  const whole = full || fields.some((p) => isPrefix(p, prefix))
  const selectedNames = new Set(
    fields.filter((p) => isPrefix(prefix, p)).map((p) => p[prefix.length]),
  )
  const uncovered = whole
    ? []
    : (variants?.labels.filter(
        (_, i) => ![...selectedNames].some((name) => variants.owners.get(name)?.includes(i)),
      ) ?? [])
  const required = new Set(fieldInfo(value).required)
  const matches = Object.entries(properties).filter(
    ([name, child]) =>
      (!variants || variant === 'all' || variants.owners.get(name)?.includes(Number(variant))) &&
      (!selected ||
        fields.some((p) => isPrefix(p, [...prefix, name]) || isPrefix([...prefix, name], p))) &&
      matchesField(child, displayPath(schema, [...prefix, name]), query),
  )
  if (!variants && !depth && !matches.length)
    return <p role="status">No matching response fields.</p>
  return (
    <div>
      {variants && (
        <div className="surface-inset p-3 space-y-2 text-xs">
          <strong>{variants.kind} · Shared selection</strong>
          <p>
            Filtering this list keeps all selections. In selected mode, each path applies wherever
            its matching variant declares it. Selecting a whole branch includes undeclared children.
          </p>
          {uncovered.length > 0 && (
            <p role="status" className="break-words font-medium">
              No selected fields in {uncovered.join(', ')}. Matching objects will be empty.
            </p>
          )}
          {variants.kind === 'anyOf' && (
            <p>
              If several variants match, the first in schema order determines the returned fields.
            </p>
          )}
          {variants.tag && (
            <p>
              Discriminator · {variants.tag}. Matching uses schema validation.{' '}
              {!whole &&
                !selectedNames.has(variants.tag) &&
                'This field is excluded. Select it if the agent needs to distinguish variants.'}
            </p>
          )}
          <Select
            aria-label={'Show variants for ' + (displayPath(schema, prefix) || 'response')}
            value={variant}
            onChange={(e) => setVariant(e.target.value)}
          >
            <option value="all">All variants</option>
            {variants.labels.map((label, i) => (
              <option key={i} value={String(i)}>
                {i + 1}. {label}
              </option>
            ))}
          </Select>
        </div>
      )}
      {!matches.length && <p role="status">No matching response fields.</p>}
      {matches.map(([name, child]) => {
        const owners = variants?.owners.get(name)
        const membership =
          variants && owners
            ? owners.length === variants.labels.length
              ? 'All variants'
              : owners.map((i) => variants.labels[i]).join(', ')
            : ''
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
        const scalar = scalarLabel(child)
        const detail = fieldInfo(child)
        const opaque =
          !scalar &&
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
                  description={`${label}${membership ? ' · ' + membership : ''} · ${(scalar || String(shape.type ?? 'schema')) + (required.has(name) ? ' · required' : '') + (checked && children ? ' · entire branch' : '') + (opaque ? ' · whole only · ' + detail.reason : '')}${partial ? ' · partial selection' : ''}`}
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

function VariantPreview({
  schema,
  example,
  fields,
}: {
  schema: unknown
  example: string
  fields: FieldPath[]
}) {
  const [result, setResult] = useState(''),
    [busy, setBusy] = useState(false)
  async function preview() {
    setBusy(true)
    setResult('')
    try {
      const value = await variantExample(
        schema,
        JSON.parse(example),
        fields,
        async (schema, sample) => {
          const { issues } = await api.validateRESTSchemas([{ schema, sample }])
          if (issues.length !== 1) throw Error('Incomplete validation response.')
          return !issues[0].length
        },
      )
      setResult(JSON.stringify(value, null, 2))
    } catch (e) {
      setResult(e instanceof Error ? e.message : 'Unable to check example.')
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="space-y-2">
      <p>
        Send the example to the control plane to match variants. This does not call the upstream.
      </p>
      <button type="button" className={btn} disabled={busy} onClick={() => void preview()}>
        {busy ? 'Checking…' : 'Check and preview variants'}
      </button>
      <pre role="status" className="overflow-auto">
        {result}
      </pre>
    </div>
  )
}
