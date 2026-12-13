import ConfigurationGroup from '../connections/ConfigurationGroup'
import { useUpstreamView } from './upstream-view'
import { Link } from 'react-router-dom'
import { useEffect, useState } from 'react'
import { api, type RESTQuota } from '../api'
import { useConfigurationChecks } from '../configuration-access'
import { useDraft } from '../interaction'
import { source, useSources } from '../requests'
import { input } from '../styles'
import { ErrorBox } from '../ui'
import { useUpstreamSection } from './upstream-edit-session'

export default function RESTQuotaPanel({ slug }: { slug: string }) {
  const { active } = useUpstreamView()
  const path = `/upstreams/${encodeURIComponent(slug)}/rest-quota`
  const { allowed } = useConfigurationChecks([{ method: 'PUT', path }])
  const writable = allowed[0] === true
  const [saved, setSaved] = useState<RESTQuota>()
  const [draft, setDraft, reset, , dirty, isDirty, discard] = useDraft(
    { concurrent: '', perMinute: '' },
    () => path,
  )
  const accept = (q: RESTQuota) => {
    setSaved(q)
    reset({ concurrent: String(q.concurrent), perMinute: String(q.perMinute) })
  }
  const { load, loading, readError } = useSources(() => [
    source('REST target quota', (signal) => api.getRESTQuota(path, signal), accept),
  ])
  useEffect(() => {
    void load()
  }, [load])
  const concurrent = Number(draft.concurrent),
    perMinute = Number(draft.perMinute)
  const valid =
    draft.concurrent.trim() !== '' &&
    draft.perMinute.trim() !== '' &&
    Number.isInteger(concurrent) &&
    concurrent >= 0 &&
    concurrent <= 4096 &&
    Number.isInteger(perMinute) &&
    perMinute >= 0 &&
    perMinute <= 1000000
  const session = useUpstreamSection('rest-quota', {
    label: 'REST target quota',
    writable: writable && !!saved,
    dirty,
    isDirty,
    discard,
    blocked: dirty && (!valid || !writable),
    save: async () => {
      if (!saved || !valid || !writable)
        throw new Error('Check the REST target quota and your edit permission.')
      accept(await api.saveRESTQuota(path, { ...saved, concurrent, perMinute }))
    },
  })
  if (!session?.editing && active !== 'configuration') return null
  const body = (
    <>
      <p className="text-sm text-ink-muted">
        Direct REST calls and composite steps share these limits across all operations and virtual
        servers using this upstream. Each step counts once. Set either limit to 0 to disable it.
        Concurrency is per pod. Redis shares the minute budget across pods when configured.
        Otherwise each pod has its own minute budget.
      </p>
      {readError ? (
        <ErrorBox onRetry={load} busy={loading}>
          {readError}
        </ErrorBox>
      ) : !saved ? (
        <p role="status">Loading quota…</p>
      ) : (
        <>
          <div className="space-y-2">
            <h3 className="font-semibold">Affected composite tools</h3>
            {saved?.uses?.length ? (
              <>
                <p className="text-sm">
                  Changing this provider or its invocation policy requires reviewing these mappings.
                  Quota changes alone preserve them.
                </p>
                {saved.uses.map((x) => (
                  <div key={JSON.stringify(x)}>
                    <Link className="underline" to={'/upstreams/' + encodeURIComponent(x.upstream)}>
                      {x.upstream} / {x.tool}
                    </Link>{' '}
                    · {x.operation}
                  </div>
                ))}
              </>
            ) : (
              <p className="text-sm">No visible mappings.</p>
            )}
          </div>
          <fieldset
            disabled={!writable || !session?.editing || session.saving}
            className="grid gap-4 sm:grid-cols-2"
          >
            <label>
              Concurrent calls per pod
              <input
                className={input}
                type="number"
                min={0}
                max={4096}
                required
                value={draft.concurrent}
                onChange={(e) => setDraft({ ...draft, concurrent: e.target.value })}
              />
            </label>
            <label>
              Calls per minute
              <input
                className={input}
                type="number"
                min={0}
                max={1000000}
                required
                value={draft.perMinute}
                onChange={(e) => setDraft({ ...draft, perMinute: e.target.value })}
              />
            </label>
          </fieldset>
          {!valid && (
            <p role="alert">
              Enter whole numbers from 0 to 4,096 for concurrency and 0 to 1,000,000 for calls per
              minute.
            </p>
          )}
        </>
      )}
    </>
  )
  if (!session?.editing)
    return (
      <section className="surface-card space-y-3 p-5">
        <h2 className="font-semibold">REST target quota</h2>
        {body}
      </section>
    )
  return (
    <ConfigurationGroup
      title="REST target quota"
      modified={dirty}
      description={
        readError
          ? 'Quota unavailable'
          : !saved
            ? 'Loading quota…'
            : !valid
              ? 'Check quota limits'
              : `${perMinute ? perMinute + ' calls/min' : 'No minute limit'} · ${concurrent ? concurrent + ' concurrent per pod' : 'No concurrency limit'}`
      }
    >
      {body}
    </ConfigurationGroup>
  )
}
