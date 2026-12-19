import type { Guidance, ToolSelection, CatalogSelection } from './api'
import { catalogExposedName } from './connections/model'
import { renderGuidance, toolName, guidanceError } from './guidance'
import { Modal } from './ui'
import { btn } from './styles'

export default function GuidancePreview({
  g,
  tools,
  catalog,
  draft,
  onClose,
}: {
  g: Guidance
  tools: ToolSelection[]
  catalog: CatalogSelection[]
  draft: boolean
  onClose: () => void
}) {
  const exposed = (item: CatalogSelection & { exposedName?: string }) =>
    item.exposedName || catalogExposedName(item)
  const error = guidanceError(g, tools)
  const groups = [
    { title: 'Tools', rows: tools.map((t) => [toolName(t), t.upstream + ' / ' + t.tool]) },
    {
      title: 'Resources',
      rows: [
        ...g.resources
          .filter((x) => x.enabled)
          .map((x) => ['vmcp://guidance/resource/' + x.name, 'Local · ' + x.mimeType]),
        ...catalog
          .filter((x) => x.kind !== 'prompt')
          .map((x) => [exposed(x), x.upstream + ' · ' + x.kind]),
      ],
    },
    {
      title: 'Prompts',
      rows: [
        ...g.prompts
          .filter((x) => x.enabled)
          .map((x) => ['vmcp_local__' + x.name, 'Local · ' + x.arguments.length + ' arguments']),
        ...catalog.filter((x) => x.kind === 'prompt').map((x) => [exposed(x), x.upstream]),
      ],
    },
  ]
  return (
    <Modal
      title="Agent preview"
      size="wide"
      description={
        (draft ? 'Draft' : 'Saved') +
        ' configuration. Actual access depends on discovery, approvals and policy. No calls are made or PII filters applied.'
      }
      onClose={onClose}
      footer={
        <button type="button" className={btn} onClick={onClose}>
          Done
        </button>
      }
    >
      <div className="space-y-5">
        {error && (
          <p role="alert" className="text-red-700 break-words">
            {error}
          </p>
        )}
        <h3 className="section-title">Server instructions</h3>
        <pre className="surface-inset whitespace-pre-wrap break-words p-4 text-sm">
          {renderGuidance(g.instructions, g, tools) || 'No instructions configured.'}
        </pre>
        {groups.map(({ title, rows }) => (
          <section key={title}>
            <h3 className="section-title">
              {title} ({rows.length})
            </h3>
            {rows.map(([name, source], i) => (
              <div
                className="flex flex-wrap justify-between gap-2 border-b border-line py-2 text-sm"
                key={i}
              >
                <code className="break-all">{name}</code>
                <span className="text-ink-muted break-all">{source}</span>
              </div>
            ))}
          </section>
        ))}
      </div>
    </Modal>
  )
}
