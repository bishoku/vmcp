import { SearchField } from '../SearchControls'
import { useEffect, useState, useCallback, type InputHTMLAttributes } from 'react'
import {
  parameterBehavior,
  hasParameterDefault,
  initialParameterDefault,
  parseParameterDefault,
  parameterValueError,
} from './rest-parameters'
import { flushSync } from 'react-dom'
import { useConfirm } from '../confirmation'
import MockRulesEditor from './MockRulesEditor'
import SchemaEditor from './SchemaEditor'
import RESTToolPreview from './RESTToolPreview'
import { Wrench } from 'lucide-react'
import type { RESTOperation } from '../api'
import { FormField } from '../FormField'
import Select from '../Select'
import { Switch } from '../SelectionControls'
import { useUnsaved } from '../interaction'
import { ToolTabs } from './ToolViews'
import { btn, input } from '../styles'
import { ServerPanel } from './ServerPanels'
import { pathParameters, schemaObject, responseSelectionError } from './rest-tool-preview'

const json = (value: unknown) => (value === undefined ? '' : JSON.stringify(value, null, 2))
const validName = /^[A-Za-z0-9_.-]{1,128}$/

export default function RESTOperationEditor({
  operation,
  index,
  onChange,
  onInvalidChange,
  names,
  mockMode = false,
}: {
  mockMode?: boolean
  operation: RESTOperation
  index: number
  onChange?: (operation: RESTOperation) => void
  onInvalidChange: (invalid: boolean) => void
  names: string[]
}) {
  // Invalid JSON remains local until corrected. Navigation must explicitly discard it.
  const [view, setView] = useState('tool')
  const [parameterQuery, setParameterQuery] = useState('')
  const [body, setBody] = useState(json(operation.bodySchema))
  const [response, setResponse] = useState(json(operation.responseSchema))
  const [headers, setHeaders] = useState(json(operation.headers))
  const [statuses, setStatuses] = useState((operation.successStatuses ?? []).join(', '))
  const [parametersJSON, setParametersJSON] = useState(json(operation.parameters))
  const [errors, setErrors] = useState<Record<string, string>>({})
  const mockInvalid = useCallback(
    (invalid: boolean) =>
      setErrors((previous) => {
        const value = invalid ? 'Resolve mock response rule errors.' : ''
        return previous.mock === value ? previous : { ...previous, mock: value }
      }),
    [],
  )
  const confirm = useConfirm()
  const textResponse = operation.responseFormat === 'text'
  const hasResponseRules =
    operation.responseSchema !== undefined ||
    !!operation.responseFields?.length ||
    !!operation.responseFieldPaths?.length ||
    !!errors.responseSchema
  const invalidSections = [
    operation.parameters.some((p) => !!parameterValueError(p, operation.path)) ? 'Parameters' : '',
    responseSelectionError(
      operation.responseSchema,
      operation.responseFields,
      operation.responseFieldPaths,
    )
      ? 'Response'
      : '',
    errors.mock ? 'Mock responses' : '',
    errors.statuses ? 'Response' : '',
    Object.entries(errors).some(([key, value]) => key !== 'mock' && key !== 'statuses' && value)
      ? 'Advanced'
      : '',
  ].filter(Boolean)
  const invalid = invalidSections.length > 0
  // Valid edits belong to the parent's draft, which is cleaned on Save. Only
  // unparsed local text needs a separate navigation guard.
  useUnsaved(invalid ? { body, response, headers, statuses, parametersJSON } : null)
  useEffect(() => {
    onInvalidChange(invalid)
    return () => onInvalidChange(false)
  }, [invalid, onInvalidChange])
  const set = (patch: Partial<RESTOperation>) => {
    if (patch.parameters) setParametersJSON(json(patch.parameters))
    const next = { ...operation, ...patch }
    if (schemaObject(next.bodySchema).type !== 'array') delete next.bodyArgumentName
    onChange?.(next)
  }
  const field = (name: string) => `rest.operations.${index}.${name}`
  const parse = (key: 'bodySchema' | 'responseSchema' | 'headers', text: string) => {
    try {
      const value: unknown = text.trim() ? JSON.parse(text) : undefined
      if (key === 'headers') {
        if (
          value !== undefined &&
          (value === null ||
            Array.isArray(value) ||
            typeof value !== 'object' ||
            Object.values(value).some((item) => typeof item !== 'string'))
        )
          throw Error('Use a JSON object with string header values.')
      } else if (
        value !== undefined &&
        typeof value !== 'boolean' &&
        (value === null || Array.isArray(value) || typeof value !== 'object')
      ) {
        throw Error('Use a JSON Schema object or boolean.')
      }
      set({ [key]: value })
      setErrors((previous) => ({ ...previous, [key]: '' }))
    } catch (error) {
      setErrors((previous) => ({
        ...previous,
        [key]:
          error instanceof SyntaxError
            ? 'Invalid JSON. Correct this field before saving or switching tools.'
            : String((error as Error).message),
      }))
    }
  }
  const [scope, setScope] = useState('all')
  const [editing, setEditing] = useState<number | null>(null)
  const resetFilters = () => {
    setScope('all')
    setParameterQuery('')
    setEditing(null)
  }
  const params = operation.parameters
  const counts = new Map<string, number>()
  for (const { name } of params) counts.set(name, (counts.get(name) ?? 0) + 1)
  const nameError = (name: string) =>
    !validName.test(name)
      ? 'Use a valid parameter name.'
      : (counts.get(name) ?? 0) > 1
        ? 'Parameter names must be unique.'
        : undefined
  const problems = params.map(
    (v) => !!nameError(v.name) || !!parameterValueError(v, operation.path),
  )
  const visible = params.map(
    (v, i) =>
      i === editing ||
      ((scope === 'all' ||
        scope === v.in ||
        (scope === 'fixed' && v.exposeToMcp === false) ||
        (scope === 'agent' && v.exposeToMcp !== false) ||
        (scope === 'issues' && problems[i])) &&
        [v.name, v.schema.description, v.schema.type, v.in]
          .join(' ')
          .toLowerCase()
          .includes(parameterQuery.trim().toLowerCase())),
  )
  const parameter = (position: number, patch: Partial<RESTOperation['parameters'][number]>) =>
    set({
      parameters: operation.parameters.map((value, i) =>
        i === position ? { ...value, ...patch } : value,
      ),
    })
  return (
    <ServerPanel
      title="Request & tool"
      description={
        onChange
          ? [
              operation.method + ' ' + operation.path,
              operation.name || 'Unnamed tool',
              operation.enabled ? 'Enabled' : 'Disabled',
            ].join(' · ')
          : 'Saved operation definition'
      }
      icon={Wrench}
    >
      <div className="panel-inset">
        <ToolTabs
          label="Operation editor sections"
          active={view}
          select={setView}
          tabs={[
            {
              id: 'tool',
              label: 'General',
              complete: validName.test(operation.name) && operation.path.startsWith('/'),
              error:
                (!!operation.name && !validName.test(operation.name)) ||
                names.filter((n) => n === operation.name).length > 1 ||
                !operation.path.startsWith('/') ||
                /[?#]/.test(operation.path),
            },
            {
              id: 'parameters',
              label: `Parameters (${params.length})`,
              complete: params.length > 0,
              error: problems.some(Boolean) || !!errors.parameters,
            },
            {
              id: 'body',
              label: 'Request body',
              complete: operation.bodySchema !== undefined,
              error:
                !!errors.bodySchema ||
                (operation.method === 'GET' && operation.bodySchema !== undefined),
            },
            {
              id: 'response',
              label: 'Response',
              complete: textResponse || operation.responseSchema !== undefined,
              error:
                !!errors.statuses ||
                !!errors.responseSchema ||
                invalidSections.includes('Response'),
            },
            ...(mockMode
              ? [
                  {
                    id: 'mock',
                    label: 'Mock responses',
                    error: !!errors.mock,
                    complete: !!operation.mockRules?.length,
                  },
                ]
              : []),
            {
              id: 'advanced',
              label: 'Advanced',
              error: !!(
                errors.headers ||
                errors.parameters ||
                errors.bodySchema ||
                errors.responseSchema
              ),
            },
            { id: 'preview', label: 'MCP preview' },
          ]}
        >
          {invalid && (
            <p role="status" className="panel-inset py-2 text-sm text-amber-700">
              Check {invalidSections.join(', ')} before applying this operation.
            </p>
          )}
          <div hidden={view !== 'preview'} className="panel-body">
            <RESTToolPreview operation={operation} invalid={invalid} />
          </div>
          <fieldset
            hidden={view === 'preview'}
            disabled={!onChange}
            className="py-4 layout-stack min-w-0"
          >
            <div hidden={view !== 'tool'} className="layout-stack">
              <div className="grid gap-3 sm:grid-cols-[7rem_minmax(0,1fr)]">
                <FormField name={field('method')} label="HTTP method">
                  <Select
                    className={input}
                    value={operation.method}
                    onChange={(event) =>
                      set({
                        method: event.target.value as RESTOperation['method'],
                        readOnly: false,
                      })
                    }
                  >
                    {['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((method) => (
                      <option key={method}>{method}</option>
                    ))}
                  </Select>
                </FormField>
                <FormField
                  name={field('path')}
                  label="Operation path"
                  error={
                    !operation.path.startsWith('/') || /[?#]/.test(operation.path)
                      ? 'Use a path starting with / and put query parameters in Parameters.'
                      : undefined
                  }
                  required
                  hint="Use {id} for path parameters. Configure query parameters in Parameters; do not append ? to the path."
                >
                  <input
                    className={input}
                    disabled={!!errors.parameters}
                    value={operation.path}
                    placeholder="/customers/{id}"
                    onChange={(event) =>
                      set({
                        path: event.target.value,
                        parameters: pathParameters(event.target.value, operation.parameters),
                      })
                    }
                  />
                </FormField>
              </div>
              {operation.parameters.some((p) => p.in === 'path') && (
                <div className="flex flex-wrap gap-2 items-center">
                  <span>Path parameters</span>
                  {operation.parameters.map(
                    (p, i) =>
                      p.in === 'path' && (
                        <button
                          key={p.name}
                          className={btn}
                          aria-label={`Edit path parameter ${p.name}`}
                          onClick={() => {
                            flushSync(() => {
                              resetFilters()
                              setView('parameters')
                            })
                            const row = document.getElementById(
                              field('row.' + i),
                            ) as HTMLDetailsElement | null
                            if (row) {
                              row.open = true
                              row.querySelector('summary')?.focus()
                            }
                          }}
                        >
                          {'{' + p.name + '}'}
                        </button>
                      ),
                  )}
                </div>
              )}
              <FormField
                name={field('name')}
                label="Tool name"
                required
                error={
                  !validName.test(operation.name)
                    ? 'Use 1–128 letters, numbers, dots, underscores or hyphens.'
                    : names.filter((name) => name === operation.name).length > 1
                      ? 'Choose a unique tool name.'
                      : undefined
                }
              >
                <input
                  className={input}
                  value={operation.name}
                  placeholder="get_customer"
                  onChange={(event) => set({ name: event.target.value })}
                />
              </FormField>
              {!!operation.headerNames?.length && (
                <p className="text-xs text-ink-muted">
                  Stored operation headers follow the saved tool name. Renaming this tool requires
                  entering its header values again.
                </p>
              )}
              {!operation.name && operation.path !== '/' && (
                <button
                  type="button"
                  className={btn}
                  onClick={() =>
                    set({
                      name: (
                        operation.method +
                        '_' +
                        operation.path.replace(/[^A-Za-z0-9]+/g, '_').replace(/^_|_$/g, '')
                      )
                        .toLowerCase()
                        .slice(0, 128),
                    })
                  }
                >
                  Suggest tool name
                </button>
              )}
              <FormField
                name={field('description')}
                label="Tool description"
                hint="Explain when to use this tool and what it returns."
              >
                <textarea
                  className={input}
                  rows={3}
                  maxLength={20000}
                  value={operation.description}
                  placeholder="Retrieve a customer by their known customer ID."
                  onChange={(event) => set({ description: event.target.value })}
                />
              </FormField>
              <div className="flex flex-wrap gap-4">
                <Switch
                  label="Include in tool catalog"
                  checked={operation.enabled}
                  onChange={(event) => set({ enabled: event.target.checked })}
                />
                <Switch
                  label="Read-only operation"
                  disabled={operation.method !== 'GET'}
                  checked={operation.readOnly}
                  onChange={(event) => set({ readOnly: event.target.checked })}
                />
                <p className="text-xs text-ink-muted">
                  Sets the default for read-only filters. Composite dependencies require this
                  setting and an effective read-only classification. Invocation security can
                  override the default.
                </p>
              </div>
            </div>
            <section
              hidden={view !== 'parameters'}
              aria-label="Request parameters"
              className="layout-stack border-t border-line pt-4"
            >
              <div>
                <h3 className="text-sm font-semibold">Parameters</h3>
                <p className="mt-1 text-xs text-ink-muted">
                  Path values come from the URL above. Add query parameters for filters and options.
                </p>
              </div>
              {errors.parameters && (
                <p className="text-xs text-amber-800">
                  Correct the advanced parameter JSON to continue editing parameter rows.
                </p>
              )}
              <fieldset disabled={!!errors.parameters} className="layout-stack min-w-0">
                {!operation.parameters.length && (
                  <p className="text-xs text-ink-muted">
                    This request has no path or query parameters.
                  </p>
                )}
                <div className="flex flex-wrap items-center gap-2">
                  <SearchField
                    className="flex-1 basis-52"
                    label="Find parameters"
                    placeholder="Name, type or description"
                    value={parameterQuery}
                    onChange={(v) => {
                      setParameterQuery(v)
                      setEditing(null)
                    }}
                  />
                  <div className="min-w-0 w-44">
                    <Select
                      className={input}
                      aria-label="Filter parameters"
                      value={scope}
                      onChange={(e) => {
                        setScope(e.target.value)
                        setEditing(null)
                      }}
                    >
                      {Object.entries({
                        all: 'All parameters',
                        path: 'Path',
                        query: 'Query',
                        agent: 'Exposed to MCP',
                        fixed: 'Fixed by upstream',
                        issues: 'Needs attention',
                      }).map(([key, label]) => (
                        <option key={key} value={key}>
                          {label}
                        </option>
                      ))}
                    </Select>
                  </div>{' '}
                  {onChange && (
                    <button
                      className={`${btn} self-start`}
                      disabled={operation.parameters.length >= 100}
                      onClick={() => {
                        flushSync(() => {
                          resetFilters()
                          set({
                            parameters: [
                              ...operation.parameters,
                              {
                                name: '',
                                in: 'query',
                                required: false,
                                schema: { type: 'string' },
                              },
                            ],
                          })
                        })
                        const row = document.getElementById(
                          field('row.' + operation.parameters.length),
                        ) as HTMLDetailsElement | null
                        if (row) {
                          row.open = true
                          row.querySelector('input')?.focus()
                        }
                      }}
                    >
                      Add query parameter
                    </button>
                  )}
                </div>
                {!!params.length && (
                  <div
                    role="status"
                    className="flex flex-wrap items-center gap-2 text-xs text-ink-muted"
                  >
                    {visible.some(Boolean)
                      ? visible.filter(Boolean).length + ' of ' + params.length + ' shown'
                      : 'No matching parameters'}{' '}
                    · {params.filter((v) => v.in === 'path').length} path ·{' '}
                    {params.filter((v) => v.in === 'query').length} query ·{' '}
                    {params.filter((v) => v.exposeToMcp === false).length} fixed
                    {problems.some(Boolean) &&
                      ' · ' + problems.filter(Boolean).length + ' need attention'}
                    {(scope !== 'all' || parameterQuery) && (
                      <button type="button" className={btn} onClick={resetFilters}>
                        Clear filters
                      </button>
                    )}
                  </div>
                )}
                {operation.parameters.map((value, position) => (
                  <details
                    open={operation.parameters.length <= 2}
                    id={field('row.' + position)}
                    key={position}
                    hidden={!visible[position]}
                    onChangeCapture={() => setEditing(position)}
                    role="group"
                    aria-label={`Parameter ${position + 1}`}
                    className="surface-inset p-3 layout-stack"
                  >
                    <summary className="cursor-pointer [overflow-wrap:anywhere]">
                      <strong>{value.name || 'New parameter'}</strong> · {value.in} ·{' '}
                      {String(value.schema.type ?? 'string')} · {parameterBehavior(value)}
                      {value.exposeToMcp !== false ? ' · MCP input' : ''}
                      {problems[position] && (
                        <span className="text-amber-800"> · Needs attention</span>
                      )}
                      {value.pathMode === 'relative' ? ' · Relative path' : ''}
                    </summary>
                    <div className="grid gap-3 sm:grid-cols-2">
                      <FormField
                        name={field(`parameters.${position}.name`)}
                        label="Name"
                        hint={
                          value.in === 'path'
                            ? 'Path · edit the name in the URL.'
                            : 'Query parameter'
                        }
                        error={nameError(value.name)}
                      >
                        <input
                          aria-label={`Parameter ${position + 1} name`}
                          className={input}
                          readOnly={value.in === 'path'}
                          value={value.name}
                          onChange={(event) => parameter(position, { name: event.target.value })}
                        />
                      </FormField>
                      <FormField name={field(`parameters.${position}.schema.type`)} label="Type">
                        <Select
                          aria-label={`Parameter ${position + 1} type`}
                          className={input}
                          value={String(value.schema.type ?? 'string')}
                          onChange={(event) =>
                            parameter(position, {
                              schema: { ...value.schema, type: event.target.value },
                            })
                          }
                        >
                          {['string', 'integer', 'number', 'boolean'].map((type) => (
                            <option key={type}>{type}</option>
                          ))}
                        </Select>
                      </FormField>
                    </div>
                    <FormField
                      name={field(`parameters.${position}.schema.description`)}
                      label="Description"
                    >
                      <input
                        aria-label={`Parameter ${position + 1} description`}
                        className={input}
                        value={String(value.schema.description ?? '')}
                        onChange={(event) =>
                          parameter(position, {
                            schema: { ...value.schema, description: event.target.value },
                          })
                        }
                      />
                    </FormField>
                    <div className="grid items-start gap-3 sm:grid-cols-2">
                      <Switch
                        label="Expose to MCP"
                        aria-label={`Parameter ${position + 1} expose to MCP`}
                        checked={value.exposeToMcp !== false}
                        onChange={(event) =>
                          parameter(position, {
                            exposeToMcp: event.target.checked,
                            ...(!event.target.checked && !hasParameterDefault(value)
                              ? { defaultValue: initialParameterDefault(value) }
                              : {}),
                          })
                        }
                      />
                      {(value.pathMode ||
                        (value.in === 'path' &&
                          value.schema.type === 'string' &&
                          operation.path.endsWith('/{' + value.name + '}'))) && (
                        <FormField
                          name={field(`parameters.${position}.pathMode`)}
                          label={`Path mode for ${value.name}`}
                          hint="Use a relative path for values such as README.md or src/main."
                        >
                          <Select
                            className={input}
                            value={value.pathMode ?? 'segment'}
                            onChange={(event) =>
                              parameter(position, {
                                pathMode:
                                  event.target.value === 'relative' ? 'relative' : undefined,
                              })
                            }
                          >
                            <option value="segment">Single segment</option>
                            <option value="relative">Relative path</option>
                          </Select>
                        </FormField>
                      )}
                      <Switch
                        label="Required"
                        aria-label={`Parameter ${position + 1} required`}
                        disabled={
                          (value.in === 'path' && !value.pathMode) || hasParameterDefault(value)
                        }
                        checked={
                          !hasParameterDefault(value) &&
                          ((value.in === 'path' && !value.pathMode) || value.required)
                        }
                        onChange={(event) =>
                          parameter(position, { required: event.target.checked })
                        }
                      />

                      <Switch
                        label="Use default value"
                        aria-label={`Parameter ${position + 1} use default value`}
                        disabled={value.exposeToMcp === false}
                        checked={hasParameterDefault(value)}
                        onChange={(event) =>
                          parameter(position, {
                            defaultValue: event.target.checked
                              ? initialParameterDefault(value)
                              : undefined,
                          })
                        }
                      />
                    </div>
                    {!hasParameterDefault(value) && (
                      <p className="text-xs text-ink-muted">
                        Turn off MCP exposure to supply a fixed value.
                      </p>
                    )}
                    {hasParameterDefault(value) && (
                      <FormField
                        name={field(`parameters.${position}.defaultValue`)}
                        label={value.exposeToMcp === false ? 'Fixed value' : 'Default value'}
                        error={parameterValueError(value, operation.path)}
                        hint={
                          value.exposeToMcp === false
                            ? 'Always sent to REST. Hidden from MCP; callers cannot override it.'
                            : 'Used only when the argument is absent. Explicit false, zero and empty strings are preserved.'
                        }
                      >
                        {value.schema.type === 'boolean' ? (
                          <Select
                            aria-label={`Parameter ${position + 1} ${value.exposeToMcp === false ? 'fixed' : 'default'} value`}
                            className={input}
                            value={String(value.defaultValue)}
                            onChange={(event) =>
                              parameter(position, { defaultValue: event.target.value === 'true' })
                            }
                          >
                            <option value="false">false</option>
                            <option value="true">true</option>
                          </Select>
                        ) : (
                          <ParameterDefaultInput
                            aria-label={`Parameter ${position + 1} ${value.exposeToMcp === false ? 'fixed' : 'default'} value`}
                            className={input}
                            configured={value.defaultValue}
                            valueType={value.schema.type}
                            onChange={(event) =>
                              parameter(position, {
                                defaultValue: parseParameterDefault(
                                  event.target.value,
                                  value.schema.type,
                                ),
                              })
                            }
                          />
                        )}
                      </FormField>
                    )}
                    {!hasParameterDefault(value) && parameterValueError(value, operation.path) && (
                      <p role="alert" className="text-xs text-red-700">
                        {parameterValueError(value, operation.path)}
                      </p>
                    )}
                    {Object.keys(value.schema).some(
                      (key) => !['type', 'description'].includes(key),
                    ) && (
                      <details>
                        <summary className="cursor-pointer text-xs">
                          Imported schema constraints (preserved)
                        </summary>
                        <pre className="mt-2 whitespace-pre-wrap break-all text-xs">
                          {json(value.schema)}
                        </pre>
                      </details>
                    )}
                    {value.in === 'query' && onChange && (
                      <button
                        className={btn}
                        onClick={() => {
                          setEditing(null)
                          set({ parameters: operation.parameters.filter((_, i) => i !== position) })
                        }}
                      >
                        Remove parameter {position + 1}
                      </button>
                    )}
                  </details>
                ))}
              </fieldset>
            </section>
            <div hidden={view !== 'body'} className="layout-stack">
              {operation.method === 'GET' && (
                <p className="text-sm text-ink-muted">
                  GET requests use path and query parameters.{' '}
                  {operation.bodySchema !== undefined && (
                    <button
                      type="button"
                      className={btn}
                      onClick={() => {
                        setBody('')
                        parse('bodySchema', '')
                      }}
                    >
                      Remove request body
                    </button>
                  )}
                </p>
              )}
              {operation.method !== 'GET' && (
                <SchemaEditor
                  label="Request body"
                  value={operation.bodySchema}
                  disabled={!!errors.bodySchema}
                  onChange={(schema) => {
                    setBody(json(schema))
                    set({ bodySchema: schema })
                  }}
                />
              )}
              {schemaObject(operation.bodySchema).type === 'array' && (
                <FormField
                  name={field('bodyArgumentName')}
                  label="Array argument name"
                  hint="The value of this argument becomes the complete JSON request body. Defaults to body."
                >
                  <input
                    className={input}
                    placeholder="body"
                    value={operation.bodyArgumentName ?? ''}
                    onChange={(event) => set({ bodyArgumentName: event.target.value || undefined })}
                  />
                </FormField>
              )}
            </div>
            <div hidden={view !== 'response'} className="layout-stack">
              <FormField
                name={field('responseFormat')}
                label="Response format"
                hint="Plain text requests text/plain and returns UTF-8 text in result."
              >
                <Select
                  className={input}
                  value={operation.responseFormat ?? 'json'}
                  onChange={async (event) => {
                    const responseFormat = event.target.value as RESTOperation['responseFormat']
                    if (responseFormat !== 'text' || !hasResponseRules) {
                      set({ responseFormat })
                      return
                    }
                    const count =
                      (operation.responseFields?.length ?? 0) +
                      (operation.responseFieldPaths?.length ?? 0)
                    if (
                      !(await confirm({
                        title: 'Switch to plain text?',
                        description: `Remove the JSON response schema and ${count} selected response fields from this operation draft? Request settings are preserved.`,
                        confirmLabel: 'Switch to plain text',
                        tone: 'warning',
                      }))
                    )
                      return
                    setResponse('')
                    setErrors((previous) => ({ ...previous, responseSchema: '' }))
                    set({
                      responseFormat,
                      responseSchema: undefined,
                      responseFields: undefined,
                      responseFieldPaths: undefined,
                    })
                  }}
                >
                  <option value="json">JSON</option>
                  <option value="text">Plain text</option>
                </Select>
              </FormField>
              {!textResponse && (
                <SchemaEditor
                  label="Response"
                  responseFields={operation.responseFields ?? []}
                  responseFieldPaths={operation.responseFieldPaths}
                  onFieldsChange={(responseFields, responseSchema, responseFieldPaths) => {
                    setResponse(json(responseSchema))
                    set({ responseFields, responseSchema, responseFieldPaths })
                  }}
                  value={operation.responseSchema}
                  disabled={!!errors.responseSchema}
                  onChange={(schema) => {
                    setResponse(json(schema))
                    set({ responseSchema: schema })
                  }}
                />
              )}
              <FormField
                name={field('successStatuses')}
                label="Success statuses"
                error={errors.statuses}
                hint="Comma-separated 2xx codes. Empty accepts all 2xx responses."
              >
                <input
                  className={input}
                  value={statuses}
                  onChange={(event) => {
                    const text = event.target.value
                    setStatuses(text)
                    const codes = text
                      .split(/[\s,]+/)
                      .filter(Boolean)
                      .map(Number)
                    const error = codes.some(
                      (code) => !Number.isInteger(code) || code < 200 || code > 299,
                    )
                      ? 'Use HTTP status codes from 200 to 299.'
                      : ''
                    setErrors((previous) => ({ ...previous, statuses: error }))
                    if (!error) set({ successStatuses: codes })
                  }}
                />
              </FormField>
            </div>
            {mockMode && (
              <div hidden={view !== 'mock'}>
                <MockRulesEditor
                  bodySchema={operation.bodySchema}
                  rules={operation.mockRules}
                  onChange={(mockRules) => set({ mockRules })}
                  onInvalidChange={mockInvalid}
                />
              </div>
            )}
            <details hidden={view !== 'advanced'} open className="border-t border-line pt-4">
              <summary className="cursor-pointer text-sm font-semibold">
                Advanced · body, response & headers
              </summary>
              <div className="mt-4 layout-stack">
                <FormField
                  name={field('parameters')}
                  label="Request parameters (JSON)"
                  error={errors.parameters}
                  hint="Optional advanced editing of enums, patterns and other schema constraints. Changes also update the visual rows."
                >
                  <textarea
                    className={`${input} font-mono text-xs`}
                    rows={5}
                    value={parametersJSON}
                    onChange={(event) => {
                      const text = event.target.value
                      setParametersJSON(text)
                      try {
                        const parsed: unknown = JSON.parse(text)
                        if (
                          !Array.isArray(parsed) ||
                          parsed.some((item) => {
                            const value = schemaObject(item),
                              schema = schemaObject(value.schema)
                            return (
                              typeof value.name !== 'string' ||
                              !['path', 'query'].includes(String(value.in)) ||
                              typeof value.required !== 'boolean' ||
                              !['string', 'integer', 'number', 'boolean'].includes(
                                String(schema.type),
                              )
                            )
                          })
                        )
                          throw Error(
                            'Use an array of parameters with name, in (path/query), required and a scalar schema type.',
                          )
                        onChange?.({ ...operation, parameters: parsed })
                        setErrors((previous) => ({ ...previous, parameters: '' }))
                      } catch (error) {
                        setErrors((previous) => ({
                          ...previous,
                          parameters:
                            error instanceof SyntaxError
                              ? 'Invalid parameter JSON.'
                              : (error as Error).message,
                        }))
                      }
                    }}
                  />
                </FormField>
                {(operation.method !== 'GET' || !!body) && (
                  <FormField
                    name={field('bodySchema')}
                    label="Request body schema"
                    error={errors.bodySchema}
                    hint={
                      operation.method === 'GET'
                        ? 'GET requests cannot have a body. Clear any existing body before saving.'
                        : 'Object properties become top-level tool arguments. A root array uses one named argument.'
                    }
                  >
                    <textarea
                      className={`${input} font-mono text-xs`}
                      rows={5}
                      value={body}
                      onChange={(event) => {
                        setBody(event.target.value)
                        parse('bodySchema', event.target.value)
                      }}
                    />
                  </FormField>
                )}
                {!textResponse && (
                  <FormField
                    name={field('responseSchema')}
                    label="Response schema"
                    error={errors.responseSchema}
                    hint="Optional inline JSON Schema. Existing complex schemas are preserved."
                  >
                    <textarea
                      className={`${input} font-mono text-xs`}
                      rows={5}
                      value={response}
                      onChange={(event) => {
                        setResponse(event.target.value)
                        parse('responseSchema', event.target.value)
                      }}
                    />
                  </FormField>
                )}
                <FormField
                  name={field('headers')}
                  label="Operation headers (JSON)"
                  error={errors.headers}
                  hint={`Write-only. Blank keeps stored values; {} clears them. Stored names: ${(operation.headerNames ?? []).join(', ') || 'none'}.`}
                >
                  <textarea
                    className={`${input} font-mono text-xs`}
                    rows={3}
                    value={headers}
                    onChange={(event) => {
                      setHeaders(event.target.value)
                      parse('headers', event.target.value)
                    }}
                  />
                </FormField>
              </div>
            </details>
          </fieldset>
        </ToolTabs>
      </div>
    </ServerPanel>
  )
}

// Retain editable numeric text (for example "1." or "-0.") while publishing
// typed values to the draft. Synchronize when advanced editing changes it.
function ParameterDefaultInput({
  configured,
  valueType,
  ...props
}: InputHTMLAttributes<HTMLInputElement> & { configured: unknown; valueType: unknown }) {
  const [draft, setDraft] = useState({ configured, valueType, text: String(configured) })
  if (!Object.is(draft.configured, configured) || draft.valueType !== valueType) {
    setDraft({
      configured,
      valueType,
      text:
        parseParameterDefault(draft.text, valueType) === configured
          ? draft.text
          : String(configured),
    })
  }
  return (
    <input
      {...props}
      value={draft.text}
      onChange={(event) => {
        setDraft({
          configured: parseParameterDefault(event.target.value, valueType),
          valueType,
          text: event.target.value,
        })
        props.onChange?.(event)
      }}
    />
  )
}
