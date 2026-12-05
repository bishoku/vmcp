import type { PluginOption, Team } from '../api'
import Select from '../Select'
import { FormField } from '../FormField'
import { ArrowLeft } from 'lucide-react'
import { Link } from 'react-router-dom'

export function BackLink({ to, label }: { to: string; label: string }) {
  return (
    <nav aria-label="Back">
      <Link
        className="inline-flex items-center gap-2 text-sm font-medium text-accent-700 hover:underline"
        to={to}
      >
        <ArrowLeft aria-hidden className="icon-control" />
        {label}
      </Link>
    </nav>
  )
}
export function TeamField({
  teams,
  value,
  onChange,
  disabled = false,
  visibility = false,
}: {
  teams: Team[]
  value: string
  onChange: (team: string) => void
  disabled?: boolean
  visibility?: boolean
}) {
  return (
    <FormField
      name="ownerTeam"
      label={visibility ? 'Available to' : 'Owner scope'}
      hint={
        visibility
          ? 'Tenant-wide versions are available to all teams. A team version is available only to upstreams owned by that team.'
          : 'Ownership is fixed after creation and determines which plugins and REST operations are available.'
      }
    >
      <Select disabled={disabled} value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Tenant-wide</option>
        {value && !teams.some((t) => t.slug === value) && <option value={value}>{value}</option>}
        {teams.map((t) => (
          <option key={t.slug} value={t.slug}>
            Team · {t.name} ({t.slug})
          </option>
        ))}
      </Select>
    </FormField>
  )
}
export function ToolSchemas({ tool }: { tool: PluginOption['tools'][number] }) {
  return (
    <details className="text-xs">
      <summary className="cursor-pointer font-medium text-accent-700">
        Input and output schemas
      </summary>
      <div className="mt-3 grid min-w-0 gap-3 lg:grid-cols-2">
        {[
          ['Input', tool.inputSchema],
          ['Output', tool.outputSchema],
        ].map(([label, schema]) => (
          <div key={String(label)} className="min-w-0">
            <p className="field-label">{String(label)}</p>
            <pre className="surface-inset mt-2 max-h-72 overflow-auto p-3">
              {JSON.stringify(schema, null, 2)}
            </pre>
          </div>
        ))}
      </div>
    </details>
  )
}
