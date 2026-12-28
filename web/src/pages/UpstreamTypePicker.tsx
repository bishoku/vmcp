import { ArrowRight, Cable, Braces, Workflow, FlaskConical, Wrench } from 'lucide-react'
import { useMockProvider } from './useMockProvider'
import { Link } from 'react-router-dom'
import { useConfigurationPermissions } from '../configuration-access'

const choices = [
  ['mcp', 'MCP server', Cable, 'Connect a server and discover its tools, resources and prompts.'],
  ['rest', 'REST API', Braces, 'Import OpenAPI or map HTTP operations to MCP tools.'],
  [
    'mock',
    'Mock API',
    FlaskConical,
    'Simulate responses with WireMock without calling a live service.',
  ],
  ['local', 'Local tools', Wrench, 'Define tools and response templates hosted by vMCP.'],
  [
    'composite_rest',
    'Composite REST',
    Workflow,
    'Use a versioned plugin to combine REST operations.',
  ],
] as const

export default function UpstreamTypePicker() {
  const provider = useMockProvider()
  const access = useConfigurationPermissions('upstreams', '', ['create'])
  return (
    <div className="page-layout">
      <Link className="text-sm text-accent-700" to="/upstreams">
        ← Back to upstreams
      </Link>
      <div>
        <h1 className="page-title">New upstream</h1>
        <p className="page-description mt-2">
          Choose how to provide tools. The upstream type is fixed after creation.
        </p>
      </div>
      <div className="grid layout-grid sm:grid-cols-2 xl:grid-cols-3">
        {choices.map(([id, label, Icon, description]) => {
          const reason = !access.can('create')
            ? 'Upstream creation is unavailable.'
            : id === 'mock' && !provider?.enabled
              ? !provider
                ? 'Checking WireMock…'
                : provider.error
                  ? 'Could not verify WireMock access.'
                  : 'WireMock is not configured.'
              : ''
          const contents = (
            <>
              <div className="flex items-center justify-between">
                <span className="rounded-xl bg-accent-50 p-3 text-accent-700">
                  <Icon aria-hidden="true" className="size-6" />
                </span>
                {!reason && <ArrowRight aria-hidden="true" className="size-5 text-accent-700" />}
              </div>
              <h2 className="mt-5 text-lg font-semibold">{label}</h2>
              <p className="mt-2 text-sm leading-relaxed text-ink-muted">{description}</p>
              {reason && <p className="mt-3 text-xs font-medium text-amber-800">{reason}</p>}
            </>
          )
          return reason ? (
            <div key={id} aria-disabled="true" className="surface-card panel-body">
              {contents}
            </div>
          ) : (
            <Link
              key={id}
              aria-label={label}
              className="surface-card panel-body hover:border-accent-500"
              to={'/upstreams/new?kind=' + id}
            >
              {contents}
            </Link>
          )
        })}
      </div>
    </div>
  )
}
