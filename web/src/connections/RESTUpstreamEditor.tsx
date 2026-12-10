import { useContext } from 'react'
import { FormContext } from '../form-validation'
import ListPage from '../ListPage'
import { pageSize, pageStart } from '../list-page'
import { SearchField } from '../SearchControls'
import { useImperativeHandle, useRef, type Ref } from 'react'
import { ToolInvocationPolicy } from '../invocation/UpstreamSecurity'
import { useConfigurationPermissions } from '../configuration-access'
import { useEffect, useMemo, useState } from 'react'
import { parameterValueError, hasParameterDefault } from './rest-parameters'
import { checkSchemas, schemaLimitError } from './schema-validation'
import { responseSelectionError, restToolPreview, schemaObject } from './rest-tool-preview'
import { inferSchema, mergeExample, objectSchema } from './schema-editor'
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
import { api, type RESTAuth, type RESTConfig, type RESTOperation, type Upstream } from '../api'
import { ServerPanel } from './ServerPanels'
import { FormField } from '../FormField'
import Select from '../Select'
import { Switch } from '../SelectionControls'
import { ErrorBox, Modal } from '../ui'
import { btn, input, primary } from '../styles'
import { useConfirm } from '../confirmation'
import { useOperation, useUnsaved } from '../interaction'

const newOperation = (): RESTOperation => ({
  name: '',
  description: '',
  enabled: true,
  method: 'GET',
  path: '/',
  parameters: [],
  readOnly: false,
})
const json = (value: unknown) => (value === undefined ? '' : JSON.stringify(value, null, 2))

export default function RESTUpstreamEditor({
  refresh,
  value,
  onChange,
  upstream,
  onInvalidChange,
}: {
  refresh?: ReactNode
  value: RESTConfig
  onChange?: (v: RESTConfig) => void
  upstream: Upstream | null
  onInvalidChange?: (invalid: boolean) => void
}) {
  const [quick, setQuick] = useState(false)
  const [preview, setPreview] = useState<RESTOperation | null>(null),
    [importing, setImporting] = useState(false),
    [query, setQuery] = useState(''),
    [page, setPage] = useState(0),
    [method, setMethod] = useState(''),
    [status, setStatus] = useState(''),
    [classification, setClassification] = useState('')
  const tester = useRef<((name: string) => void) | null>(null)
  const resetFilters = () => {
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
  useUnsaved(draft && (invalid || JSON.stringify(draft) !== initial) ? { draft, invalid } : null)
  const confirm = useConfirm()
  useEffect(() => {
    onInvalidChange?.(!!draft || importing || quick)
    return () => onInvalidChange?.(false)
  }, [draft, importing, quick, onInvalidChange])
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
    setDraftIndex(index)
    setDraft(structuredClone(operation))
    setInitial(JSON.stringify(operation))
    setInvalid(false)
    setIssues([])
  }
  const closeOperation = async () => {
    if (checking) return
    if (
      draft &&
      (invalid || JSON.stringify(draft) !== initial) &&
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
        'GET requests cannot have a body schema. Remove it in Advanced settings or choose another method.',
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
        return
      }
      const operations =
        draftIndex === null
          ? [...value.operations, draft]
          : value.operations.map((o, i) => (i === draftIndex ? draft : o))
      onChange({ ...value, operations })
      resetFilters()
      setPage(Math.floor((draftIndex ?? operations.length - 1) / pageSize))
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
  const shown = value.operations
    .map((op, i) => ({ op, i }))
    .filter(({ op, i }) => {
      if (invalidRows.has(i)) return true
      const text = [
        op.name,
        op.method,
        op.path,
        op.description,
        ...op.parameters.map((p) => p.name),
      ]
        .join(' ')
        .toLowerCase()
      return (
        (!method || op.method === method) &&
        (!status ||
          (status === 'changed'
            ? changedNames.has(op.name)
            : op.enabled === (status === 'enabled'))) &&
        (!classification || !!op.readOnly === (classification === 'read')) &&
        terms.every((term) => text.includes(term))
      )
    })
  const start = pageStart(page, shown.length)
  const displayed = shown.filter(
    ({ i }, index) => invalidRows.has(i) || (index >= start && index < start + pageSize),
  )
  const testable = new Set(
    upstream?.rest?.operations.filter((op) => op.enabled).map((op) => op.name),
  )
  const filtered = !!(query || method || status || classification)
  return (
    <section aria-label="REST to MCP workspace" className="layout-stack min-w-0">
      <div className="flex flex-wrap items-center gap-2">
        {refresh}
        {!value.mock && (
          <RESTDefinitionTransfer
            operations={value.operations}
            apply={
              onChange
                ? (operations) => {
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
            <button
              className={btn}
              disabled={value.operations.length >= 200}
              onClick={() => setImporting(true)}
            >
              Import OpenAPI / Swagger
            </button>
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
        <section aria-label="REST operations" className="layout-stack min-w-0">
          <p className="text-sm text-ink-muted">
            {value.operations.filter((op) => op.enabled).length} enabled ·{' '}
            {value.operations.filter((op) => !op.enabled).length} disabled
            {onChange
              ? ' · Apply each operation to the draft, then save the upstream.'
              : ' · Open an operation to inspect its inputs and result.'}
          </p>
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
          <div key={start} className="max-h-[36rem] overflow-auto divide-y divide-line">
            {displayed.map(({ op, i }) => (
              <article
                key={i}
                data-validation-field={`rest.operations.${i}`}
                tabIndex={-1}
                className="min-w-0 py-3 space-y-2"
              >
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <button
                    aria-label={`${op.name || 'Untitled tool'} ${op.method} ${op.path}`}
                    className="min-w-0 flex-1 basis-64 text-left"
                    onClick={() => setPreview(op)}
                  >
                    <span className="block break-all text-sm font-semibold text-accent-700">
                      {op.name || 'Untitled tool'}
                    </span>
                    <span className="mt-1 block break-all font-mono text-xs">
                      <strong>{op.method}</strong> {op.path}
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
                      aria-label={'Details ' + op.name}
                      onClick={() => setPreview(op)}
                    >
                      Details
                    </button>
                    {testable.has(op.name) && (
                      <button
                        className={btn}
                        aria-label={'Preview or test saved ' + op.name}
                        onClick={() => tester.current?.(op.name)}
                      >
                        Preview &amp; test
                      </button>
                    )}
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
                      <button
                        aria-label={'Remove ' + op.name}
                        className={`${btn} action-danger-outline`}
                        onClick={async () => {
                          if (
                            await confirm({
                              title: 'Remove operation?',
                              description:
                                'After Save, virtual servers selecting this tool will no longer be able to call it.',
                              confirmLabel: 'Remove operation',
                              tone: 'danger',
                            })
                          ) {
                            onChange({
                              ...value,
                              operations: value.operations.filter((_, j) => j !== i),
                            })
                          }
                        }}
                      >
                        Remove
                      </button>
                    )}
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
                  <span>{inputCounts(op)}</span>
                  <span>{returnedSummary(op)}</span>
                  <span>
                    {formatLabel(op)}
                    {op.bodySchema !== undefined ? ' · JSON body' : ''}
                  </span>
                  {value.mock && <span>{op.mockRules?.length ?? 0} responses</span>}
                  <ToolInvocationPolicy name={op.name} compact />
                </div>
              </article>
            ))}
            {!shown.length && (
              <p className="text-sm text-ink-muted">
                {value.operations.length
                  ? 'No operations match these filters.'
                  : onChange
                    ? 'Import OpenAPI / Swagger or add your first operation.'
                    : 'No operations configured.'}
              </p>
            )}
          </div>
        </section>
        {preview && (
          <Modal
            size="wide"
            title={`REST operation details · ${preview.name}`}
            footer={
              onChange ? (
                <button
                  className={primary}
                  onClick={() => {
                    const i = value.operations.indexOf(preview)
                    if (i >= 0) {
                      setPreview(null)
                      openOperation(i, preview)
                    }
                  }}
                >
                  Edit operation
                </button>
              ) : undefined
            }
            onClose={() => setPreview(null)}
          >
            <RESTOperationDetails operation={preview} />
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
          title={`${onChange ? 'Edit' : 'View'} REST operation`}
          size="audit"
          busy={checking}
          onClose={() => void closeOperation()}
          description="Apply changes to the upstream draft. Save the upstream afterward to publish them."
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
              <ErrorBox title="Operation needs attention">
                <ul className="space-y-1">
                  {issues.map((issue, i) => (
                    <li key={i}>{issue}</li>
                  ))}
                </ul>
              </ErrorBox>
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
      {upstream?.rest?.mock && <MockUpstreamStatus upstream={upstream} />}
      {upstream && (
        <RESTTest
          tester={tester}
          key={upstream.version}
          upstream={upstream}
          onUseResponse={
            onChange
              ? (name, result) => {
                  const position = value.operations.findIndex((op) => op.name === name)
                  if (position >= 0) {
                    const op = value.operations[position]
                    openOperation(position, {
                      ...op,
                      responseSchema: mergeExample(op.responseSchema, inferSchema(result)),
                    })
                  }
                }
              : undefined
          }
          changedNames={changedNames}
          draftNames={value.operations
            .filter((op) => op.responseFormat !== 'text')
            .map((op) => op.name)}
        />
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

function RESTTest({
  tester,
  upstream,
  onUseResponse,
  draftNames,
  changedNames,
}: {
  upstream: Upstream
  onUseResponse?: (name: string, value: unknown) => void
  changedNames: Set<string>
  tester: Ref<(name: string) => void>
  draftNames: string[]
}) {
  const [operation, setOperation] = useState(
    upstream.rest?.operations.find((o) => o.enabled)?.name ?? '',
  )
  const [sample, setSample] = useState<{ operation: string; value: unknown }>()
  const [agentResult, setAgentResult] = useState<string>()
  const savedOperation = upstream.rest?.operations.find((op) => op.name === operation)
  const operationField = useRef<HTMLSelectElement>(null)
  const [inputs, setInputs] = useState(() => new Map<string, string>())
  const args = inputs.get(operation) ?? '{}'
  const setArgs = (text: string) => {
    setInputs((prev) => new Map(prev).set(operation, text))
    clearResult()
  }
  const [result, setResult] = useState(''),
    [error, setError] = useState('')
  const { busy, run } = useOperation(),
    confirm = useConfirm()
  const access = useConfigurationPermissions('upstreams', upstream.slug, ['rest.execute'])
  const canExecute = access.can('rest.execute')
  const clearResult = () => {
    setError('')
    setAgentResult(undefined)
    setResult('')
    setSample(undefined)
  }
  const choose = (name: string) => {
    if (busy || name === operation) return
    setOperation(name)
    clearResult()
  }
  useImperativeHandle(tester, () => (name) => {
    choose(name)
    operationField.current?.focus()
    operationField.current?.scrollIntoView?.({ block: 'center' })
  })
  const perform = (action: 'preview' | 'test') =>
    run(async () => {
      clearResult()
      try {
        const parsed = JSON.parse(args)
        if (
          action === 'test' &&
          !(await confirm({
            title: 'Execute REST operation?',
            description:
              'This sends a real request using saved credentials and may change data in the REST service. It will not be retried or impersonate an agent.',
            confirmLabel: 'Execute request',
            tone: 'warning',
          }))
        )
          return
        const response = await api.restOperation(
          upstream.slug,
          action,
          operation,
          parsed,
          upstream.version,
        )
        setResult(json(response))
        const envelope = objectSchema(response),
          structured = objectSchema(envelope.structuredContent)
        if (action === 'test' && !envelope.isError && Object.hasOwn(structured, 'result')) {
          setAgentResult(
            savedOperation?.responseFormat === 'text' && typeof structured.result === 'string'
              ? structured.result
              : json(structured.result),
          )
        }
        if (envelope.isError) {
          const content = Array.isArray(envelope.content) ? envelope.content : []
          const message = content
            .map((item) => objectSchema(item).text)
            .filter((text) => typeof text === 'string')
            .join(' ')
          setError(message || 'The saved REST operation returned an error.')
        }
        if (
          action === 'test' &&
          upstream.rest?.operations.find((op) => op.name === operation)?.responseFormat !==
            'text' &&
          !envelope.isError &&
          Object.hasOwn(structured, 'result')
        )
          setSample({ operation, value: structured.result })
      } catch (e) {
        setError(e instanceof Error ? e.message : 'Request failed')
      }
    })
  return (
    <ServerPanel
      title="Operation preview & test"
      description="Preview builds the request from the saved configuration. Only an explicitly confirmed test sends it to the upstream."
      icon={Cable}
    >
      <div className="panel-body layout-stack">
        <FormField name="rest.test.operation" label="Operation">
          <Select
            disabled={busy}
            className={input}
            ref={operationField}
            value={operation}
            onChange={(e) => choose(e.target.value)}
          >
            {upstream.rest?.operations
              .filter((o) => o.enabled)
              .map((o) => (
                <option key={o.name}>{o.name}</option>
              ))}
          </Select>
        </FormField>
        {savedOperation && (
          <p role="status" className="text-sm">
            <code className="block break-all">
              {savedOperation.method} {savedOperation.path}
            </code>
            {changedNames.has(operation) && 'This operation has unsaved changes. '}Preview and test
            use the saved {formatLabel(savedOperation)} operation.
          </p>
        )}
        <FormField name="rest.test.arguments" label="Tool arguments (JSON)">
          <textarea
            className={`${input} font-mono`}
            rows={5}
            disabled={busy}
            value={args}
            onChange={(e) => setArgs(e.target.value)}
          />
        </FormField>
        <div className="flex flex-wrap gap-2">
          <button
            className={btn}
            disabled={!canExecute || busy || !operation}
            onClick={() => void perform('preview')}
          >
            Preview request
          </button>
          <button
            className={btn}
            disabled={
              !canExecute ||
              busy ||
              !operation ||
              !upstream.enabled ||
              upstream.rest?.requireIdentity
            }
            onClick={() => void perform('test')}
          >
            Execute test request
          </button>
        </div>
        <p className="text-xs text-ink-muted">
          Preview and test require REST execution permission. Tests also require an enabled
          upstream. Identity-required operations must be tested through an authenticated MCP client.
        </p>
        {sample && (
          <>
            <p className="text-xs text-ink-muted">
              Generate from the saved operation’s returned result (including any saved field
              projection). Existing schema rules are preserved. Edit the upstream to apply it to the
              draft.
            </p>
            <button
              className={btn}
              disabled={!onUseResponse || busy || !draftNames.includes(sample.operation)}
              onClick={() => {
                try {
                  onUseResponse?.(sample.operation, sample.value)
                  setSample(undefined)
                } catch (e) {
                  setError((e as Error).message)
                }
              }}
            >
              Use test response as schema
            </button>
          </>
        )}
        {error && <ErrorBox>{error}</ErrorBox>}
        {agentResult !== undefined && (
          <section>
            <h3>Agent result</h3>
            <pre
              aria-label="Agent result"
              className="surface-inset whitespace-pre-wrap break-all p-3 text-xs"
            >
              {agentResult}
            </pre>
          </section>
        )}
        {result &&
          (agentResult !== undefined || error ? (
            <details>
              <summary>Full MCP response</summary>
              <pre
                className="surface-inset whitespace-pre-wrap break-all p-3 text-xs"
                aria-label="REST operation result"
              >
                {result}
              </pre>
            </details>
          ) : (
            <pre
              className="surface-inset whitespace-pre-wrap break-all p-3 text-xs"
              aria-label="REST operation result"
            >
              {result}
            </pre>
          ))}
      </div>
    </ServerPanel>
  )
}
