import { expect, test } from 'vitest'
import { Literal, readArguments, parseArgument } from './rest-arguments'
import { restToolPreview } from './rest-tool-preview'

test('array and scalar bodies use the public tool argument names', () => {
  const op = {
    name: 'save',
    method: 'POST' as const,
    path: '/x',
    enabled: true,
    parameters: [],
    description: '',
    readOnly: false,
  }
  for (const [schema, name, input] of [
    [{ type: 'array', items: { type: 'integer' } }, 'ids', [0, 2]],
    [{ type: 'boolean' }, 'body', false],
  ] as const) {
    const { inputSchema } = restToolPreview({
      ...op,
      bodySchema: schema,
      bodyArgumentName: name === 'ids' ? name : undefined,
    })
    expect(readArguments({}, inputSchema).errors.size).toBe(1)
    const values = { [name]: input }
    expect(readArguments(values, inputSchema).args).toEqual(values)
    expect(readArguments(new Literal(JSON.stringify(values)), inputSchema).errors.size).toBe(0)
  }
})
test('preserves keys and explicit empty or nullable values and blocks lossy numbers', () => {
  const text = '{"__proto__":{},"a.b":false,"s":"","n":null,"list":[],"amount":0.0100}'
  const parsed = readArguments(new Literal(text), { type: 'object' })
  expect(parsed.args).toEqual(JSON.parse(text))
  expect(parsed.errors.size).toBe(0)
  for (const literal of ['9007199254740993', '1e999', '1.234567891234567891', '1e-999'])
    expect(() => parseArgument(literal)).toThrow()
  expect(readArguments({ items: [undefined] }, { type: 'object' }).incomplete).toBe(true)
})
