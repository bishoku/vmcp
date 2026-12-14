import { metadataError, type MetadataRow } from './metadata-values'
import { useId } from 'react'
import type { Upstream, ToolSelection } from '../api'
import { btn, input } from '../styles'

export default function MetadataEditor({
  rows,
  tools,
  upstreams,
  onChange,
}: {
  rows: MetadataRow[]
  tools: ToolSelection[]
  upstreams: Upstream[]
  onChange: (rows: MetadataRow[]) => void
}) {
  const id = useId()
  const targets = [...new Set(tools.map((t) => t.upstream))].filter((slug) => {
    const u = upstreams.find((x) => x.slug === slug)
    return !u || u.kind === 'rest'
  })
  const fields = (target: string) => {
    const c = upstreams.find((u) => u.slug === target)?.callerContext
    return c?.enabled
      ? (c.namespaces?.find((g) => g.metaKey === 'vmcp/internal')?.fields ?? [])
      : []
  }
  const add = (target: string, name = '') => onChange([...rows, { target, name, value: '' }])
  return (
    <div className="panel-body space-y-4">
      <p className="text-sm text-ink-muted">
        Set values for a selected REST upstream or a composite tool’s REST dependency. Only fields
        mapped under vmcp/internal are sent. Anyone who can read this virtual server or its
        configuration export can read these values.
      </p>
      <datalist id={id}>
        {targets.map((target) => (
          <option key={target} value={target} />
        ))}
      </datalist>
      {rows.map((row, i) => {
        const update = (change: Partial<MetadataRow>) =>
          onChange(rows.map((item, j) => (i === j ? { ...item, ...change } : item)))
        const field = fields(row.target).find((f) => f.name === row.name)
        return (
          <div className="space-y-2" key={i}>
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-[1fr_1fr_2fr_auto] items-end">
              <label className="text-xs min-w-0">
                REST upstream
                <input
                  list={id}
                  className={`${input} mt-2 w-full`}
                  value={row.target}
                  onChange={(e) => update({ target: e.target.value })}
                  placeholder="Upstream slug"
                />
              </label>
              <label className="text-xs min-w-0">
                Field name
                <input
                  className={`${input} mt-2 w-full`}
                  value={row.name}
                  onChange={(e) => update({ name: e.target.value })}
                  placeholder="channelCode"
                />
              </label>
              <label className="text-xs min-w-0">
                Metadata value
                <input
                  autoComplete="off"
                  className={`${input} mt-2 w-full`}
                  value={row.value}
                  onChange={(e) => update({ value: e.target.value })}
                />
              </label>
              <button
                type="button"
                className={btn}
                onClick={() => onChange(rows.filter((_, j) => i !== j))}
              >
                Remove value
              </button>
            </div>
            <p className="text-xs text-ink-muted">
              {field
                ? `${field.header}${field.bearer ? ' · Bearer prefix added' : ''} · ${field.required ? 'Required' : 'Optional'}`
                : 'No visible active mapping. You can save this value before configuring the upstream.'}
            </p>
          </div>
        )
      })}
      <div className="flex flex-wrap gap-2">
        <button
          type="button"
          className={btn}
          onClick={() => add(targets.length === 1 ? targets[0] : '')}
        >
          Add metadata value
        </button>
        {targets.flatMap((target) =>
          fields(target)
            .filter((f) => !rows.some((row) => row.target === target && row.name === f.name))
            .map((f) => (
              <button
                key={target + '/' + f.name}
                className={btn}
                type="button"
                onClick={() => add(target, f.name)}
              >
                Add {target} / {f.name}
                {f.required ? ' (required)' : ''}
              </button>
            )),
        )}
      </div>
      {metadataError(rows) && (
        <p role="alert" className="text-sm">
          {metadataError(rows)}
        </p>
      )}
    </div>
  )
}
