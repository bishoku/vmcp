import { EmptyState, LoadingState } from '../Feedback'
import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, ApiError, type Upstream, type CompositeDraft } from '../api'
import { source, useSources } from '../requests'
import { ErrorBox } from '../ui'
import { btn } from '../styles'
import UpstreamSecurity from '../invocation/UpstreamSecurity'
import CompositeQuotaPanel from './CompositeQuotaPanel'
import UpstreamDetailForm from './UpstreamDetailForm'
import { UpstreamEditProvider } from './UpstreamEdit'

export default function UpstreamDetail({ create = false }: { create?: boolean }) {
  const { slug = '' } = useParams()
  return <UpstreamPage key={create ? 'create:' : slug} slug={slug} create={create} />
}
function UpstreamPage({ slug, create }: { slug: string; create: boolean }) {
  const navigate = useNavigate()
  const [items, setItems] = useState<Upstream[]>([])
  const [replacement, setReplacement] = useState<Upstream | null>(null)
  const [revision, setRevision] = useState(0)
  const { load, loading, readError } = useSources(() =>
    create
      ? []
      : [
          source(
            'Upstream',
            async (signal) => {
              try {
                return await api.getUpstream(slug, signal)
              } catch (error) {
                if (error instanceof ApiError && error.status === 404) return undefined
                throw error
              }
            },
            (item) => setItems(item ? [item] : []),
          ),
        ],
  )
  useEffect(() => {
    void load()
  }, [load])
  const upstream =
    (replacement?.slug === slug ? replacement : null) ?? items.find((item) => item.slug === slug)
  if (!create && !upstream)
    return (
      <div className="page-layout">
        <h1 className="page-title">Upstream</h1>
        {loading ? (
          <LoadingState
            label="Loading saved configuration…"
            detail="Reading the saved upstream inventory."
          />
        ) : readError ? (
          <ErrorBox
            title="Upstream configuration is unavailable."
            onRetry={load}
            retryLabel="Retry"
            busy={loading}
          >
            {readError}
          </ErrorBox>
        ) : (
          <div className="surface-card">
            <EmptyState
              title={`Upstream “${slug}” was not found.`}
              description="Check the identifier or return to the upstream inventory."
            />
          </div>
        )}
        <div className="flex flex-wrap gap-3">
          <Link className={btn} to="/upstreams">
            Back to upstreams
          </Link>
          {!loading && !readError && (
            <button className={btn} onClick={() => void load()}>
              Retry
            </button>
          )}
        </div>
      </div>
    )

  if (upstream?.kind === 'composite_rest') return <CompositeDetails upstream={upstream} />
  const form = (
    <>
      {readError && (
        <ErrorBox title="Saved configuration could not be loaded" onRetry={load} busy={loading}>
          {readError}
        </ErrorBox>
      )}
      <UpstreamDetailForm
        key={`${slug}:${revision}`}
        upstream={create ? null : upstream!}
        onClose={() => navigate('/upstreams')}
        onReload={(latest) => {
          setReplacement(latest)
          setRevision((v) => v + 1)
        }}
        onSaved={(saved) => {
          setReplacement(saved)
          setRevision((v) => v + 1)
          if (create) navigate(`/upstreams/${encodeURIComponent(saved.slug)}`)
        }}
      />
    </>
  )
  return create ? (
    form
  ) : (
    <UpstreamEditProvider key={slug}>
      <div className="page-layout">
        <UpstreamSecurity slug={slug} version={upstream!.version}>
          {form}
        </UpstreamSecurity>
        {upstream?.kind === 'rest' && <CompositeQuotaPanel key={revision} slug={slug} />}
      </div>
    </UpstreamEditProvider>
  )
}

function CompositeDetails({ upstream }: { upstream: Upstream }) {
  const [draft, setDraft] = useState<CompositeDraft>()
  const { load, loading, readError } = useSources(() => [
    source(
      'Composite mappings',
      (signal) => api.getCompositeDraft(upstream.slug, signal),
      setDraft,
    ),
  ])
  useEffect(() => {
    void load()
  }, [load])
  return (
    <div className="page-layout">
      <Link className={btn} to="/upstreams">
        Back to upstreams
      </Link>
      <h1 className="page-title">{upstream.name}</h1>
      <p>
        {upstream.enabled
          ? 'Configured for publication. Each tool requires virtual server selection and a ready worker.'
          : 'This composite upstream is disabled.'}{' '}
        Use the management API to edit mappings or change activation. This build has no production
        WASM worker.
      </p>
      {readError ? (
        <ErrorBox title="Mappings could not be loaded" onRetry={load} busy={loading}>
          {readError}
        </ErrorBox>
      ) : draft ? (
        <>
          <section className="surface-card space-y-2 p-5">
            {draft.needsReview && (
              <p role="status" className="font-semibold">
                Review required. The package or a REST target has changed or is unavailable. Check
                the mappings before saving again.
              </p>
            )}
            <h2 className="font-semibold">Saved configuration · revision {draft.version}</h2>
            <p>{draft.definition.description}</p>
            <dl className="grid gap-2 sm:grid-cols-[auto_1fr]">
              <dt>Owner team</dt>
              <dd>{draft.definition.ownerTeam || 'Tenant-wide'}</dd>
              <dt>Plugin version ID</dt>
              <dd className="break-all font-mono text-sm">{draft.definition.pluginId}</dd>
              <dt>Package SHA-256</dt>
              <dd className="break-all font-mono text-sm">{draft.sha256}</dd>
            </dl>
          </section>
          {draft.definition.tools.map((tool) => (
            <section key={tool.name} className="surface-card space-y-3 p-5">
              <h2 className="break-all font-semibold">{tool.name}</h2>
              <table className="w-full table-fixed text-left text-sm">
                <thead>
                  <tr>
                    <th>Dependency</th>
                    <th>REST upstream</th>
                    <th>Operation</th>
                  </tr>
                </thead>
                <tbody>
                  {tool.bindings.map((b) => (
                    <tr key={b.dependency} className="break-all border-t border-line">
                      <td className="py-2">{b.dependency}</td>
                      <td>
                        <Link
                          className="underline"
                          to={`/upstreams/${encodeURIComponent(b.upstream)}`}
                        >
                          {b.upstream}
                        </Link>
                      </td>
                      <td>{b.operation}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </section>
          ))}
        </>
      ) : (
        <LoadingState label="Loading mappings…" detail="Reading the saved composite definition." />
      )}
    </div>
  )
}
