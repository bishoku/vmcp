import {
  scalarLabel,
  diagnostic,
  variantDetails,
  fieldInfo,
  fieldShape,
  objectProperties,
  effectivePaths,
  containerType,
} from './response-projection'
import type { RESTOperation } from '../api'
import { schemaObject } from './rest-tool-preview'
export function formatLabel(op: RESTOperation) {
  return op.responseFormat === 'text' ? 'Plain text' : 'JSON'
}

export function inputCounts(op: RESTOperation, compact = false) {
  const fixed = op.parameters.filter((p) => p.exposeToMcp === false).length
  const body = schemaObject(op.bodySchema)
  const bodyFields =
    body.type === 'object'
      ? Object.keys(schemaObject(body.properties)).length
      : Number(op.bodySchema !== undefined)
  const visible = op.parameters.length - fixed + bodyFields
  if (compact) {
    const required =
      op.parameters.filter(
        (p) =>
          p.exposeToMcp !== false &&
          p.defaultValue === undefined &&
          (p.required || (p.in === 'path' && !p.pathMode)),
      ).length +
      (body.type === 'object'
        ? Array.isArray(body.required)
          ? body.required.length
          : 0
        : bodyFields)
    return (
      `${required} required · ${Math.max(0, visible - required)} optional` +
      (fixed ? ` · ${fixed} fixed` : '')
    )
  }
  return `${visible} agent input${visible === 1 ? '' : 's'} · ${fixed} fixed`
}

export function returnedSummary(op: RESTOperation) {
  if (op.responseFormat === 'text') return 'Full text response'
  const info = fieldInfo(op.responseSchema),
    n = effectivePaths(op.responseFields, op.responseFieldPaths).length
  const variants = variantDetails(op.responseSchema)
  const partial = Object.values(objectProperties(op.responseSchema) ?? {}).some((v) => {
    const s = fieldShape(v)
    return (
      !scalarLabel(v) &&
      !!fieldInfo(v).reason &&
      !!(s.oneOf || s[diagnostic] || s.type === 'object' || s.type === 'array')
    )
  })
  return (
    (n ? n + ' selected paths' : 'Full response') +
    ' · ' +
    (info.reason
      ? 'Selection unavailable. ' + info.reason
      : (variants
          ? variants.kind + ' · ' + variants.labels.length + ' variants'
          : containerType(fieldShape(op.responseSchema))) +
        ' · ' +
        info.count +
        ' root fields · ' +
        (partial ? 'Some branches are whole only' : 'Selection available'))
  )
}

export function fieldRules(schema: Record<string, unknown>) {
  return [
    'minimum',
    'exclusiveMinimum',
    'maximum',
    'exclusiveMaximum',
    'minLength',
    'maxLength',
    'minItems',
    'maxItems',
    'format',
    'pattern',
    'const',
  ]
    .filter((k) => schema[k] !== undefined)
    .map((k) => k + ' ' + JSON.stringify(schema[k]))
    .join(' · ')
}
