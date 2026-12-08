import { api } from '../api'
import { useState } from 'react'
import { cleanup, fireEvent, screen } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { render } from '../test-utils'
import { responseSelectionError } from './rest-tool-preview'
import ResponseFieldSelector from './ResponseFieldSelector'
afterEach(cleanup)
const schema = {
  type: 'object',
  properties: { id: { type: 'integer' }, profile: { type: 'object' }, secret: { type: 'string' } },
}
function Draft() {
  const [fields, setFields] = useState<string[][]>([])
  return (
    <>
      <ResponseFieldSelector schema={schema} fields={fields} onChange={setFields} />
      <output data-testid="fields">{JSON.stringify(fields)}</output>
    </>
  )
}
test('explicit filtering includes declared fields and never turns an empty selection into full output', () => {
  render(<Draft />)
  fireEvent.click(screen.getByRole('button', { name: 'Selected fields only' }))
  fireEvent.click(screen.getByLabelText('Return field secret'))
  fireEvent.click(screen.getByLabelText('Return field profile'))
  expect(screen.getByTestId('fields').textContent).toBe('[["id"]]')
  expect(screen.getByLabelText('Return field id')).toHaveProperty('disabled', true)
  fireEvent.click(screen.getByRole('button', { name: 'Full response' }))
  expect(screen.getByTestId('fields').textContent).toBe('[]')
})
test('schema drift is reported without silently widening the output', () => {
  expect(responseSelectionError(schema, ['deleted'])).toContain('no longer declared')
  expect(responseSelectionError({ type: 'array' }, ['id'])).toContain('object response')
  expect(responseSelectionError(schema, ['id'])).toBe('')
  render(<ResponseFieldSelector schema={schema} fields={[['deleted']]} onChange={() => {}} />)
  expect(screen.getByRole('alert')).toBeTruthy()
  expect(screen.getByText('Missing from schema: deleted')).toBeTruthy()
})

test('nested array selections narrow a parent and keep the final path explicit', () => {
  const nested = {
    type: 'object',
    properties: {
      order: {
        type: 'object',
        properties: {
          id: { type: 'integer' },
          items: {
            type: 'array',
            items: {
              type: 'object',
              properties: {
                productId: { type: 'string' },
                quantity: { type: 'integer' },
                cost: { type: 'number' },
              },
            },
          },
        },
      },
    },
  }
  function Nested() {
    const [fields, setFields] = useState<string[][]>([['order']])
    return (
      <>
        <ResponseFieldSelector schema={nested} fields={fields} onChange={setFields} />
        <output data-testid="paths">{JSON.stringify(fields)}</output>
      </>
    )
  }
  render(<Nested />)
  fireEvent.change(screen.getByLabelText('Find response fields'), { target: { value: 'items' } })
  fireEvent.click(screen.getByLabelText('Return field order.items[].cost'))
  expect(JSON.parse(screen.getByTestId('paths').textContent!)).toEqual([
    ['order', 'id'],
    ['order', 'items', 'productId'],
    ['order', 'items', 'quantity'],
  ])
  expect(screen.getByLabelText('Return field order')).toHaveProperty('indeterminate', true)
  fireEvent.click(screen.getByLabelText('Return field order.items[].quantity'))
  fireEvent.change(screen.getByLabelText('Find response fields'), { target: { value: 'order' } })
  fireEvent.click(screen.getByLabelText('Return field order.id'))
  expect(screen.getByLabelText('Return field order.items[].productId')).toHaveProperty(
    'disabled',
    true,
  )
})
test('root arrays expose item properties and preserve nested paths', () => {
  const schema = {
    type: 'array',
    items: {
      type: 'array',
      items: {
        type: 'object',
        properties: { id: { type: 'integer' }, secret: { type: 'string' } },
      },
    },
  }
  const changed: string[][][] = []
  render(
    <ResponseFieldSelector
      schema={schema}
      fields={[['id'], ['secret']]}
      onChange={(paths) => changed.push(paths)}
    />,
  )
  fireEvent.click(screen.getByLabelText('Return field [][].secret'))
  expect(changed).toEqual([[['id']]])
})

test('search finds nested array paths and Only previews just the chosen branch', () => {
  const data = { type: 'object', properties: { orders: { type: 'array', items: schema } } }
  function Editor() {
    const [paths, setPaths] = useState([['orders']])
    return <ResponseFieldSelector schema={data} fields={paths} onChange={setPaths} />
  }
  render(<Editor />)
  fireEvent.change(screen.getByLabelText('Find response fields'), {
    target: { value: 'orders[].id' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Return only orders[].id' }))
  const preview = screen
    .getByText('Preview returned JSON schema')
    .parentElement!.querySelector('pre')!
  expect(JSON.parse(preview.textContent!).properties.orders.items.properties).toEqual({
    id: { type: 'integer' },
  })
  expect(screen.getByLabelText('Return field orders[].id')).toHaveProperty('disabled', true)
})

test('composed fields are visible before filtering and the example excludes hidden data', () => {
  const composed = { allOf: [schema, { properties: { extra: { type: 'string' } } }] }
  function Editor() {
    const [fields, set] = useState<string[][]>([])
    return (
      <ResponseFieldSelector
        schema={composed}
        fields={fields}
        onChange={set}
        example='{"id":1,"secret":"private"}'
      />
    )
  }
  render(<Editor />)
  expect(screen.getByLabelText('Return field extra')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Return only id' }))
  expect(screen.getByText('Preview filtered example').parentElement?.textContent).not.toContain(
    'private',
  )
  expect(screen.getByText('Preview filtered example').parentElement?.textContent).toContain('"id"')
})
test('incompatible intersections and distinct variants explain unavailable selection', () => {
  const { rerender } = render(
    <ResponseFieldSelector schema={{ allOf: [schema, { type: 'array' }] }} onChange={() => {}} />,
  )
  expect(screen.getByText(/Incompatible allOf/)).toBeTruthy()
  rerender(
    <ResponseFieldSelector schema={{ anyOf: [schema, { type: 'string' }] }} onChange={() => {}} />,
  )
  expect(screen.getByText(/Different anyOf/)).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Selected fields only' })).toHaveProperty(
    'disabled',
    true,
  )
})

test('variant warnings and explicit preview use the first matching declared fields', async () => {
  const schema = {
    discriminator: { propertyName: 'kind' },
    anyOf: [
      {
        title: 'First',
        type: 'object',
        properties: { kind: { const: 'a' }, left: { type: 'string' } },
      },
      {
        title: 'Second',
        type: 'object',
        properties: { kind: { const: 'b' }, right: { type: 'string' } },
      },
    ],
  }
  const validate = vi.spyOn(api, 'validateRESTSchemas').mockResolvedValue({ issues: [[]] })
  try {
    render(
      <ResponseFieldSelector
        schema={schema}
        fields={[['left']]}
        onChange={() => {}}
        example='{"kind":"a","left":"visible","right":"hidden"}'
      />,
    )
    expect(screen.getByText(/No selected fields in Second/)).toBeTruthy()
    expect(screen.getByText(/This field is excluded/)).toBeTruthy()
    expect(screen.queryByText(/Different anyOf/)).toBeNull()
    expect(validate).not.toHaveBeenCalled()
    fireEvent.click(screen.getByText('Check and preview variants'))
    const preview = await screen.findByText(/"visible"/)
    expect(preview.textContent).not.toContain('hidden')
    expect(validate).toHaveBeenCalledTimes(2)
  } finally {
    validate.mockRestore()
  }
})
