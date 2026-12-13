import { useState } from 'react'
import { Link } from 'react-router-dom'
import { SearchField } from '../SearchControls'
import { btn } from '../styles'
import { DataTable } from '../DataTable'
import { pageSize, pageStart } from '../list-page'
import ListPage from '../ListPage'
import { approvalLabel } from '../ownership/grants'
import { serverPath } from './model'
import { fields, type Option, type Selection, type pathBlocks } from './explore'

export function ExploreConnections({
  options,
  selection,
  apply,
}: {
  options: Option[]
  selection: Selection
  apply: (value: Selection) => void
}) {
  const [text, setText] = useState('')
  const needle = text.trim().toLowerCase()
  const groups = new Map<string, Option[]>()
  if (needle)
    for (const option of options) {
      if (!(option.group + ' ' + option.label).toLowerCase().includes(needle)) continue
      const group = groups.get(option.group) ?? []
      group.push(option)
      groups.set(option.group, group)
    }
  const active = fields.filter((k) => selection[k])
  return (
    <section className="surface-card panel-body space-y-3" aria-label="Explore connections">
      <SearchField
        visibleLabel
        label="Find a connection"
        placeholder="Upstream, tool, alias, virtual server or identity"
        value={text}
        onChange={setText}
      />
      {needle && (
        <div className="max-h-72 overflow-auto space-y-3">
          {!groups.size && <p role="status">No matching configuration in the visible inventory.</p>}
          {[...groups].map(([name, items]) => (
            <div key={name}>
              <h3 className="text-xs text-ink-muted">
                {name} ({items.length})
              </h3>
              <div className="flex gap-2 flex-wrap">
                {items.slice(0, 30).map((o) => (
                  <button
                    type="button"
                    key={JSON.stringify(o.value)}
                    className={btn + ' break-all'}
                    onClick={() => {
                      const next = { ...selection, ...o.value }
                      if (o.value.server && !o.value.alias) delete next.alias
                      if (o.value.upstream && !o.value.tool) delete next.tool
                      apply(next)
                      setText('')
                    }}
                  >
                    {o.label}
                  </button>
                ))}
              </div>
              {items.length > 30 && <p>Refine your search to see more results.</p>}
            </div>
          ))}
        </div>
      )}
      {active.length > 0 && (
        <div className="flex flex-wrap gap-2">
          {active.map((k) => {
            const label =
              k === 'source'
                ? options.find((o) => o.value.source === selection.source)?.label
                : selection[k]
            return (
              <button
                key={k}
                className={btn + ' break-all'}
                onClick={() => {
                  const next = { ...selection }
                  delete next[k]
                  if (k === 'upstream') delete next.tool
                  if (k === 'server') delete next.alias
                  apply(next)
                }}
              >
                {k} · {label ?? 'Unavailable'} ×
              </button>
            )
          })}
          <button
            className={btn}
            onClick={() => {
              setText('')
              apply({})
            }}
          >
            Clear selection
          </button>
        </div>
      )}
    </section>
  )
}

export function DirectPaths({
  blocks,
  partial,
}: {
  blocks: ReturnType<typeof pathBlocks>
  partial: boolean
}) {
  const [page, setPage] = useState(0)
  const total = blocks.reduce((n, b) => n + Math.max(1, b.access.length), 0)
  const start = pageStart(page, total)
  const rows = []
  let offset = 0
  for (const block of blocks) {
    const n = Math.max(1, block.access.length)
    for (let i = Math.max(0, start - offset); i < Math.min(n, start + pageSize - offset); i++) {
      rows.push({ ...block, source: block.access[i] })
    }
    offset += n
    if (offset >= start + pageSize) break
  }
  return (
    <section aria-label="Direct tool paths" className="surface-card overflow-hidden">
      <div className="panel-body">
        <h2 className="section-title">Direct tool paths</h2>
        <p className="text-sm text-ink-muted">
          Saved selections only. Access depends on approval, identity and runtime checks.
        </p>
        <ListPage label="paths" matched={total} total={total} start={start} onPage={setPage} />
      </div>
      {total === 0 ? (
        <p className="panel-body">
          No visible direct tool paths. Check the relationship index for other connections.
        </p>
      ) : (
        <DataTable
          caption="Direct tool paths"
          columns={[
            'Access source',
            'Virtual server',
            'Exposed tool',
            'Upstream',
            'Original tool',
            'Policy',
            'Status',
          ]}
          primary={2}
        >
          {rows.map(({ route, tool, source }) => (
            <tr
              key={JSON.stringify([route.id, tool.exposed, source?.id])}
              className="border-t border-line text-xs [&>td]:p-3 [&>td]:break-words"
            >
              <td>
                {source ? (
                  <Link className="text-accent-700" to={source.href}>
                    {source.from} · {source.kind}
                  </Link>
                ) : partial ? (
                  'Access unknown'
                ) : (
                  'No configured source'
                )}
              </td>
              <td>
                <Link className="text-accent-700" to={serverPath(route.server, 'capabilities')}>
                  {route.server}
                </Link>
              </td>
              <td>{tool.exposed}</td>
              <td>
                <Link className="text-accent-700" to={route.href}>
                  {route.to}
                </Link>
              </td>
              <td>{tool.original}</td>
              <td>{tool.policy}</td>
              <td>
                {[
                  source?.state,
                  route.serverDisabled && !source && 'server disabled',
                  route.state,
                  tool.missing && 'Missing tool',
                  tool.approvalStatus && approvalLabel(tool.approvalStatus),
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </td>
            </tr>
          ))}
        </DataTable>
      )}
    </section>
  )
}
