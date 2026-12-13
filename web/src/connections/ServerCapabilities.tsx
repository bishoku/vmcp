import { filterItem } from '../search-filters'
import { SearchField, ActiveFilters } from '../SearchControls'
import Select from '../Select'
import ListPage from '../ListPage'
import { pageSize, pageStart } from '../list-page'
import { EmptyState } from '../Feedback'
import { useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  ArrowUpRight,
  ChevronDown,
  Boxes,
  FileText,
  Layers3,
  MessageSquare,
  Wrench,
} from 'lucide-react'
import type { Upstream, VirtualServer } from '../api'
import { Pill } from '../ui'

import { fmt } from '../format'
import { capabilitiesOf, editorPath, serverPath, type Capability } from './model'
import CapabilityTable from './CapabilityTable'
import Health from './Health'
import { ServerPanel, SummaryTile } from './ServerPanels'

export default function ServerCapabilities({
  server,
  upstreams,
}: {
  server: VirtualServer
  upstreams: Upstream[]
}) {
  const [query, setQuery] = useState('')
  const [params] = useSearchParams()
  const [kind, setKind] = useState(params.get('kind') === 'tool' ? 'tool' : '')
  const [page, setPage] = useState(0)
  const [source, setSource] = useState('')
  const [state, setState] = useState(params.get('status') === 'missing' ? 'missing' : '')
  const upstreamObjects = capabilitiesOf(server)
  const local: Capability[] = [
    ...(server.guidance?.resources ?? [])
      .filter((r) => r.enabled)
      .map((r) => ({
        source: 'local' as const,
        kind: 'resource' as const,
        original: r.name,
        exposed: `vmcp://guidance/resource/${r.name}`,
        upstream: 'Local',
        policy: 'Virtual server access',
        missing: false,
        description: r.description,
      })),
    ...(server.guidance?.prompts ?? [])
      .filter((p) => p.enabled)
      .map((p) => ({
        source: 'local' as const,
        kind: 'prompt' as const,
        original: p.name,
        exposed: `vmcp_local__${p.name}`,
        upstream: 'Local',
        policy: 'Virtual server access',
        missing: false,
        description: p.description,
      })),
    ...(server.guidance?.upstreamInstructions ?? []).map((slug) => ({
      source: 'local' as const,
      kind: 'resource' as const,
      original: `${slug} instructions`,
      exposed: `vmcp://guidance/upstream/${slug}`,
      upstream: slug,
      policy: 'Virtual server access',
      missing: !upstreams.some((u) => u.slug === slug && u.enabled),
      description: 'Published when this upstream has discovered instructions.',
    })),
  ]
  const objects = [...upstreamObjects, ...local]
  const sources = [
    ...new Set([
      ...upstreamObjects.map((o) => o.upstream),
      ...(server.guidance?.upstreamInstructions ?? []),
    ]),
  ]
  const terms = query.trim().toLowerCase().split(/\s+/)
  const scoped = objects.filter((o) => {
    if ((kind && o.kind !== kind) || (source && o.upstream !== source)) return false
    const text = [
      o.original,
      o.exposed,
      o.upstream,
      o.policy,
      o.description,
      o.upstreamDescription,
      o.missing ? 'missing' : 'discovered',
    ]
      .join(' ')
      .toLowerCase()
    return terms.every((term) => text.includes(term))
  })
  const statuses = [
    ['attention', 'Needs attention'],
    ['missing', 'Missing objects'],
    ['approval', 'Approval unresolved'],
    ['changed', 'Description changed'],
  ] as const
  const matches = (o: Capability, key: string) => {
    const approval = ['required', 'pending', 'rejected', 'revoked'].includes(o.approvalStatus ?? '')
    if (key === 'attention') return o.missing || approval || o.descriptionDrift
    if (key === 'approval') return approval
    if (key === 'missing') return o.missing
    if (key === 'changed') return o.descriptionDrift
    return !key || key === o.policy
  }
  const shown = scoped.filter((o) => matches(o, state))
  const counts = statuses
    .map(([id, label]) => ({ id, label, n: scoped.filter((o) => matches(o, id)).length }))
    .filter((c) => c.n)
  const start = pageStart(page, shown.length)
  const families = [
    { kind: 'tool', label: 'Tools', icon: Wrench },
    { kind: 'resource', label: 'Resources', icon: FileText },
    { kind: 'template', label: 'Templates', icon: Boxes },
    { kind: 'prompt', label: 'Prompts', icon: MessageSquare },
  ] as const
  return (
    <section aria-label="Server capabilities" className="layout-stack">
      <div>
        <h2 className="section-title">Capabilities</h2>
        <p className="section-description mt-1 text-sm text-ink-muted">
          Upstream selections and enabled local guidance. Runtime policy and discovery determine
          what agents can access.
        </p>
      </div>
      <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
        {families.map((f) => (
          <SummaryTile
            key={f.kind}
            label={f.label}
            value={objects.filter((o) => o.kind === f.kind).length}
            detail="Saved configuration selections"
            icon={f.icon}
          />
        ))}
      </div>
      <ServerPanel
        headingLevel={3}
        title="Selected capabilities"
        description={`${objects.length} selections · ${objects.filter((o) => o.missing).length} missing objects`}
        icon={Layers3}
      >
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-[2fr_1fr_1fr_1fr] border-b border-line panel-body">
          <SearchField
            label="Search capabilities"
            value={query}
            onChange={(value) => {
              setQuery(value)
              setPage(0)
            }}
            placeholder="Name, alias, description or policy"
          />
          <Select
            aria-label="Capability kind"

            value={kind}
            onChange={(e) => {
              setKind(e.target.value)
              setPage(0)
            }}
          >
            <option value="">All kinds</option>
            {families.map((f) => (
              <option key={f.kind} value={f.kind}>
                {f.label}
              </option>
            ))}
          </Select>
          <Select
            aria-label="Capability upstream"
            value={source}
            onChange={(e) => {
              setSource(e.target.value)
              setPage(0)
            }}
          >
            <option value="">All upstreams</option>
            {[...new Set(objects.map((o) => o.upstream))].sort().map((name) => (
              <option key={name}>{name}</option>
            ))}
          </Select>
          <Select
            aria-label="Capability status or policy"
            value={state}
            onChange={(e) => {
              setState(e.target.value)
              setPage(0)
            }}
          >
            <option value="">All selections</option>
            <option value="attention">Needs attention</option>
            <option value="missing">Missing objects</option>
            <option value="approval">Approval unresolved</option>
            <option value="changed">Description changed</option>
            <option value="allow">Policy · Allow</option>
            <option value="read_only">Policy · Read-only</option>
            <option value="deny">Policy · Deny</option>
          </Select>
        </div>
        {counts.length > 0 && (
          <div className="flex flex-wrap gap-2 panel-inset py-3">
            {counts.map(({ id, label, n }) => (
              <button
                key={id}
                type="button"
                aria-pressed={state === id}
                className="rounded-lg border border-line px-3 py-1 text-sm text-amber-800 aria-pressed:bg-amber-100"
                onClick={() => {
                  setState(state === id ? '' : id)
                  setPage(0)
                }}
              >
                {label} ({n})
              </button>
            ))}
          </div>
        )}
        <ActiveFilters
          className="border-b border-line panel-footer"
          label="Active selections filters"
          items={[
            filterItem('Search', query, () => {
              setQuery('')
              setPage(0)
            }),
            filterItem('Upstream', source, () => {
              setSource('')
              setPage(0)
            }),
            filterItem('Status or policy', state.replaceAll('_', ' '), () => {
              setState('')
              setPage(0)
            }),
            filterItem('Kind', kind, () => {
              setKind('')
              setPage(0)
            }),
          ]}
          onReset={() => {
            setSource('')
            setState('')
            setQuery('')
            setKind('')
            setPage(0)
          }}
        />
        <div className="panel-inset pt-3">
          <ListPage
            label="capabilities"
            start={start}
            total={objects.length}
            matched={shown.length}
            onPage={setPage}
          />
        </div>
        {shown.length > 0 ? (
          <div className="panel-inset pb-5">
            <CapabilityTable
              server={server}
              objects={shown}
              start={start}
              limit={pageSize}
              compact
              onSort={() => setPage(0)}
            />
          </div>
        ) : (
          <EmptyState
            icon={Boxes}
            title={objects.length ? 'No matching capabilities' : 'No capabilities selected'}
            description={
              objects.length
                ? 'Try another search or clear the filters.'
                : 'Select upstream tools or catalog objects in the server editor.'
            }
          />
        )}
      </ServerPanel>
      {server.hasGuidance && (
        <Link
          className="text-sm font-medium text-accent-700"
          to={serverPath(server.slug, 'guidance')}
        >
          View guidance content, references and agent previews
          <ArrowUpRight className="ml-1 inline icon-inline" aria-hidden="true" />
        </Link>
      )}
      <ServerPanel
        headingLevel={3}
        title="Upstream health observations"
        description="Recorded discovery and node health for selected upstreams"
        icon={Layers3}
        footer="Observations reflect their recorded timestamps. This view does not initiate a connectivity test."
      >
        <div className="divide-y divide-line">
          {sources.map((slug) => {
            const upstream = upstreams.find((u) => u.slug === slug)
            return (
              <details key={slug} className="group">
                <summary className="flex cursor-pointer list-none flex-wrap items-center justify-between gap-3 panel-inset py-4 hover:bg-canvas">
                  <div>
                    <span className="text-sm font-medium">{upstream?.name ?? slug}</span>
                    <p className="mt-1 text-xs text-ink-muted">
                      Discovery: {fmt(upstream?.lastRefreshAt)} · Expand for node observations
                    </p>
                  </div>
                  <span className="inline-flex items-center gap-3">
                    <Pill
                      status={
                        !upstream
                          ? 'missing upstream'
                          : upstream.enabled
                            ? (upstream.health?.state ?? 'unknown')
                            : 'disabled'
                      }
                    />
                    <ChevronDown
                      aria-hidden="true"
                      className="icon-inline text-ink-muted transition-transform group-open:rotate-180"
                    />
                  </span>
                </summary>
                <div className="border-t border-line panel-inset pb-5">
                  {upstream ? (
                    <Health upstream={upstream} />
                  ) : (
                    <p className="py-4 text-sm text-ink-muted">
                      This selected upstream is missing from the loaded configuration.
                    </p>
                  )}
                  <Link
                    className="mt-3 inline-flex items-center gap-1 text-xs font-medium text-accent-700"
                    to={editorPath('upstreams', slug)}
                  >
                    Open upstream configuration
                    <ArrowUpRight aria-hidden="true" className="icon-inline" />
                  </Link>
                </div>
              </details>
            )
          })}
          {sources.length === 0 && <EmptyState title="No upstreams selected." compact />}
        </div>
      </ServerPanel>
    </section>
  )
}
