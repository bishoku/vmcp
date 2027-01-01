import { FormContext, useFormValidation } from '../form-validation'
import { encodeOperations, readOperations } from './rest-definition-file'
import { api, type RESTConfig } from '../api'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { schemaCheckFixture } from '../../test-fixtures/schema-checks'
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { useState } from 'react'
import { render } from '../test-utils'
import { upstream } from './fixtures'
import RESTUpstreamEditor, { RESTConnectionSettings } from './RESTUpstreamEditor'
import { emptyREST } from './rest-config'
import { RoleContext } from '../interaction'
import orderFixture from './testdata/order-mapping.json'

beforeEach(() => {
  vi.spyOn(api, 'validateRESTSchemas').mockImplementation(async (checks) =>
    schemaCheckFixture(checks),
  )
})

HTMLDialogElement.prototype.showModal = function () {
  this.setAttribute('open', '')
}
HTMLDialogElement.prototype.close = function () {
  this.removeAttribute('open')
}
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})
const config: RESTConfig = {
  ...emptyREST(),
  auth: { type: 'basic', username: 'service', hasPassword: true },
  operations: [
    {
      name: 'lookup',
      description: 'Look up an order',
      enabled: true,
      method: 'GET',
      path: '/orders',
      parameters: [],
      readOnly: true,
      headerNames: ['X-Key'],
    },
  ],
}
function Draft({ saved = false }: { saved?: boolean }) {
  const [value, setValue] = useState(config)
  return (
    <>
      <RESTConnectionSettings value={value} onChange={setValue} />
      <RESTUpstreamEditor
        value={value}
        onChange={setValue}
        upstream={saved ? { ...upstream, kind: 'rest', rest: config } : null}
      />
      <output data-testid="rest-draft">{JSON.stringify(value)}</output>
    </>
  )
}
const operation = () => screen.getByRole('dialog', { name: /^(Edit|Create) REST operation$/ })
function edit() {
  fireEvent.click(screen.getByRole('button', { name: 'Edit operation lookup' }))
  return within(operation())
}
async function apply() {
  fireEvent.click(
    within(operation()).getByRole('button', { name: 'Apply operation to upstream draft' }),
  )
  await waitFor(() =>
    expect(screen.queryByRole('dialog', { name: /^(Edit|Create) REST operation$/ })).toBeNull(),
  )
}
test('typing in the operation dialog keeps the parent save block stable', async () => {
  const blocked = vi.fn()
  render(
    <RESTUpstreamEditor
      value={config}
      upstream={null}
      onChange={vi.fn()}
      onInvalidChange={blocked}
    />,
  )
  const editor = edit()
  expect(blocked).toHaveBeenLastCalledWith(true)
  blocked.mockClear()
  const name = editor.getByLabelText('Tool name')
  fireEvent.change(name, { target: { value: 'find' } })
  fireEvent.change(name, { target: { value: 'find_order' } })
  expect(blocked).not.toHaveBeenCalled()
  await apply()
  expect(blocked).toHaveBeenLastCalledWith(false)
})
test('operation edits are staged in modal; apply and cancel preserve credential handling', async () => {
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  const save = vi.spyOn(api, 'patchUpstream')
  render(<Draft />)
  expect(screen.queryByLabelText('Tool name')).toBeNull()
  const editor = edit()
  fireEvent.change(editor.getByLabelText('Tool name'), { target: { value: 'find_order' } })
  expect(JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].name).toBe(
    'lookup',
  )
  fireEvent.click(editor.getByRole('button', { name: 'Cancel operation changes' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  fireEvent.change(edit().getByLabelText('Tool name'), { target: { value: 'find_order' } })
  await apply()
  expect(JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].name).toBe(
    'find_order',
  )
  expect(save).not.toHaveBeenCalled()
  expect(screen.getByLabelText('Password')).toHaveProperty('value', '')
})
test('nested order schema applies atomically through schema and operation drafts', async () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.change(editor.getByLabelText('HTTP method'), { target: { value: 'POST' } })
  fireEvent.click(editor.getByRole('tab', { name: 'Request body' }))
  fireEvent.click(editor.getByRole('button', { name: 'Edit request body schema' }))
  const schema = within(screen.getByRole('dialog', { name: 'Request body schema' }))
  fireEvent.change(schema.getByLabelText('Request body example JSON'), {
    target: { value: JSON.stringify(orderFixture.body) },
  })
  fireEvent.click(schema.getByRole('button', { name: 'Generate request body schema' }))
  await schema.findByRole('button', { name: 'Expand all fields' })
  fireEvent.click(schema.getByRole('button', { name: 'Apply schema' }))
  await waitFor(() =>
    expect(screen.queryByRole('dialog', { name: 'Request body schema' })).toBeNull(),
  )
  await apply()
  const op = JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0]
  expect(op.bodySchema).toEqual(orderFixture.bodySchema)
})
test('parameter editing preserves constraints and updates the local MCP preview', async () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.change(editor.getByLabelText('Operation path'), { target: { value: '/orders/{id}' } })
  fireEvent.click(editor.getByRole('tab', { name: 'Parameters (1)' }))
  fireEvent.change(editor.getByLabelText('Parameter 1 type'), { target: { value: 'integer' } })
  fireEvent.click(editor.getByRole('button', { name: 'Add query parameter' }))
  fireEvent.change(editor.getByLabelText('Parameter 2 name'), { target: { value: 'expanded' } })
  expect(
    JSON.parse(editor.getByLabelText('MCP tool definition').textContent!).inputSchema.properties.id,
  ).toEqual({ type: 'integer' })
  await apply()
  expect(
    JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].parameters,
  ).toHaveLength(2)
})
test('invalid advanced schema blocks Apply without changing the upstream draft', () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.click(editor.getByRole('tab', { name: 'Advanced' }))
  fireEvent.change(editor.getByLabelText('Response schema'), { target: { value: '{' } })
  expect(editor.getByRole('button', { name: 'Apply operation to upstream draft' })).toHaveProperty(
    'disabled',
    true,
  )
  expect(
    JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].responseSchema,
  ).toBeUndefined()
})
test('import opens a modal, shows blocked reasons and appends selected tools without saving', async () => {
  vi.spyOn(api, 'importREST').mockResolvedValue({
    title: 'Orders',
    version: '3.1',
    servers: [],
    warnings: [],
    operations: [
      {
        id: 'GET /new',
        method: 'GET',
        path: '/new',
        summary: 'New',
        tags: [],
        warnings: [],
        errors: [],
        operation: { ...config.operations[0], name: 'new_lookup', path: '/new' },
      },
    ],
  })
  const save = vi.spyOn(api, 'patchUpstream')
  render(<Draft />)
  fireEvent.click(screen.getByRole('button', { name: 'Import / export' }))
  fireEvent.click(screen.getByRole('button', { name: 'Import OpenAPI / Swagger' }))
  const dialog = within(screen.getByRole('dialog', { name: 'Import OpenAPI / Swagger' }))
  fireEvent.change(dialog.getByLabelText('OpenAPI / Swagger definition'), {
    target: { value: 'definition' },
  })
  fireEvent.click(dialog.getByRole('button', { name: 'Analyze definition' }))
  fireEvent.click(await dialog.findByRole('checkbox', { name: 'GET /new' }))
  fireEvent.click(dialog.getByRole('button', { name: 'Add 1 to draft' }))
  expect(screen.getByRole('button', { name: 'Edit operation new_lookup' })).toBeTruthy()
  expect(save).not.toHaveBeenCalled()
})
test('response schema and projection are applied together', async () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.click(editor.getByRole('tab', { name: 'Response' }))
  fireEvent.click(editor.getByRole('button', { name: 'Edit response schema' }))
  const schema = within(screen.getByRole('dialog', { name: 'Response schema' }))
  fireEvent.change(schema.getByLabelText('Response example JSON'), {
    target: { value: '{"id":1,"secret":"hidden"}' },
  })
  fireEvent.click(schema.getByRole('button', { name: 'Generate response schema' }))
  await schema.findByRole('button', { name: 'Expand all fields' })
  fireEvent.click(schema.getByRole('button', { name: 'Returned fields' }))
  await schema.findByRole('button', { name: 'Selected fields only' })
  fireEvent.click(schema.getByRole('button', { name: 'Selected fields only' }))
  fireEvent.click(schema.getByLabelText('Return field secret'))
  fireEvent.click(schema.getByRole('button', { name: 'Apply schema' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Response schema' })).toBeNull())
  await apply()
  const op = JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0]
  expect(op.responseFields).toEqual(['id'])
  expect(op.responseSchema.properties.secret).toEqual({ type: 'string' })
})
test('saved preview is explicit and execution requires confirmation', async () => {
  const request = vi
    .spyOn(api, 'restOperation')
    .mockResolvedValue({ method: 'GET', url: 'https://example.com/orders', headers: {} })
  vi.spyOn(window, 'confirm').mockReturnValue(false)
  render(<Draft saved />)
  fireEvent.click(screen.getByRole('button', { name: 'Details lookup' }))
  fireEvent.click(screen.getByRole('tab', { name: 'Preview & test' }))
  expect(request).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Preview request' }))
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(upstream.slug, 'preview', 'lookup', {}, upstream.version),
  )
  fireEvent.click(screen.getByRole('button', { name: 'Execute test request' }))
  await waitFor(() => expect(window.confirm).toHaveBeenCalled())
  expect(request).toHaveBeenCalledTimes(1)
})
test('saved test response generates a staged schema without the MCP envelope', async () => {
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  vi.spyOn(api, 'restOperation')
    .mockResolvedValueOnce({ method: 'GET', headers: {} })
    .mockResolvedValue({
      structuredContent: { result: { origin: '127.0.0.1' } },
      content: [],
    })
  render(<Draft saved />)
  fireEvent.click(screen.getByRole('button', { name: 'Details lookup' }))
  fireEvent.click(screen.getByRole('tab', { name: 'Preview & test' }))
  fireEvent.click(screen.getByRole('button', { name: 'Preview request' }))
  await screen.findByText('Request preview')
  fireEvent.click(screen.getByRole('button', { name: 'Execute test request' }))
  fireEvent.click(await screen.findByRole('button', { name: 'Use test response as schema' }))
  expect(
    JSON.parse(within(operation()).getByLabelText('MCP tool definition').textContent!).outputSchema
      .properties.result.properties.origin,
  ).toEqual({ type: 'string' })
  expect(
    JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].responseSchema,
  ).toBeUndefined()
  await apply()
})
test('viewers cannot execute administrative REST tests', () => {
  render(
    <RoleContext.Provider value="viewer">
      <RESTUpstreamEditor
        value={config}
        upstream={{ ...upstream, kind: 'rest', rest: { ...config, requireIdentity: true } }}
      />
    </RoleContext.Provider>,
  )
  fireEvent.click(screen.getByRole('button', { name: 'Details lookup' }))
  fireEvent.click(screen.getByRole('tab', { name: 'Preview & test' }))
  expect(screen.getByRole('button', { name: 'Execute test request' })).toHaveProperty(
    'disabled',
    true,
  )
  expect(screen.getByRole('button', { name: 'Preview request' })).toHaveProperty('disabled', true)
})
test('combined request schema size is checked before the upstream draft is changed', async () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.click(editor.getByRole('tab', { name: 'Advanced' }))
  fireEvent.change(editor.getByLabelText('Request parameters (JSON)'), {
    target: {
      value: JSON.stringify(
        ['first', 'second'].map((name) => ({
          name,
          in: 'query',
          required: false,
          schema: { type: 'string', description: 'x'.repeat(33000) },
        })),
      ),
    },
  })
  fireEvent.click(editor.getByRole('button', { name: 'Apply operation to upstream draft' }))
  await editor.findByText(
    'Combined request: Schema exceeds 64 KiB. Remove unused fields or split this operation.',
  )
  expect(
    JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].parameters,
  ).toEqual([])
})

test('fixed query parameters are omitted from MCP and optional defaults survive modal Apply', async () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.click(editor.getByRole('tab', { name: 'Parameters (0)' }))
  fireEvent.click(editor.getByRole('button', { name: 'Add query parameter' }))
  fireEvent.change(editor.getByLabelText('Parameter 1 name'), { target: { value: 'type' } })
  fireEvent.change(editor.getByLabelText('Parameter 1 type'), { target: { value: 'integer' } })
  fireEvent.click(editor.getByLabelText('Parameter 1 expose to MCP'))
  fireEvent.change(editor.getByLabelText('Parameter 1 fixed value'), { target: { value: '1' } })
  expect(
    JSON.parse(editor.getByLabelText('MCP tool definition').textContent!).inputSchema.properties,
  ).not.toHaveProperty('type')
  fireEvent.click(editor.getByRole('button', { name: 'Add query parameter' }))
  fireEvent.change(editor.getByLabelText('Parameter 2 name'), { target: { value: 'content' } })
  fireEvent.click(editor.getByLabelText('Parameter 2 use default value'))
  fireEvent.change(editor.getByLabelText('Parameter 2 default value'), { target: { value: 'all' } })
  expect(
    JSON.parse(editor.getByLabelText('MCP tool definition').textContent!).inputSchema.properties
      .content,
  ).toEqual({ type: 'string', default: 'all' })
  await apply()
  const parameters = JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0]
    .parameters
  expect(parameters[0]).toMatchObject({ exposeToMcp: false, defaultValue: 1 })
  expect(parameters[1]).toMatchObject({ defaultValue: 'all' })
})
test('numeric default editing retains decimal keystrokes and rejects invalid text', async () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.click(editor.getByRole('tab', { name: 'Parameters (0)' }))
  fireEvent.click(editor.getByRole('button', { name: 'Add query parameter' }))
  fireEvent.change(editor.getByLabelText('Parameter 1 name'), { target: { value: 'amount' } })
  fireEvent.change(editor.getByLabelText('Parameter 1 type'), { target: { value: 'number' } })
  fireEvent.click(editor.getByLabelText('Parameter 1 use default value'))
  const input = editor.getByLabelText('Parameter 1 default value')
  fireEvent.change(input, { target: { value: '1.' } })
  expect(input).toHaveProperty('value', '1.')
  fireEvent.change(input, { target: { value: '1.5' } })
  expect(input).toHaveProperty('value', '1.5')
  fireEvent.change(input, { target: { value: '-' } })
  expect(editor.getByRole('button', { name: 'Apply operation to upstream draft' })).toHaveProperty(
    'disabled',
    true,
  )
  fireEvent.change(input, { target: { value: '-0.5' } })
  await apply()
  expect(
    JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].parameters[0]
      .defaultValue,
  ).toBe(-0.5)
})

test('operation files update matches, add new tools and retain local credentials on repeat import', async () => {
  render(<Draft />)
  const operations = [
    { ...config.operations[0], description: 'Revised', headers: { 'X-Key': 'source-secret' } },
    {
      ...config.operations[0],
      name: 'list_orders',
      path: '/orders/all',
      responseSchema: { allOf: [{ type: 'object', properties: { id: { type: 'integer' } } }] },
      responseFieldPaths: [['id']],
    },
  ]
  const upload = () =>
    fireEvent.change(screen.getByLabelText('Import operations file'), {
      target: {
        files: [
          {
            size: 512,
            text: async () => JSON.stringify({ format: 'vmcp.rest-operations.v1', operations }),
          },
        ],
      },
    })
  upload()
  expect(await screen.findByRole('button', { name: 'Apply to upstream draft' })).toHaveProperty(
    'disabled',
    true,
  )
  fireEvent.click(screen.getByRole('button', { name: 'Select new (1)' }))
  expect(screen.getByLabelText('Update lookup')).toHaveProperty('checked', false)
  fireEvent.click(screen.getByLabelText('Update lookup'))
  fireEvent.click(await screen.findByRole('button', { name: 'Apply to upstream draft' }))
  const value = JSON.parse(screen.getByTestId('rest-draft').textContent!)
  expect(value.auth).toEqual(config.auth)
  expect(value.operations[0]).toEqual({ ...config.operations[0], description: 'Revised' })
  expect(value.operations[1].responseFieldPaths).toEqual([['id']])
  expect(value.operations[1].headerNames).toBeUndefined()
  upload()
  expect(await screen.findByRole('button', { name: 'Apply to upstream draft' })).toHaveProperty(
    'disabled',
    true,
  )
})

test('incomplete candidates can be repaired before selection', async () => {
  vi.spyOn(api, 'importREST').mockResolvedValue({
    title: 'Orders',
    version: '3.1',
    servers: [],
    warnings: [],
    operations: [
      {
        id: 'GET /pending',
        path: '/pending',
        method: 'GET',
        summary: 'Pending',
        tags: [],
        warnings: [],
        errors: ['Review response'],
        repairDraft: { ...config.operations[0], enabled: false, name: 'pending', path: '/pending' },
      },
    ],
  })
  render(<Draft />)
  fireEvent.click(screen.getByRole('button', { name: 'Import / export' }))
  fireEvent.click(screen.getByRole('button', { name: 'Import OpenAPI / Swagger' }))
  fireEvent.change(screen.getByLabelText('OpenAPI / Swagger definition'), {
    target: { value: 'definition' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Analyze definition' }))
  fireEvent.click(await screen.findByRole('button', { name: 'Repair operation' }))
  fireEvent.change(screen.getByLabelText('Tool name'), { target: { value: 'reviewed' } })
  fireEvent.click(screen.getByRole('button', { name: 'Accept reviewed definition' }))
  fireEvent.click(screen.getByRole('checkbox', { name: 'GET /pending' }))
  fireEvent.click(screen.getByRole('button', { name: 'Add 1 to draft' }))
  expect(screen.getByRole('button', { name: 'Edit operation reviewed' })).toBeTruthy()
})

test('validation failure keeps the operation modal and original draft for retry', async () => {
  const check = vi.spyOn(api, 'validateRESTSchemas').mockRejectedValueOnce(new Error('Offline'))
  render(<Draft />)
  const editor = edit()
  fireEvent.change(editor.getByLabelText('Operation path'), { target: { value: '/orders/{id}' } })
  fireEvent.click(editor.getByRole('button', { name: 'Apply operation to upstream draft' }))
  await editor.findByText(/Retry validation.*Offline/)
  expect(JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].path).toBe(
    '/orders',
  )
  check.mockResolvedValueOnce({ issues: [[]] })
  await apply()
  expect(JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].path).toBe(
    '/orders/{id}',
  )
})

test('optional repository-relative path survives applying and reopening the operation', async () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.change(editor.getByLabelText('Operation path'), { target: { value: '/browse/{path}' } })
  fireEvent.click(editor.getByRole('tab', { name: 'Parameters (1)' }))
  fireEvent.change(editor.getByLabelText('Path mode for path'), { target: { value: 'relative' } })
  fireEvent.click(editor.getByLabelText('Parameter 1 required'))
  const schema = JSON.parse(editor.getByLabelText('MCP tool definition').textContent!).inputSchema
  expect(schema.required).toEqual([])
  expect(schema.properties.path.description).toContain('src/main')
  await apply()
  const reopened = edit()
  fireEvent.click(reopened.getByRole('tab', { name: 'Parameters (1)' }))
  expect(reopened.getByLabelText('Path mode for path')).toHaveProperty('value', 'relative')
  expect(reopened.getByLabelText('Parameter 1 required')).toHaveProperty('checked', false)
})

test('plain text format survives Apply and advertises one string result', async () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.change(editor.getByLabelText('Response format'), { target: { value: 'text' } })
  const definition = JSON.parse(editor.getByLabelText('MCP tool definition').textContent!)
  expect(definition.outputSchema.properties.result).toEqual({ type: 'string' })
  fireEvent.click(editor.getByRole('tab', { name: 'Response' }))
  expect(editor.queryByRole('button', { name: 'Edit response schema' })).toBeNull()
  await apply()
  expect(edit().getByLabelText('Response format')).toHaveProperty('value', 'text')
})

test('creates a POST with a JSON body and a text response and reopens its definition', async () => {
  render(<Draft />)
  fireEvent.click(screen.getByRole('button', { name: 'Add operation' }))
  const editor = within(operation())
  fireEvent.change(editor.getByLabelText('HTTP method'), { target: { value: 'POST' } })
  fireEvent.change(editor.getByLabelText('Operation path'), { target: { value: '/report/{id}' } })
  fireEvent.change(editor.getByLabelText('Tool name'), { target: { value: 'report' } })
  fireEvent.change(editor.getByLabelText('Tool description'), { target: { value: 'Run report' } })
  fireEvent.click(editor.getByRole('button', { name: 'Edit path parameter id' }))
  fireEvent.change(editor.getByLabelText('Parameter 1 description'), {
    target: { value: 'Report ID' },
  })
  fireEvent.click(editor.getByRole('tab', { name: 'Request body' }))
  fireEvent.click(editor.getByRole('button', { name: 'Edit request body schema' }))
  const body = within(screen.getByRole('dialog', { name: 'Request body schema' }))
  fireEvent.change(body.getByLabelText('Request body example JSON'), {
    target: { value: '{"count":1}' },
  })
  fireEvent.click(body.getByRole('button', { name: 'Generate request body schema' }))
  fireEvent.click(await body.findByRole('button', { name: 'Apply schema' }))
  await waitFor(() =>
    expect(screen.queryByRole('dialog', { name: 'Request body schema' })).toBeNull(),
  )
  fireEvent.change(editor.getByLabelText('Response format'), { target: { value: 'text' } })
  await apply()
  fireEvent.click(screen.getByRole('button', { name: 'Edit operation report' }))
  const reopened = within(operation())
  const tool = JSON.parse(reopened.getByLabelText('MCP tool definition').textContent!)
  expect(tool.inputSchema.required).toEqual(['id'])
  expect(tool.inputSchema.properties).toHaveProperty('count')
  expect(tool.outputSchema.properties.result).toEqual({ type: 'string' })
})

test('root array argument is editable and must not shadow a path parameter', async () => {
  render(<Draft />)
  const editor = edit()
  fireEvent.change(editor.getByLabelText('HTTP method'), { target: { value: 'POST' } })
  fireEvent.change(editor.getByLabelText('Operation path'), { target: { value: '/orders/{id}' } })
  fireEvent.click(editor.getByRole('tab', { name: 'Advanced' }))
  fireEvent.change(editor.getByLabelText('Request body schema'), {
    target: { value: '{"type":"array","items":{"type":"integer"}}' },
  })
  fireEvent.click(editor.getByRole('tab', { name: 'Request body' }))
  const field = editor.getByLabelText('Array argument name')
  fireEvent.change(field, { target: { value: 'id' } })
  fireEvent.click(editor.getByRole('button', { name: 'Apply operation to upstream draft' }))
  expect(
    await editor.findByText(/argument "id" conflicts between path and request body/),
  ).toBeTruthy()
  fireEvent.change(field, { target: { value: 'items' } })
  const schema = JSON.parse(editor.getByLabelText('MCP tool definition').textContent!).inputSchema
  expect(schema.required).toEqual(['id', 'items'])
  expect(schema.properties.items).toEqual({ type: 'array', items: { type: 'integer' } })
  await apply()
  expect(
    JSON.parse(screen.getByTestId('rest-draft').textContent!).operations[0].bodyArgumentName,
  ).toBe('items')
})

test('parameter filters keep edits visible and adding clears filters', () => {
  render(<Draft />)
  const editor = edit()
  const add = () => fireEvent.click(editor.getByRole('button', { name: 'Add query parameter' }))
  fireEvent.click(editor.getByRole('tab', { name: 'Parameters (0)' }))
  add()
  const filter = editor.getByLabelText('Filter parameters')
  fireEvent.change(filter, { target: { value: 'issues' } })
  fireEvent.change(editor.getByLabelText('Parameter 1 name'), { target: { value: 'limit' } })
  expect(editor.getByRole('group', { name: 'Parameter 1' })).toBeTruthy()
  fireEvent.change(filter, { target: { value: 'path' } })
  expect(editor.queryByRole('group', { name: 'Parameter 1' })).toBeNull()
  add()
  expect(filter).toHaveProperty('value', 'all')
  expect(editor.getByLabelText('Parameter 1 name')).toHaveProperty('value', 'limit')
  expect(document.activeElement).toBe(editor.getByLabelText('Parameter 2 name'))
})

test('portable imports reject missing response paths before applying', async () => {
  render(<Draft />)
  const operations = [
    {
      ...config.operations[0],
      responseFieldPaths: [['missing']],
      responseSchema: { type: 'object', properties: { id: {} } },
    },
  ]
  fireEvent.change(screen.getByLabelText('Import operations file'), {
    target: {
      files: [
        {
          size: 512,
          text: async () => JSON.stringify({ format: 'vmcp.rest-operations.v1', operations }),
        },
      ],
    },
  })
  expect(await screen.findByRole('button', { name: 'Apply to upstream draft' })).toHaveProperty(
    'disabled',
    true,
  )
  expect(screen.getByText(/no longer declared/)).toBeTruthy()
})

test('portable v1 preserves composed schemas and literal paths across export and reimport', () => {
  const responseSchema = { allOf: [{ type: 'object', properties: { 'a.b': { type: 'integer' } } }] }
  const encoded = encodeOperations([
    { ...config.operations[0], responseSchema, responseFieldPaths: [['a.b']] },
  ])
  const restored = readOperations(encoded)
  expect(restored[0].responseSchema).toEqual(responseSchema)
  expect(restored[0].responseFieldPaths).toEqual([['a.b']])
  expect(encodeOperations(restored)).toBe(encoded)
})

test('typed arguments preserve omitted values, nested arrays and local JSON, and require a fresh preview per execution', async () => {
  const op = {
    ...config.operations[0],
    method: 'POST' as const,
    parameters: [
      {
        name: 'fixed',
        in: 'query' as const,
        required: false,
        exposeToMcp: false,
        defaultValue: 'internal',
        schema: { type: 'string' },
      },
    ],
    bodySchema: {
      type: 'object',
      required: ['items'],
      properties: {
        items: {
          type: 'array',
          minItems: 1,
          items: {
            type: 'object',
            required: ['count'],
            properties: { count: { type: 'integer', minimum: 0 } },
          },
        },
        state: { type: 'string', enum: ['OPEN', 'CLOSED'] },
        flag: { type: 'boolean' },
        note: { type: ['null', 'string'] },
        custom: { anyOf: [{ type: 'number' }, { type: 'string' }] },
      },
    },
  }
  const rest = { ...config, operations: [op] }
  const request = vi
    .spyOn(api, 'restOperation')
    .mockResolvedValue({ method: 'POST', headers: {}, url: 'https://example.com/orders' })
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  render(<RESTUpstreamEditor upstream={{ ...upstream, kind: 'rest', rest }} value={rest} />)
  fireEvent.click(screen.getByRole('button', { name: 'Details lookup' }))
  fireEvent.click(screen.getByRole('tab', { name: 'Preview & test' }))
  const panel = within(screen.getByRole('region', { name: 'Operation preview & test' }))
  const click = (name: string) => fireEvent.click(panel.getByRole('button', { name }))
  const set = (name: string, value: string) =>
    fireEvent.change(panel.getByLabelText(name), { target: { value } })
  const execute = panel.getByRole('button', { name: 'Execute test request' })
  const preview = panel.getByRole('button', { name: 'Preview request' })
  expect(execute).toHaveProperty('disabled', true)
  expect(preview).toHaveProperty('disabled', true)
  expect(panel.queryByLabelText('fixed')).toBeNull()
  click('Add items')
  click('Add item')
  set('count', '0')
  fireEvent.click(panel.getByText(/Optional parameters/))
  set('flag', '1')
  set('custom', '42')
  click('Send null')
  await waitFor(() => expect(preview).toHaveProperty('disabled', false))
  fireEvent.click(preview)
  await panel.findByText('Request preview')
  const data = { items: [{ count: 0 }], flag: false, note: null, custom: 42 }
  expect(request).toHaveBeenLastCalledWith(
    upstream.slug,
    'preview',
    'lookup',
    data,
    upstream.version,
  )
  set('state', '1')
  expect(execute).toHaveProperty('disabled', true)
  click('JSON')
  expect(
    JSON.parse((panel.getByLabelText('Tool arguments (JSON)') as HTMLTextAreaElement).value),
  ).toEqual({ ...data, state: 'CLOSED' })
  click('Form')
  fireEvent.click(preview)
  await panel.findByText('Request preview')
  request.mockResolvedValueOnce({ structuredContent: { result: { ok: true } } })
  fireEvent.click(execute)
  await panel.findByText('Execution successful')
  expect(request).toHaveBeenLastCalledWith(
    upstream.slug,
    'test',
    'lookup',
    { ...data, state: 'CLOSED' },
    upstream.version,
  )
  expect(execute).toHaveProperty('disabled', true)
  expect(request).toHaveBeenCalledTimes(3)
})

test('a failed preview or invalid raw arguments never enable an old request', async () => {
  const request = vi
    .spyOn(api, 'restOperation')
    .mockResolvedValueOnce({ method: 'GET', headers: {} })
    .mockRejectedValueOnce(Error('bad input'))
  render(<Draft saved />)
  fireEvent.click(screen.getByRole('button', { name: 'Details lookup' }))
  fireEvent.click(screen.getByRole('tab', { name: 'Preview & test' }))
  const preview = screen.getByRole('button', { name: 'Preview request' })
  await waitFor(() => expect(preview).toHaveProperty('disabled', false))
  fireEvent.click(preview)
  await screen.findByText('Request preview')
  fireEvent.click(preview)
  await screen.findByText('bad input')
  expect(screen.getByRole('button', { name: 'Execute test request' })).toHaveProperty(
    'disabled',
    true,
  )
  fireEvent.click(screen.getByRole('button', { name: 'JSON' }))
  fireEvent.change(screen.getByLabelText('Tool arguments (JSON)'), {
    target: { value: '{"count":9007199254740993}' },
  })
  expect(preview).toHaveProperty('disabled', true)
  expect(request).toHaveBeenCalledTimes(2)
})

test('operation files apply only selected changes and clear removed portable settings', async () => {
  const old = {
    ...config.operations[0],
    responseSchema: { type: 'object', properties: { id: { type: 'string' } } },
    responseFields: ['id'],
    headers: { 'X-Key': 'retained' },
  }
  const untouched = { ...config.operations[0], name: 'other' }
  const rest = { ...config, operations: [old, untouched] }
  const change = vi.fn()
  render(<RESTUpstreamEditor value={rest} upstream={null} onChange={change} />)
  const incoming = [
    { ...config.operations[0], description: 'Updated' },
    { ...untouched, description: 'Ignore' },
    ...['a', 'b'].map((name) => ({ ...config.operations[0], name })),
  ]
  fireEvent.change(screen.getByLabelText('Import operations file'), {
    target: {
      files: [{ size: 500, name: 'ops.json', text: async () => encodeOperations(incoming) }],
    },
  })
  await screen.findByText(/Filtering removed/)
  expect(screen.queryByText(/retained/)).toBeNull()
  fireEvent.click(screen.getByLabelText('Update lookup'))
  fireEvent.change(screen.getByLabelText('Search operation changes'), { target: { value: 'a' } })
  fireEvent.click(screen.getByLabelText('Add a'))
  fireEvent.click(screen.getByRole('button', { name: 'Apply to upstream draft' }))
  const ops = change.mock.calls[0][0].operations
  expect(ops.map((o: { name: string }) => o.name)).toEqual(['lookup', 'other', 'a'])
  expect(ops[0].headers).toEqual(old.headers)
  expect(ops[0].responseFields).toBeUndefined()
  expect(ops[0].responseSchema).toBeUndefined()
  expect(ops[1]).toBe(untouched)
})

test('duplicate starts disabled without the original operation headers and bulk actions respect filters', async () => {
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
  render(<Draft saved />)
  const operations = () => JSON.parse(screen.getByTestId('rest-draft').textContent!).operations
  const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
  click('More actions for lookup')
  click('Duplicate operation lookup')
  expect(within(operation()).getByLabelText('Tool name')).toHaveProperty('value', 'lookup_copy')
  await apply()
  expect(operations()[1]).toMatchObject({ name: 'lookup_copy', enabled: false, path: '/orders' })
  expect(operations()[1].headerNames).toBeUndefined()
  expect(operations()[1].headers).toBeUndefined()
  fireEvent.click(screen.getByLabelText('Select matching operations (2)'))
  click('Enable selected')
  await waitFor(() => expect(operations()[1].enabled).toBe(true))
  fireEvent.click(screen.getByLabelText('Select matching operations (2)'))
  fireEvent.change(screen.getByLabelText('Find an operation'), { target: { value: '_copy' } })
  click('Disable selected')
  await waitFor(() => expect(operations()[1].enabled).toBe(false))
  expect(operations()[0].enabled).toBe(true)
  fireEvent.click(screen.getByLabelText('Select operation lookup_copy'))
  confirm.mockReturnValueOnce(false)
  click('Remove selected')
  expect(operations()).toHaveLength(2)
  click('Remove selected')
  await waitFor(() => expect(operations()).toHaveLength(1))
  expect(operations()[0].name).toBe('lookup')
})

test('validation keeps a nonmatching row visible without including it in a bulk change', async () => {
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  const update = vi.fn()
  function Editor() {
    const validation = useFormValidation()
    const value = {
      ...config,
      operations: [...config.operations, { ...config.operations[0], name: 'other' }],
    }
    return (
      <FormContext.Provider
        value={{
          ...validation,
          issues: [{ field: 'rest.operations.1', message: 'Invalid operation' }],
        }}
      >
        <RESTUpstreamEditor upstream={null} value={value} onChange={update} />
      </FormContext.Provider>
    )
  }
  render(<Editor />)
  fireEvent.change(screen.getByLabelText('Find an operation'), { target: { value: 'lookup' } })
  expect(screen.getByLabelText('Select operation other')).toHaveProperty('disabled', true)
  fireEvent.click(screen.getByLabelText('Select matching operations (1)'))
  fireEvent.click(screen.getByRole('button', { name: 'Remove selected' }))
  await waitFor(() => expect(update).toHaveBeenCalled())
  expect(update.mock.calls[0][0].operations).toEqual([expect.objectContaining({ name: 'other' })])
})
