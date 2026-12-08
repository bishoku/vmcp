import type { RESTOperation } from '../api'
import { schemaObject } from './rest-tool-preview'

const format = 'vmcp.rest-operations.v1'

export function portable(op: RESTOperation) {
  const {
    name,
    description,
    method,
    path,
    parameters,
    bodySchema,
    bodyArgumentName,
    responseFormat,
    responseSchema,
    responseFields,
    responseFieldPaths,
    successStatuses,
    enabled,
    readOnly,
  } = op
  return {
    name,
    description,
    method,
    path,
    parameters,
    bodySchema,
    bodyArgumentName,
    responseFormat,
    responseSchema,
    responseFields,
    responseFieldPaths,
    successStatuses,
    enabled,
    readOnly,
  }
}

function strings(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((v) => typeof v === 'string')
}

export function encodeOperations(operations: RESTOperation[]) {
  return JSON.stringify({ format, operations: operations.map(portable) }, null, 2)
}
export function readOperations(source: string): RESTOperation[] {
  const doc = JSON.parse(source)
  if (doc?.format !== format || !Array.isArray(doc.operations) || doc.operations.length > 200)
    throw Error('Choose a v1 vMCP REST operations file with up to 200 operations.')
  const names = new Set<string>()
  return doc.operations.map((op: RESTOperation) => {
    if (
      !op ||
      typeof op.name !== 'string' ||
      !/^[A-Za-z0-9_.-]{1,128}$/.test(op.name) ||
      names.has(op.name) ||
      typeof op.path !== 'string' ||
      !op.path.startsWith('/') ||
      !['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(op.method) ||
      typeof op.description !== 'string' ||
      typeof op.enabled !== 'boolean' ||
      typeof op.readOnly !== 'boolean' ||
      !Array.isArray(op.parameters) ||
      !op.parameters.every(
        (p) =>
          p &&
          typeof p.name === 'string' &&
          ['path', 'query'].includes(p.in) &&
          p.schema &&
          typeof p.schema === 'object',
      ) ||
      (op.bodyArgumentName !== undefined &&
        (typeof op.bodyArgumentName !== 'string' ||
          !/^[A-Za-z0-9_.-]{1,128}$/.test(op.bodyArgumentName) ||
          schemaObject(op.bodySchema).type !== 'array')) ||
      (op.responseFormat !== undefined && !['json', 'text'].includes(op.responseFormat)) ||
      (op.responseFormat === 'text' &&
        (op.responseSchema !== undefined ||
          op.responseFields?.length ||
          op.responseFieldPaths?.length)) ||
      (op.responseFields !== undefined && !strings(op.responseFields)) ||
      (op.responseFieldPaths !== undefined &&
        !(Array.isArray(op.responseFieldPaths) && op.responseFieldPaths.every(strings))) ||
      (op.successStatuses !== undefined &&
        !(Array.isArray(op.successStatuses) && op.successStatuses.every(Number.isInteger)))
    )
      throw Error('Invalid or duplicate operation in definition file.')
    names.add(op.name)
    return portable(op)
  })
}
