import { useState } from 'react'
import { Eye, EyeOff, Plus, Trash2 } from 'lucide-react'
import type { CallerNamespace, Upstream, ToolSelection, MetadataRequirement } from '../api'
import Button from '../Button'
import Select from '../Select'
import { useConfirm } from '../confirmation'
import { input } from '../styles'
import { CopyButton } from '../ui'
import { metadataError, type MetadataRow } from './metadata-values'

function MetadataValue({
  value,
  missing,
  onChange,
}: {
  missing?: boolean
  value: string
  onChange?: (value: string) => void
}) {
  const [visible, setVisible] = useState(false)
  const label = visible ? 'Hide metadata value' : 'Show metadata value'
  return (
    <div className="flex min-w-0 items-center gap-1">
      <input
        type={visible ? 'text' : 'password'}
        data-missing={missing || undefined}
        aria-label="Metadata value"
        autoComplete="new-password"
        spellCheck={false}
        className={`${input} min-w-0 flex-1 data-[missing]:focus:ring-2 data-[missing]:focus:ring-amber-500`}
        value={value}
        readOnly={!onChange}
        onChange={(e) => onChange?.(e.target.value)}
      />
      <Button
        variant="ghost"
        iconOnly
        aria-label={label}
        title={label}
        onClick={() => setVisible(!visible)}
      >
        {visible ? (
          <EyeOff className="icon-control" aria-hidden="true" />
        ) : (
          <Eye className="icon-control" aria-hidden="true" />
        )}
      </Button>
      <CopyButton value={value} label="Copy metadata value" iconOnly />
    </div>
  )
}

const manual = ':manual'
export default function MetadataEditor({
  rows,
  tools = [],
  requirements = [],
  upstreams,
  onChange,
}: {
  rows: MetadataRow[]
  tools?: ToolSelection[]
  requirements?: MetadataRequirement[]
  upstreams: Upstream[]
  onChange?: (rows: MetadataRow[]) => void
}) {
  const confirm = useConfirm()
  const [selection, setSelection] = useState('')
  const [slug, setSlug] = useState('')
  const groups = new Map<string, MetadataRow[]>()
  for (const row of rows) {
    const group = groups.get(row.target) ?? []
    group.push(row)
    groups.set(row.target, group)
  }
  // Show suggestions without dirtying the draft or submitting untouched empty fields.
  for (const { target, fields } of requirements) {
    const group = groups.get(target) ?? []
    const required: MetadataRow[] = []
    for (const field of fields) {
      if (!field.required) continue
      const existing = group.find((row) => row.name === field.name)
      required.push(existing ?? { target, name: field.name, value: '' })
    }
    groups.set(target, [...required, ...group.filter((row) => !required.includes(row))])
  }
  const targets = [...new Set(tools.map((t) => t.upstream))].filter((target) => {
    const upstream = upstreams.find((u) => u.slug === target)
    return !groups.has(target) && (!upstream || upstream.kind === 'rest')
  })
  const hasDependencies = tools.some((tool) => {
    const upstream = upstreams.find((u) => u.slug === tool.upstream)
    return !upstream || upstream.kind === 'composite_rest'
  })
  const selected =
    (hasDependencies && selection === manual) || targets.includes(selection)
      ? selection
      : targets.length === 1
        ? targets[0]
        : ''
  const target = selected === manual ? slug.trim() : selected
  const fields = (target: string): CallerNamespace['fields'] => {
    const c = upstreams.find((u) => u.slug === target)?.callerContext
    const discovered = requirements.find((item) => item.target === target)
    const owned = c?.enabled
      ? (c.namespaces?.find((g) => g.metaKey === 'vmcp/internal')?.fields ?? [])
      : []
    return owned.length ? owned : (discovered?.fields ?? [])
  }
  const add = (target: string, name = '') => {
    const blank = name && rows.find((row) => row.target === target && !row.name && !row.value)
    if (blank) onChange?.(rows.map((row) => (row === blank ? { ...row, name } : row)))
    else onChange?.([...rows, { target, name, value: '' }])
  }
  const error = metadataError(rows)
  return (
    <div className={onChange ? 'space-y-4' : 'panel-body space-y-4'}>
      <p className="text-xs text-ink-muted">
        Only fields mapped in Virtual server metadata on the upstream are sent. Masking is visual
        only. Anyone with access to this virtual server or its configuration export can read the
        values.
      </p>
      {onChange && !targets.length && !hasDependencies && !groups.size && (
        <p className="text-sm text-ink-muted">Select a REST or composite tool to add metadata.</p>
      )}
      {onChange && (targets.length > 0 || hasDependencies) && (
        <div className="flex flex-wrap items-end gap-2">
          <label className="min-w-0 flex-[1_1_14rem] text-xs">
            REST upstream
            <Select
              aria-label="REST upstream"
              value={selected}
              className={`${input} mt-1`}
              onChange={(e) => setSelection(e.target.value)}
            >
              <option disabled value="">
                Select an upstream
              </option>
              {targets.map((t) => (
                <option key={t} value={t}>
                  {t}
                </option>
              ))}
              {hasDependencies && <option value={manual}>Enter dependency slug…</option>}
            </Select>
          </label>
          {selected === manual && (
            <label className="min-w-0 flex-[1_1_12rem] text-xs">
              REST dependency slug
              <input
                className={`${input} mt-1`}
                value={slug}
                onChange={(e) => setSlug(e.target.value)}
              />
            </label>
          )}
          <Button
            disabled={!target || groups.has(target)}
            onClick={() => {
              add(target)
              setSelection('')
              setSlug('')
            }}
          >
            <Plus aria-hidden="true" className="icon-control" />
            Add upstream
          </Button>
        </div>
      )}
      {[...groups].map(([target, group]) => {
        const mappings = fields(target)
        const suggestions = mappings.filter((f) => !group.some((row) => row.name === f.name))
        return (
          <section
            key={target}
            aria-label={`Metadata for ${target}`}
            className="@container rounded-xl border border-line bg-surface"
          >
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-3 py-2">
              <h3 className="min-w-0 break-all text-sm font-semibold">{target}</h3>
              {onChange && (
                <Button variant="ghost" disabled={group.length >= 16} onClick={() => add(target)}>
                  <Plus aria-hidden="true" className="icon-control" /> Add field
                </Button>
              )}
            </div>
            <div className="space-y-2 p-3">
              {group.map((row, i) => {
                const update = (patch: Partial<MetadataRow>) =>
                  onChange?.(
                    rows.includes(row)
                      ? rows.map((item) => (item === row ? { ...item, ...patch } : item))
                      : [...rows, { ...row, ...patch }],
                  )
                const field = mappings.find((f) => f.name === row.name)
                const heading = i === 0 ? 'mb-1 block' : 'mb-1 block @min-[32rem]:sr-only'
                return (
                  <div
                    key={`${group.length}-${i}`}
                    className="grid gap-x-3 gap-y-1 text-xs @min-[32rem]:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]"
                  >
                    <label className="min-w-0">
                      <span className={heading}>Field name</span>
                      <input
                        className={input}
                        placeholder="channelCode"
                        readOnly={!onChange || field?.required === true}
                        value={row.name}
                        onChange={(e) => update({ name: e.target.value })}
                      />
                    </label>
                    <div className="min-w-0">
                      <span className={heading}>Metadata value</span>
                      <div className="flex items-center gap-1">
                        <div className="min-w-0 flex-1">
                          <MetadataValue
                            missing={!!field?.required && !row.value}
                            value={row.value}
                            onChange={onChange ? (value) => update({ value }) : undefined}
                          />
                        </div>
                        {onChange && rows.includes(row) && (
                          <Button
                            iconOnly
                            variant="ghost"
                            aria-label="Remove value"
                            title="Remove value"
                            onClick={async () => {
                              if (
                                await confirm({
                                  title: 'Remove metadata value?',
                                  description: `Remove “${row.name || 'Field ' + (i + 1)}” from “${target}” in this draft?`,
                                  confirmLabel: 'Remove value',
                                })
                              ) {
                                onChange(rows.filter((item) => item !== row))
                              }
                            }}
                          >
                            <Trash2 className="icon-control" aria-hidden="true" />
                          </Button>
                        )}
                      </div>
                    </div>
                    {mappings.length > 0 && (
                      <p className="col-span-full break-all text-ink-muted">
                        {field
                          ? `${field.header ? field.header + ' · ' : ''}${field.bearer ? 'Bearer prefix added · ' : ''}${field.required ? 'Required' : 'Optional'}`
                          : 'No visible active mapping.'}
                      </p>
                    )}
                  </div>
                )
              })}
              {onChange && !mappings.length && (
                <p className="text-xs text-ink-muted">
                  No visible active mapping. You can save fields before configuring the upstream.
                </p>
              )}
              {onChange && suggestions.length > 0 && (
                <div className="flex flex-wrap gap-2">
                  {suggestions.map((f) => (
                    <Button
                      key={f.name}
                      disabled={group.length >= 16}
                      onClick={() => add(target, f.name)}
                    >
                      Add {f.name}
                      {f.required ? ' (required)' : ''}
                    </Button>
                  ))}
                </div>
              )}
            </div>
          </section>
        )
      })}
      {onChange && error && (
        <p role="alert" className="text-sm">
          {error}
        </p>
      )}
    </div>
  )
}
