export type FieldPath = string[]
type Tree = { whole: boolean; children: Map<string, Tree> }
export const projectionObject = (value: unknown): Record<string, unknown> =>
  value !== null && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
export function containerType(value: unknown): string {
  const type = projectionObject(value).type
  return typeof type === 'string'
    ? type
    : Array.isArray(type) && type.length === 2 && type.includes('null')
      ? String(type.find((t) => t !== 'null'))
      : ''
}
const complex = [
  'allOf',
  'anyOf',
  'oneOf',
  'not',
  'if',
  'then',
  'else',
  'prefixItems',
  'dependentSchemas',
  'dependencies',
]
export function objectProperties(value: unknown, depth = 0): Record<string, unknown> | undefined {
  if (depth > 64) return
  const schema = fieldShape(value)
  if (complex.some((key) => Object.hasOwn(schema, key))) return
  if (containerType(schema) === 'array') return objectProperties(schema.items, depth + 1)
  if (containerType(schema) === 'object') return projectionObject(schema.properties)
}
export const pathKey = (path: FieldPath) => JSON.stringify(path)
export const isPrefix = (parent: FieldPath, child: FieldPath) =>
  parent.length <= child.length && parent.every((part, i) => part === child[i])
export const effectivePaths = (fields: string[] = [], paths: FieldPath[] = []) =>
  paths.length ? paths : fields.map((field) => [field])
function project(
  value: unknown,
  node: Tree,
  state: { used: Set<Tree>; remaining: number },
  depth = 0,
): unknown {
  if (node.whole) {
    state.used.add(node)
    return value
  }
  if (depth > 64) throw Error('Response projection nesting exceeds 64 levels.')
  const union = alternatives(value)
  if (union.length) {
    state.remaining -= union.length
    if (state.remaining < 0) throw Error('Response projection exceeds 128 variant branches.')
    const unique = new Map<string, unknown>()
    for (const { shape } of union) {
      const output = isNull(shape) ? shape : project(shape, node, state, depth + 1)
      unique.set(canonical(output), output)
    }
    const outputs = [...unique.values()]
    return outputs.length === 1 ? outputs[0] : { anyOf: outputs }
  }
  const source = simpleShape(value)
  if (typeof source[diagnostic] === 'string') throw Error(source[diagnostic])
  const keyword = complex.find((key) => Object.hasOwn(source, key))
  if (keyword)
    throw Error(
      `Cannot select inside a schema containing ${keyword}; select the whole field instead.`,
    )
  const result: Record<string, unknown> = { type: source.type }
  for (const key of ['title', 'description'])
    if (Object.hasOwn(source, key)) result[key] = source[key]
  if (containerType(source) === 'array') {
    if (!Object.hasOwn(source, 'items'))
      throw Error('Response array selection requires a declared items schema.')
    result.items = project(source.items, node, state, depth + 1)
    for (const key of ['minItems', 'maxItems'])
      if (Object.hasOwn(source, key)) result[key] = source[key]
    return result
  }
  if (containerType(source) !== 'object')
    throw Error('Response field paths must traverse object or array schemas (optionally nullable).')
  const properties = projectionObject(source.properties)
  const selected = [...node.children]
    .filter(([name]) => Object.hasOwn(properties, name))
    .map(([name, child]) => [name, project(properties[name], child, state, depth + 1)])
  result.properties = Object.fromEntries(selected)
  result.required = (Array.isArray(source.required) ? source.required : []).filter(
    (name) =>
      typeof name === 'string' && node.children.has(name) && Object.hasOwn(properties, name),
  )
  result.additionalProperties = false
  return result
}
export function responseProjection(
  schema: unknown,
  fields: string[] = [],
  paths: FieldPath[] = [],
): { schema: unknown; error: string } {
  try {
    if (fields.length && paths.length)
      throw Error('responseFields and responseFieldPaths cannot both be set.')
    if (!fields.length && !paths.length) return { schema, error: '' }
    if (fields.length && projectionObject(schema).type !== 'object')
      throw Error(
        'Selected response fields require an object response schema. Restore the schema or choose the full response.',
      )
    if (paths.length > 256) throw Error('Configure at most 256 response field paths.')
    const root: Tree = { whole: false, children: new Map() }
    for (const path of effectivePaths(fields, paths)) {
      if (!path.length || path.length > 32)
        throw Error('Response field paths require between 1 and 32 property names.')
      let current = root
      for (const name of path) {
        if (paths.length && new TextEncoder().encode(name).length > 1024)
          throw Error('Response path property names must not exceed 1024 bytes.')
        if (current.whole) throw Error('Response field paths must not overlap.')
        if (!current.children.has(name))
          current.children.set(name, { whole: false, children: new Map() })
        current = current.children.get(name)!
      }
      if (current.whole || current.children.size)
        throw Error('Response field paths must be unique and must not overlap.')
      current.whole = true
    }
    const state = { used: new Set<Tree>(), remaining: 128 }
    const output = project(schema, root, state)
    if (state.used.size !== effectivePaths(fields, paths).length)
      throw Error(
        'Some selected fields are no longer declared in the response schema. Remove them from the selection or restore the fields.',
      )
    return { schema: output, error: '' }
  } catch (error) {
    return { schema: {}, error: (error as Error).message }
  }
}
export function schemaAtPath(root: unknown, path: FieldPath): unknown {
  let schema = root
  for (const name of path) {
    const props = objectProperties(schema)
    if (!props || !Object.hasOwn(props, name)) return undefined
    schema = props[name]
  }
  return schema
}
// Narrow a previously selected whole branch by expanding its declared siblings.
function subtract(schema: unknown, prefix: FieldPath, target: FieldPath): FieldPath[] {
  if (prefix.length === target.length) return []
  const properties = objectProperties(schemaAtPath(schema, prefix)) ?? {}
  return Object.keys(properties).flatMap((name) => {
    const child = [...prefix, name]
    return isPrefix(child, target) ? subtract(schema, child, target) : [child]
  })
}
export function togglePath(
  schema: unknown,
  paths: FieldPath[],
  path: FieldPath,
  checked: boolean,
): FieldPath[] {
  if (checked) {
    if (paths.some((p) => isPrefix(p, path))) return paths
    return [...paths.filter((p) => !isPrefix(path, p)), path]
  }
  return paths.flatMap((p) =>
    isPrefix(path, p) ? [] : isPrefix(p, path) ? subtract(schema, p, path) : [p],
  )
}
export function displayPath(schema: unknown, path: FieldPath): string {
  let current = schema,
    display = ''
  for (const name of path) {
    current = fieldShape(current)
    while (containerType(current) === 'array') {
      display += '[]'
      current = fieldShape(projectionObject(current).items)
    }
    display = appendName(display, name)
    current = projectionObject(projectionObject(current).properties)[name]
  }
  return display
}

function appendName(display: string, name: string) {
  return (
    display +
    (/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)
      ? `${display ? '.' : ''}${name}`
      : `[${JSON.stringify(name)}]`)
  )
}

// Keep ancestors visible when a nested path (including array notation) matches.
export function matchesField(value: unknown, path: string, query: string, depth = 0): boolean {
  if (!query) return true
  if (depth > 64) return false
  const node = fieldShape(value)
  if (
    [path, node.description, node.type].some((v) =>
      String(v ?? '')
        .toLowerCase()
        .includes(query),
    )
  )
    return true
  if (containerType(node) === 'array')
    return matchesField(node.items, path + '[]', query, depth + 1)
  return Object.entries(projectionObject(node.properties)).some(([name, child]) =>
    matchesField(child, appendName(path, name), query, depth + 1),
  )
}

export function canonical(value: unknown): string {
  return JSON.stringify(value, (_, v) =>
    v && typeof v === 'object' && !Array.isArray(v)
      ? Object.fromEntries(
          Object.keys(v)
            .sort()
            .map((k) => [k, v[k]]),
        )
      : v,
  )
}

// Mirror fieldShape in Go. Never rewrite stored schemas or whole selected children.
export const diagnostic = Symbol('projection diagnostic')
function simpleShape(
  value: unknown,
  depth = 0,
): Record<string, unknown> & { [diagnostic]?: string } {
  const source = projectionObject(value)
  if (depth > 64) return { [diagnostic]: 'Composition nesting exceeds 64 levels.' }
  if (Array.isArray(source.anyOf)) {
    const variants = source.anyOf.filter((v) => canonical(v) !== '{"type":"null"}')
    const first = canonical(variants[0])
    if (!variants.length || variants.some((v) => canonical(v) !== first))
      return { [diagnostic]: 'Different anyOf variants cannot be traversed.' }
    const branch = { ...simpleShape(variants[0], depth + 1) }
    if (variants.length < source.anyOf.length && containerType(branch))
      branch.type = [containerType(branch), 'null']
    const rest = { ...source }
    delete rest.anyOf
    return simpleShape({ allOf: [rest, branch] }, depth + 1)
  }
  if (!Array.isArray(source.allOf)) return source
  const base = { ...source }
  delete base.allOf
  const properties: Record<string, unknown> = Object.create(null),
    required = new Set<string>(),
    out: Record<string, unknown> = { properties }
  let kind = '',
    nullable = true
  function join(dst: Record<string, unknown>, key: string, v: unknown) {
    dst[key] = Object.hasOwn(dst, key) ? { allOf: [dst[key], v] } : v
  }
  for (const part of [base, ...source.allOf]) {
    if (part === true) continue
    if (!part || typeof part !== 'object' || Array.isArray(part))
      return { [diagnostic]: 'Unsupported allOf branch.' }
    const m = simpleShape(part, depth + 1)
    if (typeof m[diagnostic] === 'string') return m
    if (m.type !== undefined) {
      const t = containerType(m)
      if (!t || (kind && kind !== t)) return { [diagnostic]: 'Incompatible allOf types.' }
      kind = t
      nullable = nullable && Array.isArray(m.type)
    }
    for (const [k, v] of Object.entries(projectionObject(m.properties))) join(properties, k, v)
    if ('items' in m) join(out, 'items', m.items)
    if (Array.isArray(m.required)) for (const n of m.required) required.add(n)
    for (const k of ['title', 'description', 'minItems', 'maxItems', ...complex])
      if (Object.hasOwn(m, k)) out[k] = m[k]
  }
  if (kind) out.type = nullable ? [kind, 'null'] : kind
  out.required = [...required]
  return out
}
export function fieldInfo(
  value: unknown,
  depth = 0,
): { code: string; reason: string; required: string[]; count: number } {
  const s = fieldShape(value),
    keyword = complex.find((k) => Object.hasOwn(s, k))
  const unavailable = (code: string, reason: string) => ({ code, reason, required: [], count: 0 })
  if (depth > 64) return unavailable('depth_limit', 'Array nesting exceeds 64 levels.')
  if (typeof s[diagnostic] === 'string')
    return unavailable('unsupported_composition', s[diagnostic])
  if (keyword) return unavailable(keyword, 'Cannot select inside ' + keyword + '.')
  if (containerType(s) === 'array') return fieldInfo(s.items, depth + 1)
  if (containerType(s) !== 'object')
    return unavailable(
      'container_type',
      s.properties
        ? 'Properties need a guaranteed object type. Review the JSON schema.'
        : 'Expected an object or an array of objects.',
    )
  const count = Object.keys(projectionObject(s.properties)).length
  return {
    count,
    code: count ? 'available' : 'no_properties',
    required: Array.isArray(s.required) ? s.required : [],
    reason: count ? '' : 'No named properties are declared.',
  }
}
export function declaredPaths(
  value: unknown,
  prefix: FieldPath = [],
  result: FieldPath[] = [],
): FieldPath[] {
  const entries = Object.entries(objectProperties(value) ?? {})
  if (!entries.length || prefix.length > 32) result.push(prefix)
  else
    for (const [name, child] of entries) {
      declaredPaths(child, [...prefix, name], result)
      if (result.length > 256) break
    }
  return result
}

const isNull = (v: unknown) => canonical(v) === '{"type":"null"}'
type Alternative = { match: unknown; shape: unknown; label: string; kind: string; tag?: string }
// Match Go alternatives(). Sibling constraints contribute fields in every branch.
function alternatives(value: unknown, depth = 0): Alternative[] {
  if (depth > 64) return []
  const s = projectionObject(value)
  for (const kind of ['oneOf', 'anyOf']) {
    const parts = s[kind]
    if (!Array.isArray(parts)) continue
    const rest = { ...s }
    delete rest[kind]
    const variants = parts.filter((v) => !isNull(v))
    if (
      kind === 'anyOf' &&
      variants.length &&
      variants.every((v) => canonical(v) === canonical(variants[0])) &&
      !alternatives(variants[0], depth + 1).length &&
      !alternatives(rest, depth + 1).length
    )
      return []
    const tag = projectionObject(s.discriminator).propertyName
    if (parts.length > 128) throw Error('Response projection exceeds 128 variant branches.')
    return parts.map((part, i) => ({
      match: part,
      kind,
      tag: typeof tag === 'string' ? tag : undefined,
      label: String(projectionObject(part).title || 'Variant ' + (i + 1)),
      shape: Object.keys(rest).length && !isNull(part) ? { allOf: [rest, part] } : part,
    }))
  }
  if (Array.isArray(s.allOf)) {
    const parts = s.allOf
    for (const [i, part] of parts.entries()) {
      const branches = alternatives(part, depth + 1)
      if (branches.length)
        return branches.map((b) => ({
          ...b,
          shape: isNull(b.shape)
            ? b.shape
            : { ...s, allOf: parts.map((p, j) => (i === j ? b.shape : p)) },
        }))
    }
  }
  return []
}
export const variantInfo = Symbol('response variants')
type Shape = ReturnType<typeof simpleShape> & {
  [variantInfo]?: { kind: string; tag?: string; labels: string[]; owners: Map<string, number[]> }
}
export function fieldShape(value: unknown, depth = 0, budget = { remaining: 128 }): Shape {
  if (depth > 64) return { [diagnostic]: 'Composition nesting exceeds 64 levels.' }
  let branches: Alternative[]
  try {
    branches = alternatives(value)
  } catch (e) {
    return { [diagnostic]: String(e) }
  }
  if (!branches.length) return simpleShape(value)
  budget.remaining -= branches.length
  if (budget.remaining < 0)
    return { [diagnostic]: 'Response projection exceeds 128 variant branches.' }
  const variants = branches.filter((b) => !isNull(b.shape))
  const owners = new Map<string, number[]>(),
    children = new Map<string, unknown[]>()
  const required = new Set<string>()
  for (const [i, b] of variants.entries()) {
    let shape = fieldShape(b.shape, depth + 1, budget)
    let level = depth + 1
    while (containerType(shape) === 'array' && !complex.some((k) => Object.hasOwn(shape, k)))
      shape = fieldShape(shape.items, ++level, budget)
    if (containerType(shape) !== 'object' || complex.some((k) => Object.hasOwn(shape, k)))
      return {
        [diagnostic]:
          shape[diagnostic] ||
          'Different ' + b.kind + ' variants must all expose objects or arrays of objects.',
      }
    const names = new Set<string>(Array.isArray(shape.required) ? shape.required : [])
    if (!i) for (const n of names) required.add(n)
    else for (const n of required) if (!names.has(n)) required.delete(n)
    for (const [name, child] of Object.entries(projectionObject(shape.properties))) {
      owners.set(name, [...(owners.get(name) ?? []), i])
      children.set(name, [...(children.get(name) ?? []), child])
    }
  }
  const properties = Object.fromEntries(
    [...children].map(([name, values]) => [
      name,
      values.every((v) => canonical(v) === canonical(values[0])) ? values[0] : { anyOf: values },
    ]),
  )
  return {
    type: 'object',
    properties,
    required: [...required],
    [variantInfo]: {
      kind: branches[0].kind,
      tag: branches[0].tag,
      labels: variants.map((v) => v.label),
      owners,
    },
  }
}
export function variantDetails(value: unknown) {
  let shape = fieldShape(value)
  for (let i = 0; i < 64 && containerType(shape) === 'array'; i++) shape = fieldShape(shape.items)
  return shape[variantInfo]
}

// Ask the same validator used at runtime to resolve sample variants. The
// caller explicitly requests this check before transmitting example data.
export async function variantExample(
  schema: unknown,
  sample: unknown,
  paths: FieldPath[],
  matches: (schema: unknown, value: unknown) => Promise<boolean>,
) {
  if (!(await matches(schema, sample))) throw Error('Example does not match the response schema.')
  let remaining = 128
  async function visit(s: unknown, v: unknown, p: FieldPath[], depth: number): Promise<unknown> {
    if (v === null || p.some((path) => !path.length)) return v
    if (depth > 64) throw Error('Example nesting exceeds 64 levels.')
    const branches = alternatives(s)
    if (branches.length) {
      for (const b of branches) {
        if (--remaining < 0)
          throw Error('Use a smaller example. Preview supports 128 variant checks.')
        if (await matches(b.match, v)) return visit(b.shape, v, p, depth + 1)
      }
      throw Error('No matching example variant.')
    }
    const shape = simpleShape(s)
    if (Array.isArray(v)) {
      const items: unknown[] = []
      for (const item of v) items.push(await visit(shape.items, item, p, depth + 1))
      return items
    }
    const properties = projectionObject(shape.properties),
      out: Record<string, unknown> = Object.create(null)
    for (const [key, child] of Object.entries(projectionObject(v))) {
      const sub = p.filter((path) => path[0] === key)
      if (sub.length && Object.hasOwn(properties, key))
        out[key] = await visit(
          properties[key],
          child,
          sub.map((path) => path.slice(1)),
          depth + 1,
        )
    }
    return out
  }
  return visit(schema, sample, paths, 0)
}

// A shared scalar can have different literal values across object variants.
// Show its types without reporting a traversal error for a leaf.
export function scalarLabel(value: unknown): string {
  const s = projectionObject(value)
  const parts = Array.isArray(s.anyOf) ? s.anyOf : Array.isArray(s.oneOf) ? s.oneOf : [value]
  const types = new Set<string>()
  for (const part of parts) {
    const m = projectionObject(part)
    const candidates =
      m.type !== undefined
        ? [m.type].flat()
        : Object.hasOwn(m, 'const')
          ? [m.const === null ? 'null' : typeof m.const]
          : []
    if (!candidates.length) return ''
    for (const t of candidates) {
      if (typeof t !== 'string' || !['string', 'number', 'integer', 'boolean', 'null'].includes(t))
        return ''
      types.add(t)
    }
  }
  return [...types].join(' or ')
}
