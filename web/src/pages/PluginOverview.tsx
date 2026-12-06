import { Link } from 'react-router-dom'
import { Boxes, FileCode, GitBranch, Link2, Settings2, Wrench } from 'lucide-react'
import type { PluginInventory, PluginVersion } from '../api'
import { ServerPanel, DetailRow } from '../connections/ServerPanels'
import { StatusBadge } from '../Badge'
import { CopyButton } from '../ui'
import { DataTable } from '../DataTable'
import { primary } from '../styles'
import { ToolSchemas } from './composite-ui'

export function Usage({ uses }: { uses: PluginInventory['uses'] }) {
  return (
    <ServerPanel
      title="Where this version is used"
      description="Changes apply to every upstream using this version. Disabling it or restricting access can remove published tools."
      icon={Link2}
    >
      {uses.length ? (
        <DataTable
          caption="Saved mappings"
          columns={['Composite upstream', 'Plugin tool', 'Virtual server / exposed tool']}
        >
          {uses.map((x) => (
            <tr key={JSON.stringify(x)}>
              <td>
                <Link
                  className="text-accent-700 hover:underline"
                  to={'/upstreams/' + encodeURIComponent(x.upstream)}
                >
                  {x.upstream}
                </Link>{' '}
                {!x.enabled && <StatusBadge status="disabled" />}
              </td>
              <td>{x.tool}</td>
              <td>
                {x.server ? (
                  <Link
                    className="text-accent-700 hover:underline"
                    to={'/virtual-servers/' + encodeURIComponent(x.server)}
                  >
                    {x.server} / {x.exposed}
                  </Link>
                ) : (
                  'No visible publication'
                )}
              </td>
            </tr>
          ))}
        </DataTable>
      ) : (
        <p className="panel-body supporting-copy">No saved mappings.</p>
      )}
    </ServerPanel>
  )
}

export function PluginOverview({
  version: v,
  uses,
  edit,
}: {
  version: PluginVersion
  uses: PluginInventory['uses']
  edit: string
}) {
  return (
    <>
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <h1 className="page-title break-words">
            {v.name} · {v.version}
          </h1>
          <div className="mt-2 flex flex-wrap items-center gap-3 text-sm text-ink-muted">
            <StatusBadge status={v.enabled ? 'enabled' : 'disabled'} />
            {v.team ? 'Team · ' + v.team : 'Tenant-wide'} · Revision {v.revision}
          </div>
        </div>
        <Link className={primary} to={edit}>
          <Settings2 className="icon-control" aria-hidden /> Edit settings
        </Link>
      </header>
      {!v.bindingEligible && (
        <p className="surface-inset p-4 text-sm">
          This version is unavailable for new mappings. Check its status and package compatibility.
        </p>
      )}
      <ServerPanel
        title="Plugin tools"
        description="Review the tools and REST dependencies declared by this package."
        icon={Wrench}
      >
        <div className="divide-y divide-line">
          {(v.tools ?? []).map((t) => (
            <article key={t.name} className="panel-body min-w-0 space-y-2">
              <h3 className="break-all font-semibold">{t.name}</h3>
              {t.description && <p className="supporting-copy">{t.description}</p>}
              <p className="supporting-copy break-words text-ink-muted">
                Dependencies · {t.dependencies.join(', ') || 'None'}
              </p>
              <ToolSchemas tool={t} />
            </article>
          ))}
          {!v.tools?.length && <p className="panel-body">This package has no selectable tools.</p>}
        </div>
      </ServerPanel>
      <Usage uses={uses} />
      <SavedLimits settings={v.settings} />{' '}
      <ServerPanel
        title="Package information"
        description="The repository and source check are declarations supplied with the upload."
        icon={GitBranch}
      >
        <dl className="panel-body divide-y divide-line">
          <DetailRow label="Repository">
            <span className="break-all">{v.repository}</span>
          </DetailRow>
          <DetailRow label="Uploaded">
            {new Date(v.uploadedAt).toLocaleString()} · {v.uploadedBy.id}
          </DetailRow>
          <DetailRow label="ABI / source check">
            {v.abi} · {v.sourceCheck || 'Not declared'}
          </DetailRow>
          <DetailRow label="Settings revision">{v.settingsRevision}</DetailRow>
          <DetailRow label="SHA-256">
            <span className="flex flex-wrap items-center gap-2">
              <code className="break-all text-xs">{v.sha256}</code>
              <CopyButton value={v.sha256} label="Copy digest" />
            </span>
          </DetailRow>
        </dl>
      </ServerPanel>
    </>
  )
}

export function SavedLimits({ settings: s }: { settings: PluginVersion['settings'] }) {
  const p = s.pool
  return (
    <div className="grid gap-5 lg:grid-cols-2">
      <ServerPanel
        title="Execution limits"
        description="Saved limits for each invocation."
        icon={FileCode}
      >
        <dl className="panel-body divide-y divide-line">
          <DetailRow label="Instance memory">{s.memoryMiB} MiB</DetailRow>
          <DetailRow label="REST calls">{s.calls}</DetailRow>
          <DetailRow label="Parallel calls">{s.parallel}</DetailRow>
          <DetailRow label="Timeout">{s.timeoutMs.toLocaleString()} ms</DetailRow>
          <DetailRow label="Data budget">{s.bytes.toLocaleString()} bytes</DetailRow>
        </dl>
      </ServerPanel>
      <ServerPanel
        title="Instance pool"
        description="Each gateway applies these settings to its own pools."
        icon={Boxes}
      >
        <dl className="panel-body divide-y divide-line">
          <DetailRow label="Minimum idle">{p.minIdle ?? 'Gateway default'}</DetailRow>
          <DetailRow label="Retained memory">
            {p.retainMiB ? p.retainMiB + ' MiB' : 'Instance memory limit'}
          </DetailRow>
          <DetailRow label="Idle timeout">{p.idleSeconds} s</DetailRow>
          <DetailRow label="Lifetime">{p.lifetimeSeconds} s</DetailRow>
          <DetailRow label="Uses per instance">{p.uses.toLocaleString()}</DetailRow>
        </dl>
      </ServerPanel>
    </div>
  )
}
