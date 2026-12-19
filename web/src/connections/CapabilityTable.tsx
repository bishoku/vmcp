import { useState } from 'react'
import GuidanceItem from '../GuidanceItemEditor'
import { normalizeGuidance } from '../guidance'
import { btn } from '../styles'
import SelectedToolDialog from './SelectedToolDialog'
import type { VirtualServer } from '../api'
import { approvalLabel } from '../ownership/grants'
import DescriptionOverride from '../DescriptionOverride'
import { StatusBadge, TagBadge } from '../Badge'
import { DataTable } from '../DataTable'
import { useTableSort } from '../table-sorting'
import { EmptyState } from '../Feedback'
import type { Capability } from './model'
export default function CapabilityTable({
  server,
  objects,
  limit,
  start = 0,
  compact = false,
  onSort,
}: {
  server?: VirtualServer
  objects: Capability[]
  limit?: number
  start?: number
  compact?: boolean
  onSort?: () => void
}) {
  const [selected, setSelected] = useState<string>()
  const [local, setLocal] = useState<Capability>()
  const guidance = normalizeGuidance(server?.guidance)
  const kind = local?.kind === 'resource' ? 'resource' : 'prompt'
  const list = kind === 'resource' ? guidance.resources : guidance.prompts
  const index = list.findIndex((x) => x.name === local?.original)
  const sorting = useTableSort(objects, {
    Kind: (o) => o.kind,
    'Upstream / original': (o) => `${o.upstream}/${o.original}`,
    'Exposed name': (o) => o.exposed,
    Policy: (o) => o.policy,
    Discovery: (o) => (o.missing ? 'missing' : 'discovered'),
  })
  const tools = server ? sorting.rows.filter((o) => o.kind === 'tool') : []
  const position = tools.findIndex((o) => o.exposed === selected)
  return (
    <div className={compact ? 'mt-4 capability-summary' : 'mt-4'}>
      <p className="mb-3 text-xs leading-relaxed text-ink-muted">
        These are saved selections. Access also depends on discovery, approvals and invocation
        policies.
      </p>
      <DataTable
        caption="Configured capabilities"
        columns={[
          'Kind',
          'Upstream / original',
          'Exposed name',
          'Description',
          'Policy',
          'Discovery',
          ...(server ? ['Actions'] : []),
        ]}
        sorting={{
          ...sorting,
          toggle: (key) => {
            onSort?.()
            sorting.toggle(key)
          },
          select: (value) => {
            onSort?.()
            sorting.select(value)
          },
        }}
        primary={2}
      >
        {sorting.rows.slice(start, start + (limit ?? objects.length)).map((object, index) => (
          <tr
            key={JSON.stringify([object.kind, object.upstream, object.original, index])}
            className="border-t border-line hover:bg-canvas/50"
          >
            <td className="px-4 py-3">
              <TagBadge label={object.kind} />
            </td>
            <td className="break-all px-4 py-3 font-mono text-xs">
              {object.upstream} / {object.original}
            </td>
            <td className="break-all px-4 py-3 font-mono text-xs">{object.exposed}</td>
            <td className="max-w-md px-4 py-3">
              {object.source === 'local' ? (
                <p className="line-clamp-3 whitespace-pre-wrap text-xs text-ink-muted">
                  {object.description || 'No description'}
                </p>
              ) : (
                <DescriptionOverride
                  compact={compact}
                  name={`capabilities.${index}.description`}
                  identity={`${object.upstream}/${object.original}`}
                  exposedName={object.exposed}
                  value={object.description ?? ''}
                  upstream={object.upstreamDescription ?? ''}
                  drift={object.descriptionDrift}
                />
              )}
            </td>
            <td className="px-4 py-3 text-xs">
              <StatusBadge status={object.policy} />
              {['required', 'pending', 'rejected', 'revoked'].includes(
                object.approvalStatus ?? '',
              ) && <p className="mt-1 text-amber-700">{approvalLabel(object.approvalStatus)}</p>}
            </td>
            <td className="px-4 py-3">
              <StatusBadge
                status={object.missing ? 'missing object' : 'discovered'}
                label={
                  object.missing
                    ? 'Missing object'
                    : object.source === 'local'
                      ? 'Configured'
                      : 'Discovered'
                }
              />
            </td>
            {server && (
              <td className="panel-inset py-3">
                {object.source === 'local' && (
                  <button type="button" className={btn} onClick={() => setLocal(object)}>
                    View in Guidance
                  </button>
                )}
                {object.kind === 'tool' && (
                  <button
                    type="button"
                    className={btn}
                    aria-label={'Details ' + object.exposed}
                    onClick={() => setSelected(object.exposed)}
                  >
                    Details
                  </button>
                )}
              </td>
            )}
          </tr>
        ))}
      </DataTable>
      {server && local && index >= 0 && (
        <GuidanceItem
          readOnly
          item={{ kind, index, value: list[index] }}
          guidance={guidance}
          tools={server.tools}
          onClose={() => setLocal(undefined)}
          onApply={() => {}}
        />
      )}
      {server && position >= 0 && (
        <SelectedToolDialog
          server={server}
          tools={tools}
          position={position}
          move={(i) => setSelected(tools[i].exposed)}
          close={() => setSelected(undefined)}
        />
      )}
      {objects.length === 0 && <EmptyState title="No capabilities selected." compact />}
    </div>
  )
}
