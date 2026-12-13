import { ToolInvocationPolicy } from '../invocation/UpstreamSecurity'
import Button from '../Button'
import { TagBadge } from '../Badge'
import { filterItem } from '../search-filters'
import { SearchField, ActiveFilters, ResultCount } from '../SearchControls'
import { RadioGroup } from '../SelectionControls'
import { DataTable, LoadMore } from '../DataTable'
import { useTableSort } from '../table-sorting'
import { EmptyState, LoadingState } from '../Feedback'
import { useState } from 'react'
import { Boxes, RefreshCw } from 'lucide-react'
import type { Catalog, Tool } from '../api'
import { btn } from '../styles'
import { ToolTabs, BrowseTools, SchemaView } from './ToolViews'
import { fmt } from '../format'
import { CopyButton, ErrorBox, Modal } from '../ui'
import { ServerPanel } from './ServerPanels'

interface Props {
  lastRefreshAt?: string | null
  tools: Tool[]
  catalog: Catalog | null
  loading: boolean
  error: string
  discover?: () => void
  busy?: boolean
  reload: () => Promise<void>
}
export default function UpstreamDiscovery({
  lastRefreshAt,
  tools,
  catalog,
  loading,
  error,
  reload,
  discover,
  busy,
}: Props) {
  const [current, setCurrent] = useState<Tool>()
  const inspect = (t: Tool) => {
    setCurrent(t)
    setTab('overview')
  }
  const [tab, setTab] = useState('overview')
  const [query, setQuery] = useState('')
  const [kind, setKind] = useState('')
  const [limit, setLimit] = useState(50)
  const rows: { kind: string; name: string; description: string; tool?: Tool }[] = [
    ...tools.map((t) => ({
      tool: t,
      kind: 'tool',
      name: t.name,
      description: t.description ?? '',
    })),
    ...(catalog?.resources ?? []).map((o) => ({
      kind: 'resource',
      name: String(o.uri ?? o.name ?? ''),
      description: String(o.description ?? ''),
    })),
    ...(catalog?.resourceTemplates ?? []).map((o) => ({
      kind: 'template',
      name: String(o.uriTemplate ?? o.name ?? ''),
      description: String(o.description ?? ''),
    })),
    ...(catalog?.prompts ?? []).map((o) => ({
      kind: 'prompt',
      name: String(o.name ?? ''),
      description: String(o.description ?? ''),
    })),
  ]
  const families = [
    ['tool', 'Tools'],
    ['resource', 'Resources'],
    ['template', 'Templates'],
    ['prompt', 'Prompts'],
  ] as const
  const shown = rows.filter(
    (r) =>
      (!kind || r.kind === kind) &&
      `${r.name} ${r.description}`.toLowerCase().includes(query.toLowerCase()),
  )
  const sorting = useTableSort(shown, {
    Kind: (r) => r.kind,
    'Name / URI': (r) => r.name,
    Description: (r) => r.description,
  })
  const ordered = sorting.rows.flatMap((row) => (row.tool ? [row.tool] : []))
  const position = current ? ordered.indexOf(current) : -1
  return (
    <section aria-label="Upstream discovery" className="layout-stack">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h2 className="section-title">Discovered capabilities</h2>
          <p className="section-description mt-1 text-sm text-ink-muted">
            Stored tools, resources, templates and prompts for this upstream.{' '}
            {lastRefreshAt && <>Last discovery · {fmt(lastRefreshAt)}</>}
          </p>
        </div>
        {discover && (
          <Button className={btn} disabled={busy || loading} onClick={discover}>
            Discover from upstream
          </Button>
        )}
        <Button
          aria-label="Reload discovery snapshots"
          title="Reload saved discovery without contacting the upstream"
          loading={loading}
          className={btn}
          onClick={() => reload()}
          disabled={loading}
        >
          <RefreshCw aria-hidden="true" className={`icon-inline ${loading ? 'motion-spin' : ''}`} />
        </Button>
      </div>
      {error && (
        <ErrorBox title="Discovery snapshots could not be loaded" onRetry={reload} busy={loading}>
          {error}. Successfully loaded snapshots are retained; the catalog may be incomplete or
          older.
        </ErrorBox>
      )}
      <ServerPanel
        title="Discovery snapshots"
        description={`${rows.length} loaded objects · saved discovery only`}
        icon={Boxes}
        footer="Reload reads stored discovery only. Discovery contacts the saved upstream."
      >
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line panel-body">
          <RadioGroup
            label="Capability family"
            value={kind}
            onChange={(value) => {
              setKind(value)
              setLimit(50)
            }}
            options={[
              { value: '', label: `All (${rows.length})` },
              ...families.map(([value, label]) => ({
                value,
                label: `${label} (${rows.filter((r) => r.kind === value).length})`,
              })),
            ]}
          />
          <SearchField
            label="Search discovered capabilities"
            value={query}
            onChange={(value) => {
              setQuery(value)
              setLimit(50)
            }}
            placeholder="Search name or description"
            className="relative min-w-0 w-full sm:w-64"
          />
        </div>
        <ActiveFilters
          className="border-b border-line panel-footer"
          label="Active objects filters"
          items={[
            filterItem('Search', query, () => {
              setQuery('')
              setLimit(50)
            }),
            filterItem('Kind', kind, () => {
              setKind('')
              setLimit(50)
            }),
          ]}
          onReset={() => {
            setQuery('')
            setKind('')
            setLimit(50)
          }}
        >
          <ResultCount
            matched={shown.length}
            total={rows.length}
            noun="objects"
            busy={loading}
            note={error ? 'catalog may be incomplete' : undefined}
          />
        </ActiveFilters>
        {loading && <LoadingState label="Loading discovery snapshots…" compact />}
        {shown.length > 0 ? (
          <DataTable
            caption="Stored upstream capabilities"
            columns={['Kind', 'Name / URI', 'Description', 'Actions']}
            sorting={sorting}
            primary={1}
            minWidth={640}
          >
            {sorting.rows.slice(0, limit).map((r, i) => (
              <tr
                key={JSON.stringify([r.kind, r.name, i])}
                className="border-t border-line hover:bg-canvas/50"
              >
                <td className="panel-inset py-3">
                  <TagBadge label={r.kind} />
                </td>
                <td className="max-w-80 break-all panel-inset py-3 font-mono text-xs">
                  {r.tool ? (
                    <button
                      type="button"
                      className="text-left font-medium text-accent-700 hover:underline"
                      onClick={() => r.tool && inspect(r.tool)}
                    >
                      {r.name}
                    </button>
                  ) : (
                    r.name
                  )}
                </td>
                <td className="max-w-md break-words panel-inset py-3 text-xs leading-relaxed text-ink-muted">
                  <p className={r.kind === 'tool' ? 'line-clamp-2' : ''}>
                    {r.description || 'No description provided.'}
                  </p>
                  {r.kind === 'tool' && (
                    <div className="mt-2">
                      <ToolInvocationPolicy name={r.name} />
                    </div>
                  )}
                </td>
                <td className="panel-inset py-3">
                  {r.tool && (
                    <button
                      type="button"
                      className={btn}
                      aria-label={'Details ' + r.name}
                      onClick={() => r.tool && inspect(r.tool)}
                    >
                      Details
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </DataTable>
        ) : (
          !loading && (
            <EmptyState
              icon={Boxes}
              title={
                rows.length
                  ? 'No matching capabilities'
                  : error
                    ? 'Discovery unavailable'
                    : 'No stored capabilities'
              }
              description={
                rows.length
                  ? 'Try another search or capability family.'
                  : error
                    ? 'Retry loading the saved discovery snapshots.'
                    : 'Refresh capabilities from the upstream list to discover available objects.'
              }
            />
          )
        )}
        <LoadMore
          shown={Math.min(limit, shown.length)}
          total={shown.length}
          noun="capabilities"
          label="Show 50 more discovered capabilities"
          onLoad={() => setLimit((n) => n + 50)}
        />
      </ServerPanel>
      {current && position >= 0 && (
        <Modal
          size="wide"
          title={current.name}
          onClose={() => setCurrent(undefined)}
          footer={
            <BrowseTools
              position={position}
              total={ordered.length}
              move={(i) => setCurrent(ordered[i])}
            />
          }
        >
          <ToolTabs
            active={tab}
            select={setTab}
            label="Tool details"
            tabs={[
              { id: 'overview', label: 'Overview' },
              { id: 'input', label: 'Input schema' },
              { id: 'output', label: 'Output schema' },
            ]}
          >
            <div
              key={JSON.stringify([current.name, tab])}
              className="surface-card panel-body layout-stack mt-4 text-sm [overflow-wrap:anywhere]"
            >
              {tab === 'overview' ? (
                <>
                  <p className="text-xs text-ink-muted">
                    Stored discovery{' '}
                    {current.fetchedAt && ' · ' + new Date(current.fetchedAt).toLocaleString()}
                    {error && ' · May be outdated'}
                  </p>
                  <div className="flex items-center gap-2">
                    <code>{current.name}</code>
                    <CopyButton label="Copy tool name" value={current.name} />
                  </div>
                  {current.title && <h3 className="font-semibold">{current.title}</h3>}
                  <p className="whitespace-pre-wrap">
                    {current.description || 'No description provided.'}
                  </p>
                  {current.annotations && (
                    <div>
                      <h3 className="font-semibold">Upstream hints</h3>
                      <pre className="surface-inset whitespace-pre-wrap p-3 text-xs">
                        {JSON.stringify(current.annotations, null, 2)}
                      </pre>
                    </div>
                  )}
                  <ToolInvocationPolicy name={current.name} />
                </>
              ) : (
                <SchemaView
                  label={tab === 'input' ? 'Input schema' : 'Output schema'}
                  schema={tab === 'input' ? current.inputSchema : current.outputSchema}
                />
              )}
            </div>
          </ToolTabs>
        </Modal>
      )}
    </section>
  )
}
