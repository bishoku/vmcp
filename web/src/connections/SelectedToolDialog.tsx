import { useEffect, useState } from 'react'
import { api, ApiError, type VirtualServer } from '../api'
import { Modal, CopyButton, ErrorBox } from '../ui'
import { ToolTabs, SchemaView, BrowseTools } from './ToolViews'
import type { Capability } from './model'
import { approvalLabel } from '../ownership/grants'

type Props = {
  server: VirtualServer
  tools: Capability[]
  position: number
  move: (i: number) => void
  close: () => void
}

export default function SelectedToolDialog({ server, tools, position, move, close }: Props) {
  const [tab, select] = useState('overview')
  const item = tools[position]
  return (
    <Modal
      title={item.exposed}
      onClose={close}
      size="wide"
      footer={<BrowseTools position={position} total={tools.length} move={move} />}
    >
      <ToolTabs
        active={tab}
        select={select}
        label="Selected tool details"
        tabs={[
          { id: 'overview', label: 'Overview' },
          { id: 'input', label: 'Input schema' },
          { id: 'output', label: 'Output schema' },
        ]}
      >
        <Selection
          key={JSON.stringify([
            server.slug,
            server.version,
            item.exposed,
            item.upstream,
            item.original,
          ])}
          item={item}
          server={server}
          tab={tab}
        />
      </ToolTabs>
    </Modal>
  )
}

function Selection({
  item,
  server,
  tab,
}: {
  item: Capability
  server: VirtualServer
  tab: string
}) {
  const [schemas, setSchemas] = useState<Awaited<ReturnType<typeof api.selectedTool>>>()
  const [error, setError] = useState('')
  const [retry, setRetry] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    api.selectedTool(server.slug, item.exposed, signal).then(
      (data) => {
        if (signal.aborted) return
        if (
          data.version !== server.version ||
          data.original !== item.original ||
          data.upstream !== item.upstream
        ) {
          setError('Selection changed. Reload the saved configuration.')
          return
        }
        setSchemas(data)
      },
      (err) => {
        if (signal.aborted) return
        setError(
          err instanceof ApiError && err.status === 403
            ? 'Access to this server is no longer available.'
            : err instanceof ApiError && err.status === 404
              ? 'This selection is no longer available.'
              : 'Unable to load tool details. Check the connection and try again.',
        )
      },
    )
    return () => controller.abort()
  }, [server.slug, server.version, item.original, item.exposed, item.upstream, retry])
  if (error)
    return (
      <ErrorBox
        onRetry={() => {
          setError('')
          setRetry((n) => n + 1)
        }}
      >
        {error}
      </ErrorBox>
    )
  if (!schemas)
    return (
      <p role="status" className="panel-body">
        Loading selected tool…
      </p>
    )
  return (
    <div className="mt-4 layout-stack text-sm [overflow-wrap:anywhere]">
      <div className="surface-card panel-body layout-stack">
        <div className="flex items-center flex-wrap gap-2">
          <code>
            {item.upstream} / {item.original}
          </code>
          <CopyButton label="Copy original name" value={item.original} />
          <CopyButton label="Copy exposed name" text="Copy exposed name" value={item.exposed} />
        </div>
        {schemas.missing && (
          <p role="status">The selected tool is missing from stored discovery.</p>
        )}
        {tab === 'overview' ? (
          <>
            <h3 className="font-semibold">
              {item.description ? 'Custom description' : 'Description'}
            </h3>
            <p className="whitespace-pre-wrap">
              {item.description || item.upstreamDescription || 'No description provided.'}
            </p>
            {item.description && (
              <details>
                <summary>
                  Original upstream description{item.descriptionDrift ? ' · Changed' : ''}
                </summary>
                <p className="whitespace-pre-wrap">
                  {item.upstreamDescription || 'No description provided.'}
                </p>
              </details>
            )}
          </>
        ) : (
          !schemas.missing && (
            <SchemaView
              label={tab === 'input' ? 'Input schema' : 'Output schema'}
              schema={tab === 'input' ? schemas.inputSchema : schemas.outputSchema}
            />
          )
        )}
      </div>
      {tab === 'overview' && (
        <section className="surface-card panel-body space-y-2">
          <h3 className="font-semibold">Access &amp; policy</h3>
          <p>Policy · {item.policy}</p>
          <p>Approval · {item.approvalStatus ? approvalLabel(item.approvalStatus) : 'Unknown'}</p>
          <p className="text-xs text-ink-muted">
            Runtime access also depends on identity and invocation checks.
          </p>
        </section>
      )}
    </div>
  )
}
