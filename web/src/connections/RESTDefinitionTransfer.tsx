import { canonical, responseProjection, effectivePaths } from './response-projection'
import { returnedSummary } from './rest-operation-summary'
import { useState } from 'react'
import type { RESTOperation } from '../api'
import { btn, primary } from '../styles'
import { Modal } from '../ui'
import { portable, encodeOperations, readOperations } from './rest-definition-file'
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
