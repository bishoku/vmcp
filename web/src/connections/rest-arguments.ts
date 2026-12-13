import { schemaObject } from './rest-tool-preview'

// Keep partially typed numbers and JSON out of the request until parsed.
export class Literal {
  text: string
  numeric: boolean
  constructor(text: string, numeric = false) {
    this.text = text
    this.numeric = numeric
  }
}

export function parseArgument(text: string): unknown {
  return JSON.parse(text, (_key, value, context?: { source?: string }) => {
    if (typeof value === 'number') {
      if (!Number.isFinite(value) || (Number.isInteger(value) && !Number.isSafeInteger(value)))
        throw Error('Number outside the safe range.')
      if (context?.source && decimal(context.source) !== decimal(String(value)))
        throw Error('Number would lose precision.')
    }
    return value
  })
}

function decimal(text: string) {
  const [mantissa, exponent] = text.toLowerCase().split('e')
  const digits = mantissa.replace(/^-|\./g, '').replace(/^0+/, '')
  if (!digits) return '0'
  const trimmed = digits.replace(/0+$/, '')
  return (
    trimmed +
    'e' +
    (Number(exponent ?? 0) - (mantissa.split('.')[1]?.length ?? 0) + digits.length - trimmed.length)
  )
}

export function argumentKind(s: Record<string, unknown>, depth: number) {
  const types = Array.isArray(s.type) ? s.type.filter((t) => t !== 'null') : [s.type]
  if (depth >= 10 || ['$ref', 'oneOf', 'anyOf', 'allOf', 'prefixItems'].some((k) => k in s))
    return 'json'
  if (Array.isArray(s.enum) && s.enum.every((x) => x === null || typeof x !== 'object'))
    return 'enum'
  if (types.length !== 1) return 'json'
  const kind = types[0]
  if (kind === 'object' && !Object.keys(schemaObject(s.properties)).length) return 'json'
  return typeof kind === 'string' &&
    ['object', 'array', 'boolean', 'integer', 'number', 'string', 'null'].includes(kind)
    ? kind
    : 'json'
}

export function fieldError(s: Record<string, unknown>, v: unknown): string {
  if (v === undefined) return 'Required'
  if (v === null)
    return s.type === 'null' ||
      (Array.isArray(s.type) && s.type.includes('null')) ||
      (!s.type && (!Array.isArray(s.enum) || s.enum.includes(null)))
      ? ''
      : 'Null is not allowed'
  const type = Array.isArray(v) ? 'array' : typeof v
  if (
    s.type &&
    ![s.type].flat().some((t) => t === type || (t === 'integer' && Number.isInteger(v)))
  )
    return 'Expected ' + String(s.type)
  if (
    Array.isArray(s.enum) &&
    s.enum.every((x) => x === null || typeof x !== 'object') &&
    !s.enum.includes(v)
  )
    return 'Choose an allowed value'
  if (
    typeof v === 'number' &&
    (v < Number(s.minimum) ||
      v > Number(s.maximum) ||
      v <= Number(s.exclusiveMinimum) ||
      v >= Number(s.exclusiveMaximum))
  )
    return 'Outside allowed range'
  if (
    typeof v === 'string' &&
    ([...v].length < Number(s.minLength) || [...v].length > Number(s.maxLength))
  )
    return 'Check text length'
  if (Array.isArray(v) && (v.length < Number(s.minItems) || v.length > Number(s.maxItems)))
    return 'Check item count'
  return ''
}

export function readArguments(value: unknown, schema: unknown) {
  let incomplete = false
  const errors = new Map<string, string>()
  function read(v: unknown, definition: unknown, path: string[]): unknown {
    if (v === undefined) incomplete = true
    if (path.length > 64) {
      incomplete = true
      errors.set('[]', 'Arguments nested too deeply')
      return
    }
    const s = schemaObject(definition)
    if (v instanceof Literal) {
      try {
        const parsed = parseArgument(v.text)
        if (v.numeric && typeof parsed !== 'number') throw Error('Enter a number')
        v = parsed
      } catch (e) {
        incomplete = true
        errors.set(
          JSON.stringify(path),
          e instanceof SyntaxError ? 'Invalid JSON value' : (e as Error).message,
        )
        return
      }
    }
    const error = fieldError(s, v)
    if (error) errors.set(JSON.stringify(path), error)
    if (Array.isArray(v)) return v.map((x, i) => read(x, s.items, [...path, String(i)]))
    if (v && typeof v === 'object') {
      const fields = schemaObject(s.properties)
      if (Array.isArray(s.required))
        for (const key of s.required)
          if (!Object.hasOwn(v, key)) errors.set(JSON.stringify([...path, key]), 'Required')
      return Object.fromEntries(
        Object.entries(v).map(([k, x]) => [
          k,
          read(x, Object.hasOwn(fields, k) ? fields[k] : undefined, [...path, k]),
        ]),
      )
    }
    return v
  }
  const args = read(value, schema, [])
  return { args, errors, incomplete }
}
