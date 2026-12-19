import GuidanceRename from './GuidanceRename'
import TextField from './GuidanceTextField'
import GuidanceItem from './GuidanceItemEditor'
import { useState } from 'react'
import { FileText, MessageSquare, Plus, Trash2 } from 'lucide-react'
import {
  type Guidance,
  type GuidancePrompt,
  type GuidanceResource,
  type ToolSelection,
  type CatalogSelection,
} from './api'
import GuidancePreview from './GuidancePreview'
import { FormField, FormGroup } from './FormField'
import Select from './Select'
import { Modal } from './ui'
import { EmptyState } from './Feedback'
import { TagBadge } from './Badge'
import { btn, primary, input } from './styles'
import { useConfirm, discardConfirmation } from './confirmation'
import {
  normalizeGuidance,
  renderGuidance,
  guidanceError,
  textError,
  usages,
  duplicatePrompt,
  renameReference,
} from './guidance'
export default function GuidanceEditor({
  value,
  onChange,
  tools,
  catalog = [],
}: {
  value?: Guidance
  onChange?: (g: Guidance) => void
  tools: ToolSelection[]
  catalog?: CatalogSelection[]
}) {
  const g = normalizeGuidance(value)
  const [item, setItem] = useState<
    | {
        kind: 'resource'
        index: number
        value: GuidanceResource
      }
    | {
        kind: 'prompt'
        index: number
        value: GuidancePrompt
      }
    | null
  >(null)
  const [preview, setPreview] = useState(false)
  const [instructions, setInstructions] = useState<Guidance | null>(null)
  const [tab, setTab] = useState<'resources' | 'prompts'>(
    g.prompts.length && !g.resources.length ? 'prompts' : 'resources',
  )
  const [filters, setFilters] = useState({
    resources: { query: '', status: '' },
    prompts: { query: '', status: '' },
  })
  const filter = filters[tab]
  const visible = (v: GuidancePrompt | GuidanceResource) =>
    (!filter.status || String(v.enabled) === filter.status) &&
    [v.name, v.title, v.description]
      .join(' ')
      .toLowerCase()
      .includes(filter.query.toLowerCase().trim())
  const empty = !g.resources.length && !g.prompts.length
  const error = guidanceError(g, tools)
  const dirty =
    !!instructions &&
    (instructions.instructions !== g.instructions ||
      instructions.toolReferences !== g.toolReferences)
  const close = async () => {
    if (!dirty || (await confirm(discardConfirmation))) setInstructions(null)
  }

  const review = (target: string) => {
    if (target === 'Server instructions') {
      setInstructions(g)
      return
    }
    const resource = g.resources.findIndex((r) => 'Resource ' + r.name === target)
    if (resource >= 0) {
      setItem({ kind: 'resource', index: resource, value: g.resources[resource] })
      return
    }
    const prompt = g.prompts.findIndex((p) => 'Prompt ' + p.name === target)
    if (prompt >= 0) setItem({ kind: 'prompt', index: prompt, value: g.prompts[prompt] })
  }
  const confirm = useConfirm()
  const change = (p: Partial<Guidance>) => onChange?.({ ...g, ...p })
  const nextReference = () => {
    let n = 1
    while (g.toolReferences.some((r) => r.key === `tool${n}`)) n++
    return `tool${n}`
  }
  const remove = async (kind: 'resources' | 'prompts', index: number) => {
    if (
      await confirm({
        title: 'Remove guidance?',
        description:
          'This removes the item from your draft. Save the virtual server to publish the change.',
        confirmLabel: 'Remove',
        tone: 'danger',
      })
    )
      change({ [kind]: g[kind].filter((_, i) => i !== index) })
  }
  return (
    <FormGroup name="guidance" label="Agent guidance">
      <div className="space-y-5">
        <div className="flex flex-wrap gap-3 items-center justify-between">
          <p className="text-sm text-ink-muted">
            Optional content for clients connecting to this server.
          </p>
          <button type="button" className={btn} onClick={() => setPreview(true)}>
            Agent preview
          </button>
        </div>
        {preview && (
          <GuidancePreview
            g={g}
            tools={tools}
            catalog={catalog}
            draft={!!onChange}
            onClose={() => setPreview(false)}
          />
        )}
        <section className="surface-inset p-4 space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="section-title">Server instructions</h3>
            <button type="button" className={btn} onClick={() => setInstructions(g)}>
              {onChange
                ? g.instructions
                  ? 'Edit instructions'
                  : 'Add instructions'
                : 'View instructions'}
            </button>
          </div>
          <p className="text-xs text-ink-muted">
            Sent at initialization. Reconnect to receive changes.
          </p>
          {g.instructions && (
            <p className="line-clamp-3 whitespace-pre-wrap break-words text-sm">{g.instructions}</p>
          )}
        </section>
        {instructions && (
          <Modal
            title="Server instructions"
            size="wide"
            hasUnsavedChanges={dirty}
            onClose={() => void close()}
            footer={
              <>
                <button type="button" className={btn} onClick={() => void close()}>
                  {onChange ? 'Cancel' : 'Close'}
                </button>
                {onChange && (
                  <button
                    type="button"
                    className={btn}
                    disabled={
                      Array.from(instructions.instructions).length > 4000 ||
                      !!textError(instructions.instructions, instructions.toolReferences)
                    }
                    onClick={() => {
                      onChange(instructions)
                      setInstructions(null)
                    }}
                  >
                    Apply to draft
                  </button>
                )}
              </>
            }
          >
            <TextField
              label="Instructions"
              name="guidance.instructions"
              value={instructions.instructions}
              tools={tools}
              guidance={instructions}
              resources
              setRefs={(toolReferences) =>
                setInstructions((prev) => prev && { ...prev, toolReferences })
              }
              onChange={
                onChange
                  ? (text) => setInstructions((prev) => prev && { ...prev, instructions: text })
                  : undefined
              }
            />
            <p className="my-2 text-xs text-ink-muted">
              {Array.from(instructions.instructions).length} / 4,000 characters · Use a resource for
              longer reference material.
            </p>
            <h3 className="section-title">Preview</h3>
            <pre className="surface-inset whitespace-pre-wrap break-words p-4 text-sm">
              {renderGuidance(instructions.instructions, instructions, tools)}
            </pre>
          </Modal>
        )}
        {error && (
          <p role="alert" className="text-sm text-red-700 break-words">
            {error}
          </p>
        )}
        {!empty && (
          <div className="flex flex-wrap gap-2 border-b border-line pb-3">
            {(['resources', 'prompts'] as const).map((k) => (
              <button
                key={k}
                type="button"
                aria-pressed={tab === k}
                className={tab === k ? primary : btn}
                onClick={() => setTab(k)}
              >
                {k === 'resources' ? 'Resources' : 'Prompts'} ({g[k].length})
              </button>
            ))}
          </div>
        )}
        {(g[tab].length > 10 || filter.query || filter.status) && (
          <div className="grid gap-2 sm:grid-cols-2">
            <input
              className={input}
              aria-label="Search guidance"
              placeholder="Search by name or description"
              value={filter.query}
              onChange={(e) =>
                setFilters({ ...filters, [tab]: { ...filter, query: e.target.value } })
              }
            />
            <Select
              aria-label="Filter status"
              value={filter.status}
              onChange={(e) =>
                setFilters({ ...filters, [tab]: { ...filter, status: e.target.value } })
              }
            >
              <option value="">All statuses</option>
              <option value="true">Enabled</option>
              <option value="false">Disabled</option>
            </Select>
          </div>
        )}
        {(empty || tab === 'resources') && (
          <section className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h3 className="section-title">Local resources</h3>
              {onChange && (
                <button
                  type="button"
                  className={btn}
                  disabled={g.resources.length >= 100}
                  onClick={() =>
                    setItem({
                      kind: 'resource',
                      index: -1,
                      value: {
                        name: '',
                        title: '',
                        description: '',
                        enabled: true,
                        mimeType: 'text/markdown',
                        text: '',
                      },
                    })
                  }
                >
                  <Plus className="icon-inline" aria-hidden="true" />
                  Add resource
                </button>
              )}
            </div>
            {!g.resources.length ? (
              <EmptyState
                title="No local resources"
                description="Add workflow guides or reference material without requiring an upstream server."
              />
            ) : (
              g.resources.map(
                (r, i) =>
                  visible(r) && (
                    <div key={i} className="surface-inset flex flex-wrap items-center gap-3 p-4">
                      <FileText aria-hidden="true" className="icon-control text-accent-700" />
                      <div className="min-w-0 flex-1">
                        <p className="text-sm font-medium break-words">{r.title || r.name}</p>
                        <p className="line-clamp-2 text-xs text-ink-muted">
                          {r.description || r.text}
                        </p>
                        <p className="mt-1 break-all font-mono text-xs text-ink-muted">
                          vmcp://guidance/resource/{r.name}
                        </p>
                      </div>
                      <TagBadge label={r.enabled ? 'Local · Enabled' : 'Local · Disabled'} />
                      <button
                        type="button"
                        className={btn}
                        onClick={() =>
                          setItem({ kind: 'resource', index: i, value: structuredClone(r) })
                        }
                      >
                        {onChange ? 'Edit' : 'View'} resource
                      </button>
                      {onChange && (
                        <button
                          type="button"
                          className={btn}
                          aria-label={`Remove resource ${r.name}`}
                          onClick={() => void remove('resources', i)}
                        >
                          <Trash2 aria-hidden="true" className="icon-control" />
                        </button>
                      )}
                    </div>
                  ),
              )
            )}
          </section>
        )}
        {(empty || tab === 'prompts') && (
          <section className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h3 className="section-title">Local prompts</h3>
              {onChange && (
                <button
                  type="button"
                  className={btn}
                  disabled={g.prompts.length >= 100}
                  onClick={() =>
                    setItem({
                      kind: 'prompt',
                      index: -1,
                      value: {
                        name: '',
                        title: '',
                        description: '',
                        enabled: true,
                        arguments: [],
                        messages: [{ role: 'user', text: '' }],
                      },
                    })
                  }
                >
                  <Plus className="icon-inline" aria-hidden="true" />
                  Add prompt
                </button>
              )}
            </div>
            {!g.prompts.length ? (
              <EmptyState
                title="No local prompts"
                description="Describe a reusable workflow with optional arguments. Prompts provide guidance; they do not execute tools."
              />
            ) : (
              g.prompts.map(
                (p, i) =>
                  visible(p) && (
                    <div key={i} className="surface-inset flex flex-wrap items-center gap-3 p-4">
                      <MessageSquare aria-hidden="true" className="icon-control text-accent-700" />
                      <div className="min-w-0 flex-1">
                        <p className="text-sm font-medium break-words">{p.title || p.name}</p>
                        <p className="line-clamp-2 text-xs text-ink-muted">{p.description}</p>
                        <p className="mt-1 break-all font-mono text-xs text-ink-muted">
                          vmcp_local__{p.name} · {p.arguments.length} arguments
                        </p>
                      </div>
                      <TagBadge label={p.enabled ? 'Local · Enabled' : 'Local · Disabled'} />
                      <button
                        type="button"
                        className={btn}
                        onClick={() =>
                          setItem({ kind: 'prompt', index: i, value: structuredClone(p) })
                        }
                      >
                        {onChange ? 'Edit' : 'View'} prompt
                      </button>
                      {onChange && (
                        <button
                          type="button"
                          className={btn}
                          disabled={g.prompts.length >= 100}
                          onClick={() =>
                            setItem({ kind: 'prompt', index: -1, value: duplicatePrompt(p, g) })
                          }
                        >
                          Duplicate
                        </button>
                      )}
                      {onChange && (
                        <button
                          type="button"
                          className={btn}
                          aria-label={`Remove prompt ${p.name}`}
                          onClick={() => void remove('prompts', i)}
                        >
                          <Trash2 aria-hidden="true" className="icon-control" />
                        </button>
                      )}
                    </div>
                  ),
              )
            )}
          </section>
        )}
        {g[tab].length > 0 && !g[tab].some(visible) && <p>No matching items.</p>}
        <details className="border-t border-line pt-3">
          <summary className="cursor-pointer text-sm font-medium">
            Advanced · Tool references ({g.toolReferences.length})
          </summary>
          <section className="space-y-3">
            <div>
              <p className="mt-1 text-xs text-ink-muted">
                Use {'{{tool:key}}'} in instructions and content. References follow the selected
                tool’s published name when its alias changes. Content depending on unavailable or
                policy-hidden tools is not published.
              </p>
            </div>
            {g.toolReferences.map((r, i) => {
              const used = usages(g, r.key)
              return (
                <div key={i} className="grid items-end gap-3 sm:grid-cols-[1fr_2fr_auto]">
                  <div className="space-y-2">
                    <FormField
                      name={`guidance.toolReferences.${i}.key`}
                      label="Reference key"
                      hint={used.length ? undefined : 'Unused'}
                    >
                      <input
                        className={input}
                        value={r.key}
                        readOnly={!onChange || !!used.length}
                        onChange={(e) =>
                          change({
                            toolReferences: g.toolReferences.map((a, j) =>
                              j === i ? { ...a, key: e.target.value } : a,
                            ),
                          })
                        }
                      />
                    </FormField>
                    {used.length > 0 && (
                      <details>
                        <summary className="cursor-pointer text-xs">
                          Review uses ({used.length})
                        </summary>
                        {used.map((target) => (
                          <button
                            type="button"
                            className="block text-left break-all text-xs text-accent-700 underline py-1"
                            key={target}
                            onClick={() => review(target)}
                          >
                            {target}
                          </button>
                        ))}
                      </details>
                    )}
                    {used.length > 0 && onChange && (
                      <GuidanceRename
                        name={r.key}
                        usage={used.join(', ')}
                        taken={g.toolReferences.map((a) => a.key)}
                        onRename={(next) => onChange(renameReference(g, r.key, next))}
                      />
                    )}
                  </div>
                  <FormField name={`guidance.toolReferences.${i}.tool`} label="Selected tool">
                    <Select
                      className={input}
                      disabled={!onChange}
                      value={`${r.upstream}\0${r.tool}`}
                      onChange={async (e) => {
                        const [upstream, tool] = e.target.value.split('\0')

                        if (
                          used.length &&
                          !(await confirm({
                            title: 'Change referenced tool?',
                            description: used.join(', '),
                            confirmLabel: 'Change tool',
                          }))
                        )
                          return
                        change({
                          toolReferences: g.toolReferences.map((a, j) =>
                            j === i ? { ...a, upstream, tool } : a,
                          ),
                        })
                      }}
                    >
                      {!tools.some((t) => t.upstream === r.upstream && t.tool === r.tool) && (
                        <option value={`${r.upstream}\0${r.tool}`}>
                          Unavailable: {r.upstream} / {r.tool}
                        </option>
                      )}
                      {tools.map((t) => (
                        <option key={`${t.upstream}\0${t.tool}`} value={`${t.upstream}\0${t.tool}`}>
                          {t.alias || `${t.upstream}__${t.tool}`}
                        </option>
                      ))}
                    </Select>
                  </FormField>
                  {onChange && (
                    <button
                      type="button"
                      className={btn}
                      disabled={!!used.length}
                      aria-label={`Remove reference ${r.key}`}
                      onClick={() =>
                        change({ toolReferences: g.toolReferences.filter((_, j) => i !== j) })
                      }
                    >
                      <Trash2 className="icon-control" aria-hidden="true" />
                    </button>
                  )}
                </div>
              )
            })}
            {onChange && (
              <button
                type="button"
                className={btn}
                disabled={!tools.length || g.toolReferences.length >= 100}
                onClick={() =>
                  change({
                    toolReferences: [
                      ...g.toolReferences,
                      { key: nextReference(), upstream: tools[0].upstream, tool: tools[0].tool },
                    ],
                  })
                }
              >
                <Plus className="icon-inline" aria-hidden="true" />
                Add tool reference
              </button>
            )}
          </section>
        </details>
        {onChange && (
          <p className="text-xs text-ink-muted">
            Save the virtual server to publish draft changes.
          </p>
        )}
        {item && (
          <GuidanceItem
            key={`${item.kind}:${item.index}`}
            item={item}
            catalog={catalog}
            guidance={g}
            tools={tools}
            readOnly={!onChange}
            onClose={() => setItem(null)}
            onApply={(v, toolReferences) => {
              setTab(item.kind === 'resource' ? 'resources' : 'prompts')
              if (item.kind === 'resource')
                change({
                  toolReferences,
                  resources:
                    item.index < 0
                      ? [...g.resources, v as GuidanceResource]
                      : g.resources.map((r, i) => (i === item.index ? (v as GuidanceResource) : r)),
                })
              else
                change({
                  toolReferences,
                  prompts:
                    item.index < 0
                      ? [...g.prompts, v as GuidancePrompt]
                      : g.prompts.map((p, i) => (i === item.index ? (v as GuidancePrompt) : p)),
                })
              setItem(null)
            }}
          />
        )}
      </div>
    </FormGroup>
  )
}
