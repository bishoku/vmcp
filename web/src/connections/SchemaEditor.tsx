import Select from '../Select'
import { Checkbox } from '../SelectionControls'
import { SearchField } from '../SearchControls'
import {
  matchesField,
  displayPath,
  containerType,
  objectProperties,
  effectivePaths,
  type FieldPath,
} from './response-projection'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { btn, input, primary } from '../styles'
import { Modal, ErrorBox } from '../ui'
import { useUnsaved } from '../interaction'
import { useConfirm, discardConfirmation } from '../confirmation'
import { inferSchema, mergeExample, objectSchema, type Schema } from './schema-editor'
import { checkSchema, schemaBytes, schemaLimitError } from './schema-validation'
import ResponseFieldSelector from './ResponseFieldSelector'
import { responseSelectionError } from './rest-tool-preview'

type View = 'example' | 'fields' | 'json' | 'output'
const fieldTypes = ['string', 'integer', 'number', 'boolean', 'object', 'array', 'null']
function describe(value: unknown) {
  const schema = objectSchema(value)
  const type = containerType(value)
  const label =
    type === 'array'
      ? 'array of ' + (containerType(schema.items) || 'unspecified items')
      : type === 'object'
        ? 'object · ' + Object.keys(objectSchema(schema.properties)).length + ' fields'
        : type ||
          (!Object.keys(schema).length && typeof value !== 'boolean'
            ? 'Choose type'
            : 'Custom schema')
  return label + (Array.isArray(schema.type) && schema.type.includes('null') ? ' · nullable' : '')
}
function SchemaBranch({
  value,
  required,
  depth,
  name,
  query,
  expanded,
  children,
}: {
  value: unknown
  required: boolean
  depth: number
  name: string
  query: string
  expanded: boolean
  children: ReactNode
}) {
  const [open, setOpen] = useState(expanded)
  return (
    <details
      open={!!query || open}
      onToggle={(e) => {
        if (!query) setOpen(e.currentTarget.open)
      }}
      className={
        depth < 4 ? 'border-l border-line pl-2 sm:pl-3 min-w-0' : 'border-t border-line min-w-0'
      }
    >
      <summary className="cursor-pointer break-all py-3 text-sm">
        <strong>{name}</strong>{' '}
        <span className="ml-2 text-xs text-ink-muted">
          {describe(value)} · {required ? 'Required' : 'Optional'}
        </span>
        {typeof objectSchema(value).description === 'string' && (
          <span className="mt-1 block truncate text-xs text-ink-muted">
            {String(objectSchema(value).description)}
          </span>
        )}
      </summary>
      {(open || query) && <div className="layout-stack pb-3">{children}</div>}
    </details>
  )
}
function Node({
  value,
  onChange,
  path,
  depth = 0,
  query = '',
  expanded = false,
}: {
  value: unknown
  onChange: (s: Schema) => void
  path: string
  depth?: number
  query?: string
  expanded?: boolean
}) {
  const [added, setAdded] = useState<string | null>(null)
  const s = objectSchema(value)
  const types = Array.isArray(s.type) ? (s.type as string[]) : []
  const nullable = types.includes('null') && types.length === 2
  const type = nullable ? types.find((t) => t !== 'null') : s.type
  const complex =
    typeof value === 'boolean' ||
    (Array.isArray(s.type) && !nullable) ||
    [
      '$ref',
      'allOf',
      'anyOf',
      'oneOf',
      'not',
      'if',
      'prefixItems',
      'dependencies',
      'dependentSchemas',
      'patternProperties',
    ].some((k) => k in s) ||
    Array.isArray(s.items)
  const constrained = Object.keys(s).some(
    (k) => !['type', 'description', 'properties', 'required', 'items'].includes(k),
  )
  const properties = objectSchema(s.properties)
  const matches = Object.entries(properties).filter(([name, child]) =>
    matchesField(child, path + '.' + name, query),
  )
  const required = Array.isArray(s.required) ? (s.required as string[]) : []
  if (complex || depth > 20)
    return (
      <p className="text-xs text-ink-muted">
        Complex schema preserved. Use the advanced JSON editor to change this section.{' '}
        {Array.isArray(s.allOf) &&
          s.allOf.map((part, i) => (
            <span className="block break-all" key={i}>
              allOf[{i}] ·{' '}
              {Object.keys(
                objectProperties(part) ?? objectSchema(objectSchema(part).properties),
              ).join(', ') || 'See JSON constraints'}
            </span>
          ))}
      </p>
    )
  return (
    <div className="layout-stack min-w-0">
      <div className="grid gap-2 sm:grid-cols-2">
        <label className="text-xs">
          Type
          <Select
            aria-label={`${path} type`}
            className={input}
            value={String(type ?? '')}
            disabled={constrained || !!Object.keys(properties).length || s.items !== undefined}
            onChange={(e) =>
              onChange({
                ...s,
                type:
                  nullable && e.target.value !== 'null' ? [e.target.value, 'null'] : e.target.value,
              })
            }
          >
            <option value="" disabled>
              Choose type
            </option>
            {fieldTypes.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </Select>
        </label>
        <label className="text-xs">
          Description
          <input
            aria-label={`${path} description`}
            className={input}
            value={String(s.description ?? '')}
            onChange={(e) => onChange({ ...s, description: e.target.value })}
          />
        </label>
      </div>
      {!type && (
        <p className="text-xs text-ink-muted">
          Choose object to add named fields or array to define a list. For null or mixed examples,
          choose the expected type.
        </p>
      )}
      {!!type && type !== 'null' && (
        <Checkbox
          variant="plain"
          label="Allow null"
          aria-label={path + ' nullable'}
          disabled={constrained}
          checked={nullable}
          onChange={(e) => onChange({ ...s, type: e.target.checked ? [type, 'null'] : type })}
        />
      )}
      {constrained && (
        <p className="text-xs text-ink-muted">
          Imported rules preserved. Change constrained types in advanced JSON.
        </p>
      )}
      {type === 'object' && (
        <>
          {!matches.length && query && (
            <p role="status" className="text-sm">
              No matching fields in {path}.
            </p>
          )}
          {matches.map(([name, child]) => (
            <SchemaBranch
              key={`${name}:${expanded}`}
              name={name}
              value={child}
              required={required.includes(name)}
              depth={depth}
              query={query}
              expanded={expanded || added === name}
            >
              <div className="flex flex-wrap items-center gap-3">
                <Checkbox
                  variant="plain"
                  label="Required"
                  aria-label={path + '.' + name + ' required'}
                  checked={required.includes(name)}
                  onChange={(e) =>
                    onChange({
                      ...s,
                      required: e.target.checked
                        ? [...required, name]
                        : required.filter((k) => k !== name),
                    })
                  }
                />
                <button
                  type="button"
                  className={btn + ' action-danger-outline'}
                  onClick={() =>
                    onChange({
                      ...s,
                      properties: Object.fromEntries(
                        Object.entries(properties).filter(([k]) => k !== name),
                      ),
                      ...(s.required !== undefined
                        ? { required: required.filter((k) => k !== name) }
                        : {}),
                    })
                  }
                >
                  Remove {name}
                </button>
              </div>
              <Node
                value={child}
                path={`${path}.${name}`}
                depth={depth + 1}
                query={query}
                expanded={expanded}
                onChange={(v) => onChange({ ...s, properties: { ...properties, [name]: v } })}
              />
            </SchemaBranch>
          ))}
          {query && depth === 0 && (
            <p className="text-xs text-ink-muted">Clear the field search to add new fields.</p>
          )}
          {!query && (
            <AddField
              path={path}
              names={Object.keys(properties)}
              onAdd={(name, type, isRequired) => {
                setAdded(name)
                onChange({
                  ...s,
                  properties: { ...properties, [name]: { type } },
                  ...(isRequired && !required.includes(name)
                    ? { required: [...required, name] }
                    : {}),
                })
              }}
            />
          )}
        </>
      )}
      {type === 'array' && (
        <div className="layout-stack min-w-0">
          <h4 className="text-xs font-semibold">
            List item · <code className="break-all">{path}[]</code>
          </h4>
          <Node
            value={s.items}
            path={`${path}[]`}
            depth={depth + 1}
            query={query}
            expanded={expanded}
            onChange={(items) => onChange({ ...s, items })}
          />
        </div>
      )}
    </div>
  )
}
function AddField({
  path,
  names,
  onAdd,
}: {
  path: string
  names: string[]
  onAdd: (name: string, type: string, required: boolean) => void
}) {
  const [name, setName] = useState(''),
    [type, setType] = useState('string'),
    [required, setRequired] = useState(false)
  const duplicate = names.includes(name.trim())
  const add = () => {
    if (!name.trim() || duplicate) return
    onAdd(name.trim(), type, required)
    setName('')
    setRequired(false)
  }
  return (
    <div className="surface-inset min-w-0 p-3 space-y-2">
      <p className="break-all text-xs text-ink-muted">
        Add to <code>{path}</code>
      </p>
      <div className="flex flex-wrap items-end gap-3">
        <label className="min-w-0 flex-[2_1_10rem] text-xs">
          Field name
          <input
            className={input + ' mt-1'}
            data-pending-field={name.trim() ? true : undefined}
            aria-label="New field name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault()
                add()
              }
            }}
          />
        </label>
        <label className="min-w-0 flex-[1_1_8rem] text-xs">
          Type
          <Select
            className={input + ' mt-1'}
            aria-label="New field type"
            value={type}
            onChange={(e) => setType(e.target.value)}
          >
            {fieldTypes.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </Select>
        </label>
        <Checkbox
          variant="plain"
          label="Required"
          aria-label="New field required"
          checked={required}
          onChange={(e) => setRequired(e.target.checked)}
        />
        <button type="button" className={btn} disabled={!name.trim() || duplicate} onClick={add}>
          Add field
        </button>
      </div>
      {duplicate && (
        <p role="alert" className="text-xs text-red-700">
          This object already has a field with that name.
        </p>
      )}
    </div>
  )
}
export default function SchemaEditor({
  label,
  value,
  onChange,
  disabled,
  responseFields,
  responseFieldPaths,
  onFieldsChange,
}: {
  label: string
  value: unknown
  onChange: (s: Schema | undefined) => void
  disabled?: boolean
  responseFields?: string[]
  responseFieldPaths?: FieldPath[]
  onFieldsChange?: (fields: string[], schema: Schema | undefined, paths: FieldPath[]) => void
}) {
  const [open, setOpen] = useState<View | null>(null)
  const paths = effectivePaths(responseFields, responseFieldPaths)
  const response = responseFields !== undefined
  const names = Object.keys(objectProperties(value) ?? {})
  return (
    <section aria-label={label + ' visual editor'} className="surface-inset p-4 space-y-3 min-w-0">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <h3 className="text-sm font-semibold">{label}</h3>
          <p className="mt-1 text-xs text-ink-muted">
            {value === undefined
              ? 'No schema configured'
              : describe(value) + ' · ' + (schemaBytes(value) / 1024).toFixed(1) + ' / 64 KiB'}
          </p>
        </div>
        <button
          type="button"
          className={btn}
          disabled={disabled}
          onClick={() => setOpen(value === undefined ? 'example' : 'fields')}
        >
          Edit {label.toLowerCase()} schema
        </button>
      </div>
      <p className="text-sm text-ink-muted">
        {response
          ? 'Describe the JSON returned by the REST service. Choose which fields the agent receives separately.'
          : 'Define the JSON sent to the REST service. Object properties become tool arguments. An array uses one argument.'}
      </p>
      {names.length > 0 && (
        <p className="break-all text-xs">
          Fields · {names.slice(0, 6).join(', ')}
          {names.length > 6 ? ' + ' + (names.length - 6) + ' more' : ''}
        </p>
      )}
      {response && (
        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-line pt-3">
          <div className="min-w-0 flex-1 basis-52">
            <h4 className="text-sm font-semibold">Agent output</h4>
            <p className="mt-1 break-all text-xs text-ink-muted">
              {paths.length
                ? paths.length +
                  ' selected paths · ' +
                  paths
                    .slice(0, 4)
                    .map((path) => displayPath(value, path))
                    .join(', ') +
                  (paths.length > 4 ? ' …' : '')
                : 'Full response, including undeclared fields'}
            </p>
          </div>
          <button
            type="button"
            className={btn}
            disabled={disabled}
            onClick={() => setOpen('output')}
          >
            Choose returned fields
          </button>
        </div>
      )}
      {schemaLimitError(value) && (
        <p role="alert" className="text-xs text-red-700">
          {schemaLimitError(value)}
        </p>
      )}
      {open && (
        <SchemaWorkspace
          initialView={open}
          label={label}
          initial={value}
          initialFields={responseFields}
          initialPaths={responseFieldPaths}
          onClose={() => setOpen(null)}
          onApply={(schema, fields) => {
            if (fields && onFieldsChange) {
              const legacy =
                !objectSchema(schema).allOf &&
                !objectSchema(schema).anyOf &&
                !objectSchema(schema).oneOf &&
                objectSchema(schema).type === 'object' &&
                fields.every((path) => path.length === 1)
              onFieldsChange(
                legacy ? fields.map((path) => path[0]) : [],
                schema,
                legacy ? [] : fields,
              )
            } else onChange(schema)
            setOpen(null)
          }}
        />
      )}
    </section>
  )
}

function SchemaWorkspace({
  initialView,
  label,
  initial,
  initialFields,
  initialPaths,
  onClose,
  onApply,
}: {
  label: string
  initialView: View
  initial: unknown
  initialFields?: string[]
  initialPaths?: FieldPath[]
  onClose: () => void
  onApply: (schema: Schema | undefined, fields?: FieldPath[]) => void
}) {
  const [draft, setDraft] = useState(initial as Schema | undefined),
    [fields, setFields] = useState(effectivePaths(initialFields, initialPaths))
  const [raw, setRaw] = useState(initial === undefined ? '' : JSON.stringify(initial, null, 2)),
    [rawError, setRawError] = useState('')
  const [example, setExample] = useState(''),
    [mode, setMode] = useState<'merge' | 'replace'>('merge'),
    [tab, setTab] = useState<View>(initialView)
  const [query, setQuery] = useState(''),
    [expanded, setExpanded] = useState(false),
    [errors, setErrors] = useState<string[]>([]),
    [status, setStatus] = useState(''),
    [busy, setBusy] = useState(false)
  const [empty, setEmpty] = useState(false)
  useUnsaved({ draft, fields, raw, example, empty })
  const tree = useRef<HTMLFieldSetElement>(null)
  const pending = () => tree.current?.querySelector<HTMLInputElement>('[data-pending-field]')
  const finishField = () => {
    const input = pending()
    if (!input) return true
    input.focus()
    input.setCustomValidity('Add this field or clear its name before continuing.')
    input.reportValidity()
    input.setCustomValidity('')
    return false
  }
  const resultRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (errors.length) resultRef.current?.scrollIntoView?.({ block: 'nearest' })
  }, [errors])
  const confirm = useConfirm()
  const update = (schema: Schema | undefined) => {
    setDraft(schema)
    setRaw(schema === undefined ? '' : JSON.stringify(schema, null, 2))
    setRawError('')
    setErrors([])
    setStatus('')
  }
  const isDirty = () =>
    empty ||
    !!pending() ||
    !!example ||
    !!rawError ||
    JSON.stringify(draft) !== JSON.stringify(initial) ||
    JSON.stringify(fields) !== JSON.stringify(effectivePaths(initialFields, initialPaths))
  const close = async () => {
    if (busy) return
    if (!isDirty() || (await confirm(discardConfirmation))) onClose()
  }
  const generate = async () => {
    setErrors([])
    setStatus('')
    try {
      if (new TextEncoder().encode(example).length > 200000)
        throw Error('Use an example smaller than 200 KB.')
      const sample = JSON.parse(example)
      const inferred = inferSchema(sample)
      const schema = mode === 'replace' ? inferred : mergeExample(draft, inferred)
      const limit = schemaLimitError(schema)
      if (limit) throw Error(limit)
      if (
        mode === 'replace' &&
        draft !== undefined &&
        !(await confirm({
          title: 'Replace existing schema?',
          description:
            'This replaces existing types, required fields and imported constraints in this schema draft. Review response field selections afterward.',
          confirmLabel: 'Replace schema',
          tone: 'warning',
        }))
      )
        return
      update(schema)
      setBusy(true)
      const issues = await checkSchema(schema, { value: sample })
      setErrors(issues)
      setStatus(
        issues.length
          ? 'Example conflicts with preserved rules. Review the reported fields or replace the schema.'
          : 'Schema generated. Review field types, required fields and null values.',
      )
      setQuery('')
      setTab('fields')
    } catch (error) {
      setErrors([error instanceof SyntaxError ? 'Enter valid JSON.' : (error as Error).message])
    } finally {
      setBusy(false)
    }
  }
  const ready = () => {
    if (rawError || !finishField()) return false
    if (draft === undefined && example.trim()) {
      setTab('example')
      setErrors([
        'Generate a schema from the example, define fields manually, or clear the example to leave the schema empty.',
      ])
      return false
    }
    return true
  }
  const validate = async () => {
    if (!ready()) return
    setBusy(true)
    setErrors([])
    setStatus('')
    try {
      const sample = example.trim() ? { value: JSON.parse(example) } : undefined
      const issues = await checkSchema(draft, sample)
      setErrors(issues)
      setStatus(
        issues.length
          ? 'Review the schema and example mismatch.'
          : 'Schema checks passed' + (sample ? ' and the example matches.' : '.'),
      )
    } catch {
      setErrors(['Enter valid JSON in the example before checking it.'])
    } finally {
      setBusy(false)
    }
  }
  const apply = async () => {
    if (empty || !ready()) return
    setBusy(true)
    setErrors([])
    try {
      const sample = example.trim() ? { value: JSON.parse(example) } : undefined
      const issues = await checkSchema(draft, sample)
      const selection = initialFields !== undefined ? responseSelectionError(draft, [], fields) : ''
      if (selection) {
        if (!issues.length) setTab('output')
        issues.push(selection)
      }
      if (issues.length) {
        setErrors(issues)
        return
      }
      onApply(draft, initialFields === undefined ? undefined : fields)
    } catch (error) {
      setErrors([
        error instanceof SyntaxError
          ? 'Enter valid JSON in the example or clear it before applying.'
          : (error as Error).message,
      ])
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      hasUnsavedChanges={isDirty}
      title={`${label} schema`}
      size="audit"
      busy={busy}
      onClose={() => void close()}
      description="Apply the schema to the operation draft, then apply the operation and save the upstream."
      footer={
        <div className="flex flex-wrap justify-between gap-3">
          <div className="min-w-0 space-y-2">
            <button className={btn} disabled={busy || !!rawError} onClick={() => void validate()}>
              Check schema & example
            </button>
            {status && (
              <p role="status" className="max-w-xl text-xs text-ink-muted">
                {status}
              </p>
            )}
          </div>
          <div className="flex flex-wrap gap-3">
            <button className={btn} onClick={() => void close()}>
              Cancel schema changes
            </button>
            <button
              className={primary}
              disabled={empty || busy || !!rawError || !!schemaLimitError(draft)}
              onClick={() => void apply()}
            >
              {busy ? 'Checking…' : 'Apply schema'}
            </button>
          </div>
        </div>
      }
    >
      <div className="layout-stack">
        <div className="sm:sticky top-0 z-10 space-y-3 border-b border-line bg-surface py-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <nav aria-label={`${label} schema views`} className="flex flex-wrap gap-2">
              {(
                [
                  'example',
                  'fields',
                  ...(initialFields !== undefined ? ['output' as const] : []),
                  'json',
                ] as const
              ).map((view) => (
                <button
                  key={view}
                  className={tab === view ? primary : btn}
                  aria-pressed={tab === view}
                  onClick={() => {
                    if (finishField()) setTab(view)
                  }}
                >
                  {view === 'example'
                    ? 'Example JSON'
                    : view === 'fields'
                      ? 'Fields'
                      : view === 'output'
                        ? 'Returned fields'
                        : 'Schema JSON'}
                </button>
              ))}
            </nav>
            <p className="text-xs text-ink-muted">
              {(schemaBytes(draft) / 1024).toFixed(1)} / 64 KiB
            </p>
          </div>
          {tab === 'fields' && (
            <div className="flex flex-wrap gap-3">
              <SearchField
                label="Find schema fields"
                placeholder="Find a field by name, path or description"
                className="min-w-0 flex-1 basis-48"
                value={query}
                onChange={(v) => {
                  if (finishField()) setQuery(v)
                }}
              />
              <button
                className={btn}
                onClick={() => {
                  if (finishField()) setExpanded(!expanded)
                }}
              >
                {expanded ? 'Collapse all fields' : 'Expand all fields'}
              </button>
            </div>
          )}
        </div>
        {rawError && tab !== 'json' && (
          <ErrorBox>
            Correct the invalid Schema JSON before editing fields or applying changes.{' '}
            <button className={btn} onClick={() => setTab('json')}>
              Review JSON
            </button>
          </ErrorBox>
        )}
        <div ref={resultRef} className="sm:scroll-mt-40">
          {!!errors.length && (
            <ErrorBox title="Schema needs attention">
              <ul className="space-y-1">
                {errors.map((error, i) => (
                  <li key={i} className="break-words">
                    {error}
                  </li>
                ))}
              </ul>
              {example.trim() && tab !== 'example' && (
                <button
                  className={btn}
                  onClick={() => {
                    if (finishField()) setTab('example')
                  }}
                >
                  Review example JSON
                </button>
              )}
            </ErrorBox>
          )}
        </div>
        {tab === 'example' && (
          <div className="layout-stack">
            <p className="text-sm text-ink-muted">
              Paste a synthetic{' '}
              {initialFields !== undefined
                ? 'REST response without the MCP result wrapper'
                : 'JSON request body'}
              . Choose Generate to infer fields, or open Fields to build the schema manually. The
              control plane checks the example against the schema when you apply. Clear the example
              to skip that check.
            </p>
            <label className="text-xs">
              Example JSON
              <textarea
                aria-label={`${label} example JSON`}
                className={`${input} mt-2 font-mono text-xs`}
                disabled={busy}
                placeholder={
                  initialFields !== undefined
                    ? '{"items": [{"id": 1, "name": "Example"}]}'
                    : '{"name": "Example", "quantity": 2}'
                }
                rows={8}
                value={example}
                onChange={(e) => {
                  setExample(e.target.value)
                  setErrors([])
                  setStatus('')
                }}
              />
            </label>
            <div className="flex flex-wrap items-end gap-3">
              <label className="min-w-0 flex-1 basis-60 text-xs">
                Generation mode
                <Select
                  aria-label="Schema generation mode"
                  className={`${input} mt-2`}
                  value={mode}
                  onChange={(e) => setMode(e.target.value as 'merge' | 'replace')}
                >
                  <option value="merge">Merge · preserve existing rules</option>
                  <option value="replace">Replace · build a fresh schema</option>
                </Select>
              </label>
              <button
                className={primary}
                disabled={!example.trim() || busy || !!rawError}
                onClick={() => void generate()}
              >
                Generate {label.toLowerCase()} schema
              </button>
            </div>
          </div>
        )}
        {tab === 'fields' && (
          <div className="layout-stack">
            <p className="text-xs text-ink-muted">
              Required means the field must be present. Allow null controls whether its value can be
              null. Choose number for decimal values.
            </p>
            <fieldset ref={tree} disabled={!!rawError || busy} className="min-w-0">
              <Node
                value={draft}
                path={label}
                query={query.trim().toLowerCase()}
                expanded={expanded}
                onChange={update}
              />
            </fieldset>
          </div>
        )}
        {tab === 'output' && initialFields !== undefined && (
          <fieldset disabled={!!rawError || busy} className="min-w-0">
            <ResponseFieldSelector
              schema={draft}
              empty={empty}
              example={example}
              onClear={() => {
                setFields([])
                setEmpty(true)
              }}
              fields={fields}
              onChange={(next) => {
                setEmpty(false)
                setFields(next)
                setErrors([])
                setStatus('')
              }}
            />
          </fieldset>
        )}
        {tab === 'json' && (
          <div className="layout-stack">
            <p className="text-xs text-ink-muted">
              Inline JSON Schema only. Blank removes the schema. Existing constraints are preserved
              by visual edits; complex schemas can be edited here.
            </p>
            <label className="text-xs">
              {label} schema
              <textarea
                aria-label={`${label} schema`}
                className={`${input} mt-2 font-mono text-xs`}
                disabled={busy}
                rows={18}
                value={raw}
                onChange={(e) => {
                  const text = e.target.value
                  setRaw(text)
                  setErrors([])
                  setStatus('')
                  try {
                    const schema = text.trim() ? JSON.parse(text) : undefined
                    const issue = schemaLimitError(schema)
                    setRawError(issue)
                    if (!issue) setDraft(schema)
                  } catch {
                    setRawError('Invalid JSON. Correct it before applying the schema.')
                  }
                }}
              />
            </label>
            {rawError && (
              <p role="alert" className="text-xs text-red-700">
                {rawError}
              </p>
            )}
            <button
              className={`${btn} self-start`}
              onClick={() =>
                void (async () => {
                  if (
                    await confirm({
                      title: 'Remove schema?',
                      description:
                        'The schema and its response field selection will be removed from this draft.',
                      confirmLabel: 'Remove schema',
                      tone: 'warning',
                    })
                  ) {
                    update(undefined)
                    setEmpty(false)
                    setFields([])
                  }
                })()
              }
            >
              Remove schema
            </button>
          </div>
        )}
      </div>
    </Modal>
  )
}
