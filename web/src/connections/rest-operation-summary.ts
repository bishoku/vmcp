import type { RESTOperation } from '../api'
import { schemaObject } from './rest-tool-preview'
export function formatLabel(op: RESTOperation) {
  return op.responseFormat === 'text' ? 'Plain text' : 'JSON'
}

export function inputCounts(op: RESTOperation) {
  const fixed = op.parameters.filter((p) => p.exposeToMcp === false).length
  const body = schemaObject(op.bodySchema)
  const bodyFields =
    body.type === 'object'
      ? Object.keys(schemaObject(body.properties)).length
      : Number(op.bodySchema !== undefined)
  const visible = op.parameters.length - fixed + bodyFields
  return `${visible} agent input${visible === 1 ? '' : 's'} · ${fixed} fixed`
}
