import OperationActions from './OperationActions'
import type { ReactNode } from 'react'
import { canonical, responseProjection, effectivePaths } from './response-projection'
import { returnedSummary } from './rest-operation-summary'
import { useState, useMemo, useRef } from 'react'
import type { RESTOperation } from '../api'
import { btn, primary, input } from '../styles'
import { Modal } from '../ui'
import { portable, encodeOperations, readOperations } from './rest-definition-file'
function comparison(op: RESTOperation) {
  return {
    ...portable(op),
    parameters: op.parameters.map(({ defaultValue, ...p }) => ({
      ...p,
      configured: defaultValue !== undefined,
    })),
  }
}
function mask(key: string, value: unknown) {
  return ['default', 'example', 'examples'].includes(key) ? '[omitted]' : value
}
export default function RESTDefinitionTransfer({
  openApi,
  operations,
  apply,
  changedNames,
}: {
  openApi: ReactNode
  operations: RESTOperation[]
  changedNames: Set<string>
  apply?: (ops: RESTOperation[], summary: string) => void
}) {
  const fileInput = useRef<HTMLInputElement>(null)
  const [filename, setFilename] = useState('')
  const [incoming, setIncoming] = useState<RESTOperation[] | null>(null)
  const [error, setError] = useState('')
  const [selected, select] = useState<string[]>([])
  const [search, setSearch] = useState('')
  const [only, setOnly] = useState(false)
  const byName = useMemo(() => new Map(operations.map((op) => [op.name, op])), [operations])
  const newOps = useMemo(
    () => incoming?.filter((op) => !byName.has(op.name)) ?? [],
    [incoming, byName],
  )
  const updates = useMemo(
    () =>
      incoming?.filter(
        (op) => byName.has(op.name) && canonical(portable(byName.get(op.name)!)) !== canonical(op),
      ) ?? [],
    [incoming, byName],
  )
  const reviews = useMemo(
    () =>
      [...newOps, ...updates].map((op) => {
        const prior = byName.get(op.name)
        const error = responseProjection(
          op.responseSchema,
          op.responseFields,
          op.responseFieldPaths,
        ).error
        const paths = effectivePaths(op.responseFields, op.responseFieldPaths)
        const previous = effectivePaths(prior?.responseFields, prior?.responseFieldPaths)
        const schemaChanged =
          prior && canonical(prior.responseSchema) !== canonical(op.responseSchema)
        const previousFields: Record<string, unknown> = prior ? portable(prior) : {}
        const changed = prior
          ? Object.entries(portable(op))
              .filter(([field, v]) => canonical(previousFields[field]) !== canonical(v))
              .map(([field]) => field)
          : []
        return {
          op,
          error,
          row: (selected: string[]) => (
            <section
              key={op.name}
              className="surface-inset space-y-2 p-3 text-sm [overflow-wrap:anywhere]"
            >
              <label className="flex items-center gap-2 break-all">
                <input
                  type="checkbox"
                  disabled={!!error}
                  checked={selected.includes(op.name)}
                  onChange={(e) =>
                    select(
                      e.target.checked
                        ? [...selected, op.name]
                        : selected.filter((n) => n !== op.name),
                    )
                  }
                />
                <strong>
                  {prior ? 'Update' : 'Add'} {op.name}
                </strong>
              </label>
              <code>
                {prior &&
                  (prior.method !== op.method || prior.path !== op.path) &&
                  prior.method + ' ' + prior.path + ' → '}
                {op.method} {op.path}
              </code>
              {prior && <p>Changed · {changed.join(', ')}</p>}
              {prior && prior.readOnly !== op.readOnly && (
                <p role="alert">Read-only classification changed</p>
              )}
              {prior && changedNames.has(op.name) && (
                <p role="alert">This replaces unsaved changes to this tool.</p>
              )}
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
                <summary>Compare operation definitions</summary>
                <pre className="overflow-auto max-h-72">
                  {JSON.stringify(
                    {
                      before: prior && comparison(prior),
                      incoming: comparison(op),
                    },
                    mask,
                    2,
                  )}
                </pre>
              </details>
              {error && <p role="alert">{error}</p>}
            </section>
          ),
        }
      }),
    [newOps, updates, byName, changedNames],
  )
  const additions = newOps.filter((op) => selected.includes(op.name))
  const replacements = new Map(
    updates.filter((op) => selected.includes(op.name)).map((op) => [op.name, op]),
  )
  const count = operations.length + additions.length
  const visible = reviews.filter(
    ({ op }) =>
      (!only || selected.includes(op.name)) &&
      [op.name, op.method, op.path, op.description]
        .join(' ')
        .toLowerCase()
        .includes(search.trim().toLowerCase()),
  )
  const available = visible
    .filter(({ op, error }) => !error && !byName.has(op.name))
    .map(({ op }) => op.name)
  const hidden = selected.length - visible.filter(({ op }) => selected.includes(op.name)).length
  const actions = (
    <>
      {openApi}
      {operations.length > 0 && (
        <button
          className={btn}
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
      )}
      {apply && (
        <button type="button" className={btn} onClick={() => fileInput.current?.click()}>
          Import operations file
        </button>
      )}
    </>
  )
  return (
    <div className="flex flex-wrap items-center gap-2">
      {apply && operations.length ? <OperationActions>{actions}</OperationActions> : actions}
      {apply && (
        <input
          type="file"
          hidden
          ref={fileInput}
          aria-label="Import operations file"
          accept=".json,application/json"
          onChange={async (e) => {
            const file = e.target.files?.[0]
            e.target.value = ''
            if (!file) return
            try {
              setError('')
              if (file.size > 32 * 1024 * 1024)
                throw Error('Choose a definition file up to 32 MiB.')
              select([])
              setOnly(false)
              setSearch('')
              const source = await file.text()
              if (
                /^\s*(?:openapi|swagger)\s*:/m.test(source) ||
                /^\s*\{[^{}]*"(openapi|swagger)"\s*:/.test(source)
              )
                throw Error('Choose Import OpenAPI / Swagger for an API definition.')
              setIncoming(readOperations(source))
              setFilename(file.name)
            } catch (err) {
              setError(String(err))
            }
          }}
        />
      )}
      {error && <p role="alert">{error}</p>}
      {incoming && apply && (
        <Modal
          size="wide"
          title="Review operation changes"
          description={filename}
          onClose={() => setIncoming(null)}
          footer={
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p role="status">
                Add {additions.length} · Update {replacements.size} · {hidden} hidden · {count}/200
              </p>
              <button
                className={primary}
                disabled={!selected.length || count > 200}
                onClick={() => {
                  apply(
                    [
                      ...operations.map((op) =>
                        replacements.has(op.name) ? { ...op, ...replacements.get(op.name) } : op,
                      ),
                      ...additions,
                    ],
                    `${additions.length} added · ${replacements.size} updated`,
                  )
                  setIncoming(null)
                }}
              >
                Apply to upstream draft
              </button>
            </div>
          }
        >
          <p>
            Match by tool name. Destination-only operations, connection settings and operation
            headers are kept.
          </p>
          <p>
            Add ({newOps.length}) · Update ({updates.length}) · Unchanged:{' '}
            {incoming.length - newOps.length - updates.length} · Errors:{' '}
            {reviews.filter((r) => r.error).length}
          </p>
          <input
            className={input}
            aria-label="Search operation changes"
            placeholder="Search tool, method or path"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          <div className="flex flex-wrap items-center gap-3">
            <button
              className={btn}
              disabled={!available.length}
              onClick={() => select([...new Set([...selected, ...available])])}
            >
              Select new ({available.length})
            </button>
            <button className={btn} onClick={() => select([])}>
              Clear selection
            </button>
            <label>
              <input type="checkbox" checked={only} onChange={(e) => setOnly(e.target.checked)} />{' '}
              Selected only
            </label>
          </div>
          {visible.map((r) => r.row(selected))}
          {!visible.length && <p>No matching changes.</p>}
          {!only && (
            <details>
              <summary>Unchanged operations</summary>
              {incoming
                .filter(
                  (op) =>
                    !reviews.some((r) => r.op === op) &&
                    op.name.toLowerCase().includes(search.trim().toLowerCase()),
                )
                .map((op) => (
                  <p key={op.name}>{op.name}</p>
                ))}
            </details>
          )}
          {count > 200 && <p role="alert">The resulting upstream exceeds 200 operations.</p>}
        </Modal>
      )}
    </div>
  )
}
