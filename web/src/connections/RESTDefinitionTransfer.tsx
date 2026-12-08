import { canonical, responseProjection, effectivePaths } from './response-projection'
import { returnedSummary } from './rest-operation-summary'
import { useState } from 'react'
import type { RESTOperation } from '../api'
import { btn, primary } from '../styles'
import { Modal } from '../ui'
import { schemaObject } from './rest-tool-preview'

const format = 'vmcp.rest-operations.v1'

function portable(op: RESTOperation) {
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

export default function RESTDefinitionTransfer({
  operations,
  apply,
}: {
  operations: RESTOperation[]
  apply?: (ops: RESTOperation[]) => void
}) {
  const [incoming, setIncoming] = useState<RESTOperation[] | null>(null)
  const [error, setError] = useState('')
  const byName = new Map(operations.map((op) => [op.name, op]))
  const newOps = incoming?.filter((op) => !byName.has(op.name)) ?? []
  const updates =
    incoming?.filter(
      (op) => byName.has(op.name) && canonical(portable(byName.get(op.name)!)) !== canonical(op),
    ) ?? []
  const reviews = [...newOps, ...updates].map((op) => {
    const prior = byName.get(op.name)
    const error = responseProjection(
      op.responseSchema,
      op.responseFields,
      op.responseFieldPaths,
    ).error
    const paths = effectivePaths(op.responseFields, op.responseFieldPaths)
    const previous = effectivePaths(prior?.responseFields, prior?.responseFieldPaths)
    const schemaChanged = prior && canonical(prior.responseSchema) !== canonical(op.responseSchema)
    return {
      error,
      row: (
        <section key={op.name} className="surface-inset p-3 text-sm">
          <strong>{op.name}</strong>
          {prior && <p>Before · {returnedSummary(prior)}</p>}
          <p>Incoming · {returnedSummary(op)}</p>
          {schemaChanged && <p>Response schema changed</p>}
          {!!previous.length &&
            (!paths.length || canonical(previous) !== canonical(paths) || schemaChanged) && (
              <p role="alert">
                {paths.length
                  ? 'Review changes to returned data.'
                  : 'Filtering removed. The agent will receive the full response.'}
              </p>
            )}
          <details>
            <summary>Compare response definitions</summary>
            <pre className="overflow-auto max-h-72">
              {JSON.stringify(
                {
                  before: prior && { schema: prior.responseSchema, paths: previous },
                  incoming: { schema: op.responseSchema, paths },
                },
                null,
                2,
              )}
            </pre>
          </details>
          {error && <p role="alert">{error}</p>}
        </section>
      ),
    }
  })
  return (
    <div className="flex flex-wrap items-center gap-2">
      <button
        className={btn}
        disabled={!operations.length}
        onClick={() => {
          const url = URL.createObjectURL(
            new Blob([encodeOperations(operations)], {
              type: 'application/json',
            }),
          )
          const link = document.createElement('a')
          link.href = url
          link.download = 'rest-operations.json'
          link.click()
          setTimeout(() => URL.revokeObjectURL(url), 1000)
        }}
      >
        Export operations
      </button>
      {apply && (
        <label className={btn}>
          Import operations file
          <input
            type="file"
            className="sr-only"
            accept=".json,application/json"
            onChange={async (e) => {
              const file = e.target.files?.[0]
              e.target.value = ''
              if (!file) return
              try {
                setError('')
                if (file.size > 32 * 1024 * 1024)
                  throw Error('Choose a definition file up to 32 MiB.')
                setIncoming(readOperations(await file.text()))
              } catch (err) {
                setError(String(err))
              }
            }}
          />
        </label>
      )}
      {error && <p role="alert">{error}</p>}
      {incoming && apply && (
        <Modal
          title="Review operation changes"
          onClose={() => setIncoming(null)}
          footer={
            <button
              className={primary}
              disabled={
                reviews.some((r) => r.error) ||
                operations.length + newOps.length > 200 ||
                (!updates.length && !newOps.length)
              }
              onClick={() => {
                const replacements = new Map(updates.map((op) => [op.name, op]))
                apply([
                  ...operations.map((op) => ({ ...op, ...replacements.get(op.name) })),
                  ...newOps,
                ])
                setIncoming(null)
              }}
            >
              Apply to upstream draft
            </button>
          }
        >
          <p>
            Match by tool name. Destination-only operations, connection settings and operation
            headers are kept.
          </p>
          <p>
            Add ({newOps.length}): {newOps.map((op) => op.name).join(', ') || 'None'}
          </p>
          <p>
            Update ({updates.length}): {updates.map((op) => op.name).join(', ') || 'None'}
          </p>
          {reviews.map((r) => r.row)}
          <p>Unchanged: {incoming.length - newOps.length - updates.length}</p>
          {operations.length + newOps.length > 200 && (
            <p role="alert">The resulting upstream exceeds 200 operations.</p>
          )}
        </Modal>
      )}
    </div>
  )
}
