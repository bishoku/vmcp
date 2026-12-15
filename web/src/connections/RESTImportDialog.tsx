import { inputCounts, returnedSummary } from './rest-operation-summary'
import { restToolPreview } from './rest-tool-preview'
import { importResolution } from './import-diagnostics'
import Select from '../Select'
import { useMemo, useState, type ReactNode } from 'react'
import { api, ApiError, type RESTImportResult, type RESTOperation } from '../api'
import { FormField } from '../FormField'
import { Checkbox } from '../SelectionControls'
import { SearchField } from '../SearchControls'
import { ErrorBox, Modal } from '../ui'
import { useOperation, useUnsaved } from '../interaction'
import { discardConfirmation, useConfirm } from '../confirmation'
import { btn, input, primary } from '../styles'

const maxBytes = 5 * 1024 * 1024
const size = (text: string) => new TextEncoder().encode(text).length
/** Appends only selected operations; the enclosing upstream draft owns persistence. */
import RESTOperationEditor from './RESTOperationEditor'

export default function RESTImportDialog({
  existing,
  onApply,
  onClose,
  inline = false,
  onPreview,
}: {
  existing: RESTOperation[]
  onApply: (operations: RESTOperation[]) => void
  onClose: () => void
  inline?: boolean
  onPreview?: (operation: RESTOperation | undefined) => void
}) {
  const [filename, setFilename] = useState('')
  const [document, setDocument] = useState(''),
    [result, setResult] = useState<RESTImportResult | null>(null)
  const [repair, setRepair] = useState<{ id: string; op: RESTOperation } | null>(null)
  const [repairInvalid, setRepairInvalid] = useState(false)
  const [filter, setFilter] = useState('all')
  const [selected, setSelected] = useState<string[]>([]),
    [query, setQuery] = useState(''),
    [error, setError] = useState(''),
    [limit, setLimit] = useState(50)
  const { busy, run } = useOperation(),
    confirm = useConfirm()
  useUnsaved({ document, selected })
  const close = async () => {
    if (!busy && (!document || (await confirm(discardConfirmation)))) onClose()
  }
  const canReplace = () => !(selected.length || repair) || confirm(discardConfirmation)
  const editDocument = (value: string, name = '') => {
    setFilename(name)
    setQuery('')
    setFilter('all')
    setRepair(null)
    setDocument(value)
    setResult(null)
    setSelected([])
    setError('')
    setLimit(50)
    onPreview?.(undefined)
  }
  const analyze = () =>
    run(async () => {
      if ((selected.length || repair) && !(await canReplace())) return
      setRepair(null)
      setError('')
      setResult(null)
      setSelected([])
      onPreview?.(undefined)
      try {
        if (size(document) > maxBytes) throw Error('Use a document of 5 MiB or less.')
        if (/"format"\s*:\s*"vmcp\.rest-operations\.v1"/.test(document)) {
          try {
            if (JSON.parse(document)?.format === 'vmcp.rest-operations.v1') {
              setError('Choose Import operations file for a vMCP operations file.')
              return
            }
          } catch {
            /* Leave document diagnostics to the importer. */
          }
        }
        setResult(await api.importREST(document))
      } catch (e) {
        setError(
          e instanceof ApiError && e.errors.length
            ? e.errors.map((issue) => issue.message).join(' ')
            : e instanceof Error
              ? e.message
              : 'Unable to analyze this document.',
        )
      }
    })
  const candidates = useMemo(() => {
    const names = new Set(existing.map((o) => o.name))
    return (result?.operations ?? []).map((candidate) => {
      const operation = candidate.operation ? { ...candidate.operation } : undefined
      const already = existing.some(
        (o) => o.method === candidate.method && o.path === candidate.path,
      )
      let renamed = false
      if (operation) {
        const base = operation.name.slice(0, 112)
        for (let suffix = 2; names.has(operation.name); suffix++) {
          operation.name = `${base}_${suffix}`
          renamed = true
        }
        names.add(operation.name)
      }
      return { ...candidate, operation, already, renamed, originalName: candidate.operation?.name }
    })
  }, [existing, result])
  const shown = candidates
    .filter(
      (o) =>
        filter === 'all' ||
        (filter === 'available'
          ? !!o.operation && !o.errors.length && !o.already
          : filter === 'blocked'
            ? !o.operation || !!o.errors.length
            : o.already),
    )
    .filter((o) =>
      `${o.method} ${o.path} ${o.summary} ${o.tags.join(' ')} ${o.operation?.name ?? ''} ${o.errors.join(' ')}`
        .toLowerCase()
        .includes(query.toLowerCase()),
    )
  const available = shown.filter((o) => o.operation && !o.errors.length && !o.already)
  const capacity = 200 - existing.length
  const apply = () => {
    const chosen = candidates
      .filter((o) => selected.includes(o.id) && o.operation && !o.errors.length && !o.already)
      .map((o) => o.operation!)
    if (chosen.length === 0 || chosen.length > capacity) {
      setError(`Select between 1 and ${Math.max(0, capacity)} operations.`)
      return
    }
    // Selection is append-only: no imported name can replace stored secrets/overrides.
    onApply(chosen)
  }
  return (
    <ImportContainer
      dirty={!!document}
      inline={inline}
      busy={busy}
      onClose={() => void close()}
      footer={
        <div className="flex flex-wrap justify-end gap-3">
          {result && (
            <span className="mr-auto self-center text-xs break-all">
              {filename || 'Pasted definition'} · {existing.length + selected.length}/200
            </span>
          )}
          <button className={btn} disabled={busy} onClick={() => void close()}>
            Cancel import
          </button>
          <button
            className={primary}
            disabled={busy || !!repair || !selected.length || selected.length > capacity}
            onClick={apply}
          >
            Add {selected.length} to draft
          </button>
        </div>
      }
    >
      <div className="layout-stack">
        <p className="text-xs leading-relaxed text-ink-muted">
          JSON or YAML · OpenAPI 3.0/3.1 or Swagger 2.0 · up to 5 MiB. Local references are
          expanded. URLs and external references are never fetched.
        </p>
        <details open={!result || undefined}>
          <summary className="cursor-pointer text-sm font-semibold">Source definition</summary>
          <div className="mt-3 layout-stack">
            <FormField
              name="import.file"
              label="Definition file"
              hint="Loading a file only fills the definition below."
            >
              <input
                type="file"
                accept=".json,.yaml,.yml,application/json,application/yaml,text/yaml"
                disabled={busy}
                className="w-full min-w-0 text-xs"
                onChange={(e) => {
                  const file = e.target.files?.[0]
                  e.target.value = ''
                  if (!file) return
                  void run(async () => {
                    if (!(await canReplace())) return
                    try {
                      if (file.size > maxBytes) throw Error('Use a file of 5 MiB or less.')
                      editDocument(
                        new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer()),
                        file.name,
                      )
                    } catch (err) {
                      setError(err instanceof Error ? err.message : 'Unable to read this file.')
                    }
                  })
                }}
              />
            </FormField>
            <FormField
              name="import.document"
              label="OpenAPI / Swagger definition"
              hint="Paste a definition or choose a local file. Credentials and examples are not imported as settings."
            >
              <textarea
                disabled={busy}
                className={`${input} font-mono text-xs`}
                rows={8}
                value={document}
                onChange={(e) => {
                  const next = e.target.value
                  if (!selected.length && !repair) editDocument(next)
                  else
                    void run(async () => {
                      if (await canReplace()) editDocument(next)
                    })
                }}
              />
            </FormField>
            <button
              className={`${btn} self-start`}
              disabled={busy || !document.trim()}
              onClick={() => void analyze()}
            >
              {busy ? 'Analyzing…' : 'Analyze definition'}
            </button>
          </div>
        </details>
        {error && <ErrorBox>{error}</ErrorBox>}
        {result && (
          <>
            <div className="surface-inset p-4 layout-stack">
              <p className="text-sm font-medium break-words">
                {result.title || 'API definition'}{' '}
                <span className="text-xs text-ink-muted">{result.version}</span>
              </p>
              {result.warnings.map((warning, i) => (
                <p key={i} className="text-xs leading-relaxed text-ink-muted">
                  {warning}
                </p>
              ))}
              {result.servers.length > 0 && (
                <div>
                  <p className="text-xs font-medium">
                    Declared servers · verify your upstream base URL
                  </p>
                  {result.servers.map((server, i) => (
                    <p key={i} className="mt-1 break-all font-mono text-xs text-ink-muted">
                      {server}
                    </p>
                  ))}
                </div>
              )}
            </div>
            <div className="grid gap-3 sm:grid-cols-3" aria-label="Import summary">
              {[
                [
                  'Available',
                  candidates.filter((o) => o.operation && !o.errors.length && !o.already).length,
                ],
                ['Needs changes', candidates.filter((o) => !o.operation || o.errors.length).length],
                ['Already configured', candidates.filter((o) => o.already).length],
              ].map(([label, count]) => (
                <div key={label} className="surface-inset p-3">
                  <p className="text-xs text-ink-muted">{label}</p>
                  <p className="mt-1 text-xl font-semibold">{count}</p>
                </div>
              ))}
            </div>
            <label className="text-xs">
              Operation availability
              <Select
                disabled={!!repair}
                aria-label="Filter import availability"
                className={`${input} mt-2`}
                value={filter}
                onChange={(e) => {
                  setFilter(e.target.value)
                  setLimit(50)
                }}
              >
                <option value="all">All operations</option>
                <option value="available">Available</option>
                <option value="blocked">Needs changes</option>
                <option value="existing">Already configured</option>
              </Select>
            </label>
            <SearchField
              disabled={!!repair}
              label="Search import operations"
              value={query}
              onChange={(value) => {
                setQuery(value)
                setLimit(50)
              }}
              placeholder="Method, path, tag or tool name"
            />
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p role="status" className="text-xs text-ink-muted">
                {shown.length} of {candidates.length} operations · {selected.length} selected ·{' '}
                {Math.max(0, capacity - selected.length)} slots remaining ·{' '}
                {selected.filter((id) => !shown.some((o) => o.id === id)).length} selected outside
                filter
              </p>
              <div className="flex flex-wrap gap-2">
                <button
                  className={btn}
                  disabled={!available.length}
                  onClick={() => {
                    const ids = [...new Set([...selected, ...available.map((o) => o.id)])]
                    if (ids.length > capacity) {
                      setError(
                        `Only ${Math.max(0, capacity)} slots remain. Narrow the search or select fewer operations.`,
                      )
                      return
                    }
                    setSelected(ids)
                    setError('')
                  }}
                >
                  Select available results ({available.length})
                </button>
                <button className={btn} disabled={!selected.length} onClick={() => setSelected([])}>
                  Clear selection
                </button>
              </div>
            </div>
            <div className="layout-stack">
              {shown.slice(0, limit).map((candidate) => {
                const checked = selected.includes(candidate.id),
                  disabled =
                    !candidate.operation ||
                    candidate.errors.length > 0 ||
                    candidate.already ||
                    (!checked && selected.length >= capacity)
                const reason = candidate.errors.length
                  ? candidate.errors.join(' ')
                  : !candidate.operation
                    ? 'No compatible operation could be generated.'
                    : candidate.already
                      ? 'Already configured. Edit the existing operation to change it.'
                      : !checked && selected.length >= capacity
                        ? 'The upstream operation limit has been reached. Remove operations or clear a selection.'
                        : ''
                return (
                  <div key={candidate.id} className="surface-inset p-3 layout-stack">
                    <Checkbox
                      className="break-all"
                      label={candidate.id}
                      checked={checked}
                      disabled={disabled}
                      description={
                        <>
                          {candidate.summary || candidate.tags.join(' · ')}
                          {reason && (
                            <span className="mt-1 block font-medium text-amber-800">
                              Cannot select: {reason}
                            </span>
                          )}
                        </>
                      }
                      onChange={(e) => {
                        setSelected((ids) =>
                          e.target.checked
                            ? [...ids, candidate.id]
                            : ids.filter((id) => id !== candidate.id),
                        )
                        onPreview?.(candidate.operation)
                      }}
                    />
                    {candidate.operation && (
                      <p className="break-all font-mono text-xs text-ink-muted">
                        Tool: {candidate.operation.name}
                        {candidate.renamed
                          ? ' · renamed to preserve an existing tool (' +
                            candidate.originalName +
                            ' → ' +
                            candidate.operation.name +
                            ')'
                          : ''}
                      </p>
                    )}
                    {candidate.already && (
                      <p className="text-xs text-ink-muted">
                        Already configured. Edit the existing operation to change it.
                      </p>
                    )}
                    {candidate.operation && (
                      <p className="text-xs">
                        {inputCounts(candidate.operation)} ·{' '}
                        {returnedSummary(candidate.operation).split(' · ')[0]}
                      </p>
                    )}
                    {(candidate.repairDraft || (candidate.operation && !candidate.errors.length)) &&
                      !candidate.already &&
                      (repair?.id === candidate.id ? (
                        <div className="layout-stack">
                          <RESTOperationEditor
                            index={existing.length}
                            operation={repair.op}
                            names={[...existing.map((o) => o.name), repair.op.name]}
                            onInvalidChange={setRepairInvalid}
                            onChange={(op) => setRepair({ ...repair, op })}
                          />
                          <button
                            className={primary}
                            disabled={
                              repairInvalid || !repair.op.name || !repair.op.path.startsWith('/')
                            }
                            onClick={() => {
                              setResult(
                                (previous) =>
                                  previous && {
                                    ...previous,
                                    operations: previous.operations.map((item) =>
                                      item.id === repair.id
                                        ? {
                                            ...item,
                                            operation: repair.op,
                                            repairDraft: undefined,
                                            errors: [],
                                            warnings: [
                                              ...item.warnings,
                                              'Manually reviewed. Save validates this definition.',
                                            ],
                                          }
                                        : item,
                                    ),
                                  },
                              )
                              setRepair(null)
                            }}
                          >
                            Accept reviewed definition
                          </button>
                          <button className={btn} onClick={() => setRepair(null)}>
                            Cancel repair
                          </button>
                        </div>
                      ) : (
                        <button
                          className={btn}
                          disabled={!!repair}
                          onClick={() => {
                            setRepairInvalid(false)
                            setRepair({
                              id: candidate.id,
                              op: structuredClone(candidate.repairDraft ?? candidate.operation!),
                            })
                          }}
                        >
                          {candidate.repairDraft
                            ? 'Repair operation'
                            : 'Review operation and returned fields'}
                        </button>
                      ))}
                    {candidate.errors.map((reason, i) => (
                      <div
                        key={i}
                        className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs text-amber-900"
                      >
                        <p className="font-semibold">How to resolve</p>
                        <p className="mt-1 leading-relaxed">{importResolution(reason)}</p>
                      </div>
                    ))}
                    {!reason && (
                      <p className="text-xs text-green-700">
                        Available · select to include in this import.
                      </p>
                    )}
                    {candidate.warnings.map((warning, i) => (
                      <p key={i} className="break-words text-xs text-amber-800">
                        {warning}
                      </p>
                    ))}
                    {candidate.operation &&
                      (onPreview ? (
                        <button
                          className={`${btn} self-start`}
                          onClick={() => onPreview(candidate.operation)}
                        >
                          Preview {candidate.operation.name}
                        </button>
                      ) : (
                        <OperationPreview operation={candidate.operation} />
                      ))}
                  </div>
                )
              })}
              {shown.length === 0 && (
                <p className="text-sm text-ink-muted">No operations match this search.</p>
              )}
            </div>
            <>
              {shown.length > limit && (
                <button className={`${btn} self-start`} onClick={() => setLimit((n) => n + 50)}>
                  Show more operations
                </button>
              )}
            </>
            <p className="text-xs leading-relaxed text-ink-muted">
              Adding operations only changes the draft. Review tool names, descriptions and
              request/response schemas in the operation editor, then use the main Save action to
              publish them. Existing operations and security settings are preserved.
            </p>
          </>
        )}
      </div>
    </ImportContainer>
  )
}

function ImportContainer({
  dirty,
  inline,
  busy,
  onClose,
  footer,
  children,
}: {
  inline: boolean
  dirty: boolean
  busy: boolean
  onClose: () => void
  footer: ReactNode
  children: ReactNode
}) {
  const description =
    'Analyze a definition, select operations, then add them to your upstream draft.'
  if (!inline)
    return (
      <Modal
        hasUnsavedChanges={dirty}
        title="Import OpenAPI / Swagger"
        size="wide"
        busy={busy}
        onClose={onClose}
        description={description}
        footer={footer}
      >
        {children}
      </Modal>
    )
  return (
    <section aria-label="Import OpenAPI / Swagger" className="surface-card min-w-0">
      <div className="panel-header border-b border-line">
        <h3 className="panel-title">Import OpenAPI / Swagger</h3>
        <p className="panel-description">{description}</p>
      </div>
      <div className="panel-body">{children}</div>
      <div className="panel-footer border-t border-line flex flex-wrap justify-end gap-2">
        {footer}
      </div>
    </section>
  )
}

function OperationPreview({ operation }: { operation: RESTOperation }) {
  const [open, setOpen] = useState(false)
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary className="cursor-pointer text-xs font-medium">Preview tool definition</summary>
      {open && (
        <>
          <p className="text-sm">{operation.description}</p>
          <p className="text-xs">{returnedSummary(operation)}</p>
          <pre className="mt-2 whitespace-pre-wrap break-all font-mono text-xs text-ink-muted">
            {JSON.stringify(restToolPreview(operation), null, 2)}
          </pre>
        </>
      )}
    </details>
  )
}
