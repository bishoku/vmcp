import OperationActions from './OperationActions'
import { useChangeMode } from '../changes'
import { useContext } from 'react'
import { FormContext } from '../form-validation'
import ListPage from '../ListPage'
import { pageSize, pageStart } from '../list-page'
import { SearchField } from '../SearchControls'
import RESTTest from './RESTTest'
import { ToolTabs, BrowseTools } from './ToolViews'
import { useConfigurationPermissions } from '../configuration-access'
import { ToolInvocationPolicy } from '../invocation/UpstreamSecurity'
import { useEffect, useMemo, useState } from 'react'
import { parameterValueError, hasParameterDefault } from './rest-parameters'
import { checkSchemas, schemaLimitError } from './schema-validation'
import { responseSelectionError, restToolPreview, schemaObject } from './rest-tool-preview'
import { inferSchema, mergeExample } from './schema-editor'
import RESTDefinitionTransfer from './RESTDefinitionTransfer'
import RESTImportDialog from './RESTImportDialog'
import RESTOperationDetails from './RESTOperationDetails'
import { formatLabel, inputCounts, returnedSummary } from './rest-operation-summary'
import RESTOperationEditor from './RESTOperationEditor'
import QuickMockOperation from './QuickMockOperation'
import MockUpstreamStatus from './MockUpstreamStatus'
import { parseMockRules } from './mock-rules'
import type { ReactNode } from 'react'
import { Cable, KeyRound } from 'lucide-react'
import { type RESTAuth, type RESTConfig, type RESTOperation, type Upstream } from '../api'
import { ServerPanel } from './ServerPanels'
import { FormField } from '../FormField'
import Select from '../Select'
import { isFallback } from './mock-visual'
import { Checkbox, Switch } from '../SelectionControls'
import { ErrorBox, Modal } from '../ui'
import { btn, input, primary } from '../styles'
import { useConfirm } from '../confirmation'
import { useUnsaved } from '../interaction'

const newOperation = (): RESTOperation => ({
  name: '',
  description: '',
  enabled: true,
  method: 'GET',
  path: '/',
  parameters: [],
  readOnly: false,
})

export default function RESTUpstreamEditor({
  refresh,
  connectionChanged = false,
  value,
  onChange,
  upstream,
  onInvalidChange,
}: {
  refresh?: ReactNode
  connectionChanged?: boolean
  value: RESTConfig
  onChange?: (v: RESTConfig) => void
  upstream: Upstream | null
  onInvalidChange?: (invalid: boolean) => void
}) {
  const review = useChangeMode()
  const [selection, setSelection] = useState(new Set<string>())
  const [copying, setCopying] = useState(false)
  const [quick, setQuick] = useState(false)
  const [detached, setDetached] = useState(new Set<string>())
  const [preview, setPreview] = useState<RESTOperation | null>(null),
    [importing, setImporting] = useState(false),
    [query, setQuery] = useState(''),
    [page, setPage] = useState(0),
    [method, setMethod] = useState(''),
    [status, setStatus] = useState(''),
    [classification, setClassification] = useState('')
  const [view, setView] = useState('details')
  const [inputs, setInputs] = useState(new Map<string, unknown>())
  const [summary, setSummary] = useState('')
  const [returnTo, setReturnTo] = useState<RESTOperation | null>(null)
  const inspect = (op: RESTOperation, tab = 'details') => {
    setView(tab)
    setPreview(op)
  }
  const resetFilters = () => {
    setSelection(new Set())
    setQuery('')
    setMethod('')
    setStatus('')
    setClassification('')
    setPage(0)
  }
  const [draft, setDraft] = useState<RESTOperation | null>(null),
    [draftIndex, setDraftIndex] = useState<number | null>(null),
    [initial, setInitial] = useState('')
  const [invalid, setInvalid] = useState(false),
    [issues, setIssues] = useState<string[]>([]),
    [checking, setChecking] = useState(false)
  const operationDirty = !!draft && (invalid || JSON.stringify(draft) !== initial)
  useUnsaved(operationDirty ? { draft, invalid } : null)
  const confirm = useConfirm()
  const editingOperation = !!draft || importing || quick
  useEffect(() => {
    if (!editingOperation) return
    onInvalidChange?.(true)
    return () => onInvalidChange?.(false)
  }, [editingOperation, onInvalidChange])
  const changedNames = useMemo(() => {
    const savedOperations = new Map(upstream?.rest?.operations.map((op) => [op.name, op]))
    const names = new Set<string>()
    for (const op of value.operations) {
      const saved = savedOperations.get(op.name)
      if (saved !== op && JSON.stringify(saved) !== JSON.stringify(op)) names.add(op.name)
      savedOperations.delete(op.name)
    }
    for (const name of savedOperations.keys()) names.add(name)
    return names
  }, [value.operations, upstream?.rest?.operations])
  const openOperation = (index: number | null, operation: RESTOperation) => {
    setCopying(false)
    setSelection(new Set())
    setDraftIndex(index)
    setDraft(structuredClone(operation))
    setInitial(JSON.stringify(operation))
    setInvalid(false)
    setIssues([])
  }
  const closeOperation = async () => {
    if (checking) return
    if (
      operationDirty &&
      !(await confirm({
        title: 'Discard operation changes?',
        description:
          'Changes made in this operation window will be discarded. Applied upstream draft changes are kept.',
        confirmLabel: 'Discard changes',
        tone: 'warning',
      }))
    )
      return
    setDraft(null)
    if (returnTo) {
      inspect(returnTo)
      setReturnTo(null)
    }
    setInvalid(false)
    setIssues([])
  }
  const apply = async () => {
    if (!draft || !onChange || invalid) return
    const problems: string[] = []
    if (value.mock) {
      try {
        parseMockRules(JSON.stringify(draft.mockRules ?? []))
        if (draft.enabled && !draft.mockRules?.length)
          problems.push('Enabled mock operations require at least one response rule.')
      } catch (e) {
        problems.push((e as Error).message)
      }
    }
    if (!/^[A-Za-z0-9_.-]{1,128}$/.test(draft.name))
      problems.push('Tool name must contain 1–128 letters, numbers, dots, underscores or hyphens.')
    if (value.operations.some((o, i) => i !== draftIndex && o.name === draft.name))
      problems.push('Tool name must be unique.')
    if (!draft.path.startsWith('/') || /[?#]/.test(draft.path))
      problems.push(
        'Operation path must start with / and contain no query or fragment. Add query parameters in Parameters.',
      )
    if (draft.method === 'GET' && draft.bodySchema !== undefined)
      problems.push(
        'GET requests cannot have a body schema. Remove it in Request body or choose another method.',
      )
    const parameterNames = new Set<string>()
    for (const parameter of draft.parameters) {
      if (!/^[A-Za-z0-9_.-]{1,128}$/.test(parameter.name) || parameterNames.has(parameter.name))
        problems.push(`Parameter name must be valid and unique: ${parameter.name || '(empty)'}`)
      parameterNames.add(parameter.name)
    }
    if (draft.bodySchema !== undefined) {
      const body = schemaObject(draft.bodySchema)
      const scalarTypes = ['string', 'number', 'integer', 'boolean', 'null']
      const scalarUnion =
        Array.isArray(body.type) &&
        body.type.length > 0 &&
        body.type.every((type) => scalarTypes.includes(type))
      if (!scalarUnion && !['object', 'array', ...scalarTypes].includes(String(body.type)))
        problems.push('Request body schema must declare an unambiguous root type.')
      const name = draft.bodyArgumentName || 'body'
      if (
        draft.bodyArgumentName &&
        (body.type !== 'array' || !/^[A-Za-z0-9_.-]{1,128}$/.test(name))
      )
        problems.push('Choose a valid root array argument name.')
      const fields =
        body.type === 'object'
          ? new Set([
              ...Object.keys(schemaObject(body.properties)),
              ...(Array.isArray(body.required) ? body.required : []),
            ])
          : new Set([name])
      for (const p of draft.parameters)
        if (fields.has(p.name))
          problems.push(
            `${draft.name}: argument "${p.name}" conflicts between ${p.in} and request body.`,
          )
    }
    const tool = restToolPreview(draft)
    for (const [label, schema] of [
      ['Combined request', tool.inputSchema],
      ['MCP output', tool.outputSchema],
    ] as const) {
      const issue = schemaLimitError(schema)
      if (issue) problems.push(`${label}: ${issue}`)
    }
    const selection = responseSelectionError(
      draft.responseSchema,
      draft.responseFields,
      draft.responseFieldPaths,
    )
    if (selection) problems.push(selection)
    setChecking(true)
    try {
      for (const parameter of draft.parameters) {
        const issue = parameterValueError(parameter, draft.path)
        if (issue) problems.push(`Parameter ${parameter.name}: ${issue}`)
      }
      if (!problems.length)
        problems.push(
          ...(await checkSchemas([
            ...draft.parameters.map((p) => ({
              label: `Parameter ${p.name}: `,
              schema: p.schema,
              sample: hasParameterDefault(p) ? p.defaultValue : undefined,
            })),
            { label: 'Request body: ', schema: draft.bodySchema },
            { label: 'Response: ', schema: draft.responseSchema },
          ])),
        )
      if (problems.length) {
        setIssues(problems)
        requestAnimationFrame(() => document.getElementById('operation-errors')?.focus())
        return
      }
      const operations =
        draftIndex === null
          ? [...value.operations, draft]
          : value.operations.map((o, i) => (i === draftIndex ? draft : o))
      const prior = draftIndex === null ? undefined : value.operations[draftIndex].name
      if (prior !== draft.name)
        setDetached((prev) => new Set([...prev, draft.name, ...(prior ? [prior] : [])]))
      onChange({ ...value, operations })
      resetFilters()
      setPage(Math.floor((draftIndex ?? operations.length - 1) / pageSize))
      setReturnTo(null)
      setDraft(null)
      setInvalid(false)
      setIssues([])
    } finally {
      setChecking(false)
    }
  }
  const validation = useContext(FormContext)
  const invalidRows = new Set(
    validation?.issues.flatMap((issue) => {
      const match = issue.field?.match(/^rest\.operations\.(\d+)(?:\.|$)/)
      return match ? [Number(match[1])] : []
    }),
  )
  const terms = query.toLowerCase().trim().split(/\s+/)
  const pinned = new Set<number>()
  const shown = value.operations
    .map((op, i) => ({ op, i }))
    .filter(({ op, i }) => {
      const text = [
        op.name,
        op.method,
        op.path,
        op.description,
        ...op.parameters.map((p) => p.name),
      ]
        .join(' ')
        .toLowerCase()
      const matches =
        (!method || op.method === method) &&
        (!status ||
          (status === 'changed'
            ? changedNames.has(op.name)
            : op.enabled === (status === 'enabled'))) &&
        (!classification || !!op.readOnly === (classification === 'read')) &&
        terms.every((term) => text.includes(term))
      if (!matches && invalidRows.has(i)) pinned.add(i)
      return matches || invalidRows.has(i)
    })
  // Filters scope bulk actions, including matches beyond the visible page.
  const matching = pinned.size ? shown.filter(({ i }) => !pinned.has(i)) : shown
  const selected = new Set(
    matching.filter(({ op }) => selection.has(op.name)).map(({ op }) => op.name),
  )
  const allSelected = matching.length > 0 && selected.size === matching.length
  const bulk = async (action: 'enable' | 'disable' | 'remove') => {
    if (!onChange || !selected.size) return
    const verb = { enable: 'Enable', disable: 'Disable', remove: 'Remove' }[action]
    const label = verb + ' ' + selected.size + ' operation' + (selected.size === 1 ? '' : 's')
    if (
      !(await confirm({
        title: label + '?',
        description:
          (action === 'enable'
            ? 'These tools will be included in the catalog when the configuration takes effect.'
            : 'Virtual servers using these tools may lose access when the configuration takes effect.') +
          ' Selected across matching pages: ' +
          [...selected].slice(0, 4).join(', ') +
          (selected.size > 4 ? ' …' : ''),
        confirmLabel: label,
        tone: action === 'remove' ? 'danger' : 'warning',
      }))
    )
      return
    if (action === 'remove') setDetached((prev) => new Set([...prev, ...selected]))
    const operations =
      action === 'remove'
        ? value.operations.filter((op) => !selected.has(op.name))
        : value.operations.map((op) =>
            selected.has(op.name) ? { ...op, enabled: action === 'enable' } : op,
          )
    setSelection(new Set())
    onChange({ ...value, operations })
  }
  function duplicate(op: RESTOperation) {
    const copy = structuredClone(op)
    delete copy.headers
    delete copy.headerNames
    copy.enabled = false
    const used = new Set(
      [...value.operations, ...(upstream?.rest?.operations ?? [])].map((o) => o.name),
    )
    let n = 1
    do {
      const suffix = n === 1 ? '_copy' : '_copy_' + n
      copy.name = op.name.slice(0, 128 - suffix.length) + suffix
      n++
    } while (used.has(copy.name))
    openOperation(null, copy)
    setCopying(true)
  }
  const start = pageStart(page, shown.length)
  const displayed = shown.filter(
    ({ i }, index) => invalidRows.has(i) || (index >= start && index < start + pageSize),
  )
  const associated = (op: RESTOperation) =>
    op.enabled && !(onChange && changedNames.has(op.name) && detached.has(op.name))
  const access = useConfigurationPermissions(
    'upstreams',
    upstream?.slug ?? '',
    upstream ? ['rest.execute'] : [],
  )
  const allowed = access.can('rest.execute')
  const position = shown.findIndex(({ op }) => op === preview)
  const saved = upstream?.rest?.operations.find((op) => associated(op) && op.name === preview?.name)
  const inputKey = JSON.stringify([upstream?.slug, upstream?.version, saved?.name])
  const openApi = onChange && (
    <button
      className={btn}
      disabled={value.operations.length >= 200}
      onClick={() => setImporting(true)}
    >
      Import OpenAPI / Swagger
    </button>
  )
  const filtered = !!(query || method || status || classification)
  return (
    <section aria-label="REST to MCP workspace" className="space-y-3 min-w-0">
      {upstream?.rest?.mock && <MockUpstreamStatus upstream={upstream} />}
      {!value.operations.length && onChange && (
        <div className="surface-inset p-5">
          <h3 className="text-base font-semibold">
            {value.mock ? 'Create your first mock response' : 'Create your first REST tool'}
          </h3>
          <p className="mt-1 text-sm text-ink-muted">
            {value.mock
              ? 'Quick mock creates a request and response together. Use Add operation for advanced rules.'
              : 'Start with OpenAPI, import a vMCP operations file or define a single request manually.'}
          </p>
          <p className="mt-2 text-xs text-ink-muted">
            Apply each operation to this draft, then{' '}
            {review ? 'submit it for configuration approval' : 'save the upstream'}.
          </p>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {refresh}
        {!value.mock && (
          <RESTDefinitionTransfer
            openApi={openApi}
            operations={value.operations}
            changedNames={changedNames}
            apply={
              onChange
                ? (operations, summary) => {
                    setSummary(summary)
                    resetFilters()
                    onChange({ ...value, operations })
                  }
                : undefined
            }
          />
        )}
        {onChange && (
          <div className="flex flex-wrap gap-2">
            {value.mock && (
              <button
                className={primary}
                disabled={value.operations.length >= 200}
                onClick={() => setQuick(true)}
              >
                Quick mock operation
              </button>
            )}
            {value.mock && openApi}{' '}
            <button
              className={primary}
              disabled={value.operations.length >= 200}
              onClick={() =>
                openOperation(null, {
                  ...newOperation(),
                  ...(value.mock
                    ? {
                        mockRules: [
                          {
                            name: 'Default response',
                            priority: 1,
                            response: { status: 200, jsonBody: { ok: true } },
                          },
                        ],
                      }
                    : {}),
                })
              }
            >
              Add operation
            </button>
          </div>
        )}
      </div>
      <div className="min-w-0">
        <section aria-label="REST operations" className="space-y-3 min-w-0">
          {summary && onChange && changedNames.size > 0 && (
            <p role="status" className="text-sm">
              {summary} ·{' '}
              {review
                ? 'Submit the upstream for configuration approval.'
                : 'Save the upstream to publish changes.'}{' '}
              <button
                className={btn}
                onClick={() => {
                  resetFilters()
                  setStatus('changed')
                }}
              >
                Show changes
              </button>
            </p>
          )}
          {value.operations.length > 0 && (
            <>
              <div className="grid items-end gap-3 sm:grid-cols-2 xl:grid-cols-[2fr_1fr_1fr_1fr]">
                <SearchField
                  label="Find an operation"
                  visibleLabel
                  placeholder="Tool, path, description or parameter"
                  value={query}
                  onChange={(v) => {
                    setQuery(v)
                    setPage(0)
                  }}
                />
                <label className="text-xs font-medium">
                  HTTP method filter
                  <Select
                    className={input + ' mt-2'}
                    value={method}
                    onChange={(e) => {
                      setMethod(e.target.value)
                      setPage(0)
                    }}
                  >
                    <option value="">All methods</option>
                    {['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((m) => (
                      <option key={m}>{m}</option>
                    ))}
                  </Select>
                </label>
                <label className="text-xs font-medium">
                  Operation status
                  <Select
                    className={input + ' mt-2'}
                    value={status}
                    onChange={(e) => {
                      setStatus(e.target.value)
                      setPage(0)
                    }}
                  >
                    <option value="">All operations</option>
                    <option value="enabled">Enabled</option>
                    <option value="disabled">Disabled</option>
                    {(onChange || status === 'changed') && (
                      <option value="changed">New or modified</option>
                    )}
                  </Select>
                </label>
                <label className="text-xs font-medium">
                  REST classification
                  <Select
                    className={input + ' mt-2'}
                    value={classification}
                    onChange={(e) => {
                      setClassification(e.target.value)
                      setPage(0)
                    }}
                  >
                    <option value="">All</option>
                    <option value="read">Read-only</option>
                    <option value="other">Unmarked</option>
                  </Select>
                </label>
              </div>
              {filtered && (
                <button className={btn} onClick={resetFilters}>
                  Clear operation filters
                </button>
              )}
              <ListPage
                label="operations"
                start={start}
                total={value.operations.length}
                matched={shown.length}
                onPage={setPage}
              />
              {onChange && matching.length > 0 && (
                <div className="flex flex-wrap items-center gap-2 rounded-lg bg-canvas px-3">
                  <Checkbox
                    variant="plain"
                    label={'Select matching operations (' + matching.length + ')'}
                    checked={allSelected}
                    indeterminate={!allSelected && selected.size > 0}
                    onChange={() =>
                      setSelection(
                        allSelected ? new Set() : new Set(matching.map(({ op }) => op.name)),
                      )
                    }
                  />
                  {!!selected.size && (
                    <>
                      <span className="text-xs font-medium">{selected.size} selected</span>
                      <button
                        className={btn}
                        onClick={() => bulk('enable')}
                        disabled={!shown.some(({ op }) => selected.has(op.name) && !op.enabled)}
                      >
                        Enable selected
                      </button>
                      <button
                        className={btn}
                        onClick={() => bulk('disable')}
                        disabled={!shown.some(({ op }) => selected.has(op.name) && op.enabled)}
                      >
                        Disable selected
                      </button>
                      <button className={btn + ' text-red-700'} onClick={() => bulk('remove')}>
                        Remove selected
                      </button>
                    </>
                  )}
                </div>
              )}
            </>
          )}
          <div key={start} className="max-h-[36rem] overflow-auto divide-y divide-line">
            {displayed.map(({ op, i }) => (
              <article
                key={i}
                data-validation-field={`rest.operations.${i}`}
                tabIndex={-1}
                className="min-w-0 py-3 space-y-1"
              >
                <div className="flex flex-wrap items-center justify-between gap-3">
                  {onChange && (
                    <input
                      disabled={pinned.has(i)}
                      type="checkbox"
                      className="choice-input choice-checkbox"
                      aria-label={'Select operation ' + op.name}
                      checked={selected.has(op.name)}
                      onChange={(e) => {
                        const next = new Set(selected)
                        if (e.target.checked) next.add(op.name)
                        else next.delete(op.name)
                        setSelection(next)
                      }}
                    />
                  )}
                  <button
                    aria-label={'Details ' + op.name}
                    title={op.method + ' ' + op.path}
                    className="min-w-0 flex-1 basis-64 text-left"
                    onClick={() => inspect(op)}
                  >
                    <span className="mr-3 inline-block break-all text-sm font-semibold text-accent-700">
                      {op.name || 'Untitled tool'}
                    </span>
                    <span className="mt-1 inline-block break-all font-mono text-xs">
                      <strong
                        className={
                          'rounded px-2 py-1 ' +
                          {
                            GET: 'bg-emerald-50 text-emerald-800',
                            POST: 'bg-accent-50 text-accent-700',
                            PUT: 'bg-amber-50 text-amber-900',
                            PATCH: 'bg-purple-50 text-purple-800',
                            DELETE: 'bg-red-50 text-red-700',
                          }[op.method]
                        }
                      >
                        {op.method}
                      </strong>{' '}
                      {op.path}
                    </span>
                    {op.description && (
                      <span className="mt-1 line-clamp-1 break-all text-xs text-ink-muted">
                        {op.description}
                      </span>
                    )}
                  </button>
                  <div className="flex flex-wrap gap-2">
                    <button
                      className={btn}
                      aria-label={'Preview and test ' + op.name}
                      onClick={() => inspect(op, 'test')}
                    >
                      Preview &amp; test
                    </button>
                    {onChange && (
                      <button
                        className={btn}
                        aria-label={'Edit operation ' + op.name}
                        onClick={() => openOperation(i, op)}
                      >
                        Edit
                      </button>
                    )}
                    {onChange && (
                      <OperationActions name={op.name}>
                        <button className={btn} onClick={() => inspect(op)}>
                          View details
                        </button>
                        <button
                          className={btn}
                          onClick={() => {
                            setSelection(new Set())
                            onChange({
                              ...value,
                              operations: value.operations.map((item, index) =>
                                index === i ? { ...item, enabled: !item.enabled } : item,
                              ),
                            })
                          }}
                        >
                          {op.enabled ? 'Disable' : 'Enable'}
                        </button>
                        <button
                          className={btn}
                          disabled={value.operations.length >= 200}
                          aria-label={'Duplicate operation ' + op.name}
                          onClick={() => duplicate(op)}
                        >
                          Duplicate
                        </button>
                        <button
                          aria-label={'Remove ' + op.name}
                          className={`${btn} action-danger-outline`}
                          onClick={async () => {
                            if (
                              await confirm({
                                title: 'Remove operation?',
                                description:
                                  'Once applied, virtual servers selecting this tool will no longer be able to call it.',
                                confirmLabel: 'Remove operation',
                                tone: 'danger',
                              })
                            ) {
                              setSelection(new Set())
                              setDetached((prev) => new Set([...prev, op.name]))
                              onChange({
                                ...value,
                                operations: value.operations.filter((_, j) => j !== i),
                              })
                            }
                          }}
                        >
                          Remove
                        </button>
                      </OperationActions>
                    )}{' '}
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-ink-muted">
                  <strong className={op.enabled ? 'text-emerald-700' : ''}>
                    {op.enabled ? 'Enabled' : 'Disabled'}
                  </strong>
                  {invalidRows.has(i) && <strong className="text-red-700">Needs attention</strong>}
                  {onChange && changedNames.has(op.name) && (
                    <strong className="text-amber-700">Unsaved change</strong>
                  )}
                  <span>{op.readOnly ? 'Read-only' : 'Not marked read-only'}</span>
                  <span>{inputCounts(op, true)}</span>
                  <span>{returnedSummary(op).split(' · ')[0]}</span>
                  <span>
                    {formatLabel(op)}
                    {op.bodySchema !== undefined ? ' · JSON body' : ''}
                  </span>
                  {value.mock && (
                    <span>
                      {op.mockRules?.length ?? 0} responses · HTTP{' '}
                      {[...new Set(op.mockRules?.map((r) => r.response.status))].join(', ') || '—'}{' '}
                      · {op.mockRules?.some(isFallback) ? 'Fallback configured' : 'No fallback'}
                    </span>
                  )}
                  <ToolInvocationPolicy name={op.name} compact />
                </div>
              </article>
            ))}
            {!shown.length && (value.operations.length > 0 || !onChange) && (
              <p className="text-sm text-ink-muted">
                {value.operations.length
                  ? 'No operations match these filters.'
                  : onChange
                    ? 'Add operation to define one request. Import OpenAPI / Swagger to generate tools from an API description.' +
                      (value.mock ? '' : ' Import operations file to transfer vMCP definitions.')
                    : 'No operations configured.'}
              </p>
            )}
          </div>
        </section>
        {preview && position >= 0 && (
          <Modal
            size="wide"
            title={`REST operation details · ${preview.name}`}
            footer={
              <div className="flex flex-wrap items-center justify-between gap-2">
                <BrowseTools
                  position={position}
                  total={shown.length}
                  move={(i) => inspect(shown[i].op, view)}
                />
                {onChange && (
                  <button
                    className={primary}
                    onClick={() => {
                      setReturnTo(preview)
                      setPreview(null)
                      openOperation(shown[position].i, preview)
                    }}
                  >
                    Edit operation
                  </button>
                )}
              </div>
            }
            onClose={() => setPreview(null)}
          >
            <ToolTabs
              label="Operation views"
              active={view}
              select={setView}
              tabs={[
                { id: 'details', label: 'Details' },
                { id: 'test', label: 'Preview & test' },
              ]}
            >
              {view === 'details' ? (
                <div className="pt-4" key={preview.name}>
                  <RESTOperationDetails operation={preview} />
                </div>
              ) : upstream && saved ? (
                <RESTTest
                  key={inputKey + allowed}
                  allowed={allowed}
                  upstream={upstream}
                  operation={saved}
                  changed={changedNames.has(preview.name)}
                  connectionChanged={connectionChanged}
                  value={inputs.has(inputKey) ? inputs.get(inputKey) : {}}
                  change={(v) => setInputs((prev) => new Map(prev).set(inputKey, v))}
                  onUseResponse={
                    onChange && preview.responseFormat !== 'text'
                      ? (result) => {
                          const next = {
                            ...preview,
                            responseSchema: mergeExample(
                              preview.responseSchema,
                              inferSchema(result),
                            ),
                          }
                          setPreview(null)
                          setReturnTo(preview)
                          openOperation(shown[position].i, next)
                        }
                      : undefined
                  }
                />
              ) : (
                <p className="py-4 text-sm">
                  This operation must be saved and enabled before previewing a request.
                </p>
              )}
            </ToolTabs>
          </Modal>
        )}
      </div>
      {quick && onChange && (
        <QuickMockOperation
          onClose={() => setQuick(false)}
          onReview={(operation) => {
            setQuick(false)
            openOperation(null, operation)
          }}
        />
      )}
      {importing && onChange && (
        <RESTImportDialog
          existing={value.operations}
          onClose={() => setImporting(false)}
          onApply={(operations) => {
            setSummary(operations.length + ' added to draft')
            onChange({
              ...value,
              operations: [
                ...value.operations,
                ...operations.map((op) =>
                  value.mock
                    ? {
                        ...op,
                        mockRules: [
                          {
                            name: 'Default response',
                            priority: 1,
                            response: { status: 200, jsonBody: { ok: true } },
                          },
                        ],
                      }
                    : op,
                ),
              ],
            })
            resetFilters()
            setPage(Math.floor(value.operations.length / pageSize))
            setImporting(false)
          }}
        />
      )}
      {draft && (
        <Modal
          title={draftIndex === null ? 'Create REST operation' : 'Edit REST operation'}
          size="audit"
          busy={checking}
          hasUnsavedChanges={operationDirty}
          onClose={() => void closeOperation()}
          description={
            copying
              ? 'The copy starts disabled. Operation headers are omitted. Review the path, mappings and credentials before enabling.'
              : 'Apply changes to the upstream draft. Changes take effect when the configuration is applied.'
          }
          footer={
            <div className="flex flex-wrap justify-end gap-3">
              <button className={btn} onClick={() => void closeOperation()}>
                {onChange ? 'Cancel operation changes' : 'Close operation'}
              </button>
              {onChange && (
                <button
                  className={primary}
                  disabled={invalid || checking}
                  onClick={() => void apply()}
                >
                  {checking ? 'Checking…' : 'Apply operation to upstream draft'}
                </button>
              )}
            </div>
          }
        >
          <div className="layout-stack">
            {!!issues.length && (
              <div tabIndex={-1} id="operation-errors">
                <ErrorBox title="Operation needs attention">
                  <ul className="space-y-1">
                    {issues.map((issue, i) => (
                      <li key={i}>{issue}</li>
                    ))}
                  </ul>
                </ErrorBox>
              </div>
            )}
            <div className="layout-stack">
              <RESTOperationEditor
                mockMode={!!value.mock}
                operation={draft}
                index={draftIndex ?? value.operations.length}
                names={[
                  ...value.operations.filter((_, i) => i !== draftIndex).map((op) => op.name),
                  draft.name,
                ]}
                onInvalidChange={setInvalid}
                onChange={onChange ? setDraft : undefined}
              />
            </div>
          </div>
        </Modal>
      )}
    </section>
  )
}

export function RESTConnectionSettings({
  value,
  onChange,
}: {
  value: RESTConfig
  onChange?: (v: RESTConfig) => void
}) {
  const set = (patch: Partial<RESTConfig>) => onChange?.({ ...value, ...patch })
  const auth = (patch: Partial<RESTAuth>) => set({ auth: { ...value.auth, ...patch } })
  return (
    <>
      <ServerPanel
        title="REST authentication"
        description="Service credentials are encrypted and never returned by the API"
        icon={KeyRound}
      >
        <fieldset disabled={!onChange} className="panel-body layout-stack min-w-0">
          <FormField name="rest.auth.type" label="Authentication">
            <Select
              className={input}
              value={value.auth.type}
              onChange={(e) =>
                set({
                  auth: {
                    type: e.target.value as RESTAuth['type'],
                    tokenAuthMethod: 'client_secret_basic',
                  },
                })
              }
            >
              <option value="none">None / manual headers</option>
              <option value="basic">Basic Auth</option>
              <option value="bearer">Bearer token</option>
              <option value="oauth2">OAuth 2.0 Client Credentials</option>
            </Select>
          </FormField>
          {value.auth.type === 'basic' && (
            <>
              <FormField name="rest.auth.username" label="Username" required>
                <input
                  className={input}
                  value={value.auth.username ?? ''}
                  onChange={(e) => auth({ username: e.target.value })}
                />
              </FormField>
              <FormField
                name="rest.auth.password"
                label="Password"
                hint="Leave empty to keep the stored password."
              >
                <input
                  className={input}
                  type="password"
                  autoComplete="new-password"
                  placeholder={value.auth.hasPassword ? 'Stored password' : ''}
                  value={value.auth.password ?? ''}
                  onChange={(e) => auth({ password: e.target.value })}
                />
              </FormField>
            </>
          )}
          {value.auth.type === 'bearer' && (
            <FormField
              name="rest.auth.token"
              label="Bearer token"
              hint="Leave empty to keep the stored token."
            >
              <input
                className={input}
                type="password"
                autoComplete="new-password"
                placeholder={value.auth.hasToken ? 'Stored token' : ''}
                value={value.auth.token ?? ''}
                onChange={(e) => auth({ token: e.target.value })}
              />
            </FormField>
          )}
          {value.auth.type === 'oauth2' && (
            <>
              <FormField name="rest.auth.tokenUrl" label="Token endpoint" required>
                <input
                  className={input}
                  value={value.auth.tokenUrl ?? ''}
                  onChange={(e) => auth({ tokenUrl: e.target.value })}
                />
              </FormField>
              <FormField name="rest.auth.clientId" label="Client ID" required>
                <input
                  className={input}
                  value={value.auth.clientId ?? ''}
                  onChange={(e) => auth({ clientId: e.target.value })}
                />
              </FormField>
              <FormField
                name="rest.auth.clientSecret"
                label="Client secret"
                hint="Leave empty to keep the stored secret."
              >
                <input
                  className={input}
                  type="password"
                  autoComplete="new-password"
                  placeholder={value.auth.hasClientSecret ? 'Stored secret' : ''}
                  value={value.auth.clientSecret ?? ''}
                  onChange={(e) => auth({ clientSecret: e.target.value })}
                />
              </FormField>
              <FormField name="rest.auth.scopes" label="Scopes" hint="Space-separated scopes">
                <input
                  className={input}
                  value={(value.auth.scopes ?? []).join(' ')}
                  onChange={(e) => auth({ scopes: e.target.value.split(' ') })}
                />
              </FormField>
              <FormField name="rest.auth.audience" label="Audience">
                <input
                  className={input}
                  value={value.auth.audience ?? ''}
                  onChange={(e) => auth({ audience: e.target.value })}
                />
              </FormField>
              <FormField name="rest.auth.tokenAuthMethod" label="Token authentication">
                <Select
                  className={input}
                  value={value.auth.tokenAuthMethod ?? 'client_secret_basic'}
                  onChange={(e) =>
                    auth({ tokenAuthMethod: e.target.value as RESTAuth['tokenAuthMethod'] })
                  }
                >
                  <option value="client_secret_basic">Authorization header</option>
                  <option value="client_secret_post">Request body</option>
                </Select>
              </FormField>
              <p className="text-xs text-ink-muted">
                Tokens are cached. REST operations are never automatically replayed, including after
                a 401 response.
              </p>
            </>
          )}
        </fieldset>
      </ServerPanel>
      <ServerPanel
        title="REST request controls"
        description="Explicit identity forwarding and bounded execution"
        icon={Cable}
      >
        <fieldset disabled={!onChange} className="panel-body layout-stack min-w-0">
          <FormField
            name="rest.timeoutSeconds"
            label="Request timeout (seconds)"
            hint="1–120 seconds, including token acquisition"
          >
            <input
              type="number"
              min={1}
              max={120}
              className={input}
              value={value.timeoutSeconds}
              onChange={(e) => set({ timeoutSeconds: Number(e.target.value) })}
            />
          </FormField>
          <Switch
            label="Forward verified agent identity"
            checked={value.forwardIdentity}
            onChange={(e) =>
              set({
                forwardIdentity: e.target.checked,
                requireIdentity: e.target.checked && value.requireIdentity,
              })
            }
          />
          <p className="text-xs leading-relaxed text-ink-muted">
            Adds X-VMCP-Agent-Id, X-VMCP-Auth-Type and X-VMCP-Virtual-Server from the authenticated
            session. Anonymous callers send no identity headers. Caller-supplied headers cannot
            override this identity.
          </p>
          <Switch
            label="Require verified identity"
            disabled={!value.forwardIdentity}
            checked={value.requireIdentity}
            onChange={(e) => set({ requireIdentity: e.target.checked })}
          />
          <Switch
            label="Allow unencrypted HTTP"
            checked={value.allowInsecureHttp}
            onChange={(e) => set({ allowInsecureHttp: e.target.checked })}
          />
          <p className="text-xs text-ink-muted">
            HTTPS is the default. The HTTP exception also applies to the token endpoint; use it only
            in trusted development environments. Network access rules still apply.
          </p>
        </fieldset>
      </ServerPanel>
    </>
  )
}
