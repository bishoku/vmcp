import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import {
  api,
  type PluginInventory,
  type PluginVersion,
  type PluginSettings,
  type PluginChange,
  type Team,
} from '../api'
import { source, useSources } from '../requests'
import { btn, input, primary } from '../styles'
import { ErrorBox } from '../ui'
import { useConfirm, discardConfirmation } from '../confirmation'
import { useDraft } from '../interaction'
import { TeamField } from './composite-ui'
import { WarmBudget } from './WarmBudget'
import { problem } from './composite-errors'

function History({ id }: { id: string }) {
  const [items, set] = useState<PluginChange[]>([]),
    [busy, wait] = useState(false),
    [error, fail] = useState(''),
    [done, end] = useState(false)
  async function more() {
    wait(true)
    fail('')
    try {
      const page = await api.pluginChanges(id, items.at(-1)?.revision)
      set([...items, ...page.items])
      end(page.items.length < 50)
    } catch (e) {
      fail(problem(e))
    } finally {
      wait(false)
    }
  }
  return (
    <section className="surface-card space-y-3 p-5">
      <h2 className="font-semibold">Configuration history</h2>
      {items.map((x) => (
        <details key={x.revision}>
          <summary>
            Revision {x.revision} · {new Date(x.changedAt).toLocaleString()} · {x.actor.id}
          </summary>
          <pre className="overflow-auto text-xs">{JSON.stringify(x.configuration, null, 2)}</pre>
        </details>
      ))}
      {error && <ErrorBox>{error}</ErrorBox>}
      {!done && (
        <button className={btn} disabled={busy} onClick={() => void more()}>
          {items.length ? 'Older changes' : 'Load history'}
        </button>
      )}
    </section>
  )
}

function Limits({
  value: v,
  change,
  version,
}: {
  value: PluginSettings
  change: (s: PluginSettings) => void
  version?: PluginVersion
}) {
  const pool = v.pool
  const number = (
    label: string,
    n: number,
    min: number,
    max: number,
    update: (n: number) => void,
  ) => (
    <label>
      {label}
      <input
        className={input}
        type="number"
        min={min}
        max={max}
        required
        value={Number.isNaN(n) ? '' : n}
        onChange={(e) => update(e.target.valueAsNumber)}
      />
    </label>
  )
  return (
    <section className="space-y-3">
      <h2 className="font-semibold">Execution limits</h2>
      <p className="text-sm text-ink-muted">
        Gateways apply changes when they refresh configuration. Updating limits replaces this
        version’s pools and can interrupt active calls.
      </p>
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {number(
          'Memory (MiB)',
          v.memoryMiB,
          Math.max(1, Math.ceil((version?.minPages ?? 0) / 16)),
          256,
          (memoryMiB) => change({ ...v, memoryMiB }),
        )}
        {number('REST calls per invocation', v.calls, 1, 64, (calls) => change({ ...v, calls }))}
        {number('Parallel calls', v.parallel, 1, v.calls || 64, (parallel) =>
          change({ ...v, parallel }),
        )}
        {number('Timeout (ms)', v.timeoutMs, 1, 60000, (timeoutMs) => change({ ...v, timeoutMs }))}
        {number('Data budget (bytes)', v.bytes, 1, 16777216, (bytes) => change({ ...v, bytes }))}
      </div>
      <div className="surface-inset space-y-3 p-4">
        <h3 className="font-semibold">Dynamic instance pool</h3>
        <p className="text-sm">
          Each instance serves one call at a time. Reset clears SDK state, but plugin memory can
          retain earlier callers’ data. Only deploy reviewed, stateless code.
        </p>
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={pool.minIdle == null}
            onChange={(e) =>
              change({ ...v, pool: { ...pool, minIdle: e.target.checked ? undefined : 0 } })
            }
          />
          Use the gateway minimum idle setting
        </label>
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {pool.minIdle != null &&
            number('Minimum idle instances', pool.minIdle, 0, 4096, (minIdle) =>
              change({ ...v, pool: { ...pool, minIdle } }),
            )}
          {number(
            'Retained memory limit (MiB)',
            pool.retainMiB,
            0,
            v.memoryMiB || 256,
            (retainMiB) => change({ ...v, pool: { ...pool, retainMiB } }),
          )}
          {number('Idle timeout (s)', pool.idleSeconds, 1, pool.lifetimeSeconds, (idleSeconds) =>
            change({ ...v, pool: { ...pool, idleSeconds } }),
          )}
          {number('Lifetime (s)', pool.lifetimeSeconds, 1, 9223372036, (lifetimeSeconds) =>
            change({ ...v, pool: { ...pool, lifetimeSeconds } }),
          )}
          {number('Uses per instance', pool.uses, 1, Number.MAX_SAFE_INTEGER, (uses) =>
            change({ ...v, pool: { ...pool, uses } }),
          )}
        </div>
        <p className="text-sm">
          Instances above the retained memory limit are discarded after use. Zero uses the instance
          memory limit. Idle timeout applies only above the warm target.
        </p>
        <p className="text-sm" aria-live="polite">
          {pool.minIdle == null
            ? 'The gateway default sets the warm target.'
            : Number.isSafeInteger(pool.minIdle * v.memoryMiB) &&
                pool.minIdle >= 0 &&
                v.memoryMiB > 0
              ? `Warm target: ${pool.minIdle * v.memoryMiB} MiB per security pool on each pod.`
              : 'Enter valid memory and minimum idle values.'}{' '}
          Each warm instance reserves its full memory limit. The pool can grow while pod capacity
          allows.
        </p>
      </div>
    </section>
  )
}

function Editor({
  inventory,
  version: v,
  teams,
  close,
  saved,
}: {
  inventory: PluginInventory
  version?: PluginVersion
  teams: Team[]
  close: () => void
  saved: (v: PluginVersion) => void
}) {
  const confirm = useConfirm()
  const [draft, set, reset, , dirty] = useDraft(
    {
      repository: v?.repository ?? '',
      team: v?.team ?? '',
      enabled: v?.enabled ?? true,
      settings: v?.settings ?? inventory.defaults,
      fileName: '',
    },
    () => v?.id,
  )
  const [file, choose] = useState<File>(),
    [error, fail] = useState(''),
    [busy, wait] = useState(false)
  const uses = inventory.uses.filter((x) => x.pluginId === v?.id)
  async function save() {
    fail('')
    if (!v && (!file || !file.size || file.size > 16 * 1024 * 1024)) {
      fail('Select a non-empty CLI package up to 16 MiB.')
      return
    }
    const config = {
      scope: draft.team ? ('team' as const) : ('tenant' as const),
      team: draft.team || undefined,
      settings: draft.settings,
    }
    wait(true)
    try {
      const result = v
        ? await api.updatePlugin(v.id, v.revision, { ...config, enabled: draft.enabled })
        : await api.uploadPlugin(file!, { ...config, repository: draft.repository.trim() })
      reset(draft)
      saved(result)
    } catch (e) {
      fail(problem(e))
    } finally {
      wait(false)
    }
  }
  return (
    <>
      <form
        className="surface-card space-y-5 p-5"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <fieldset disabled={busy} className="space-y-5">
          <h2 className="text-lg font-semibold">
            {v ? v.name + ' · ' + v.version : 'Upload a plugin version'}
          </h2>
          {v ? (
            <div className="space-y-2 break-all text-sm">
              <p>{v.repository}</p>
              <p>
                SHA-256 <code>{v.sha256}</code>
              </p>
              <p>
                {v.abi} · {v.sourceCheck || 'No source check declared'} · uploaded by{' '}
                {v.uploadedBy.id} on {new Date(v.uploadedAt).toLocaleString()}
              </p>
              <p>
                Revision {v.revision} · requested settings revision {v.settingsRevision}
              </p>
              {(v.tools ?? []).map((t) => (
                <details key={t.name}>
                  <summary>
                    {t.name} · {t.dependencies.join(', ')}
                  </summary>
                  <p>{t.description}</p>
                  <pre className="overflow-auto">
                    {JSON.stringify({ input: t.inputSchema, output: t.outputSchema }, null, 2)}
                  </pre>
                </details>
              ))}
              {!v.tools?.length && <p>This legacy package has no selectable tools.</p>}
              <label>
                <input
                  type="checkbox"
                  checked={draft.enabled}
                  onChange={(e) => set({ ...draft, enabled: e.target.checked })}
                />{' '}
                Enable this version
              </label>
            </div>
          ) : (
            <>
              <p>
                Upload the CLI package containing the manifest and WASM module. New versions are
                enabled after validation. The repository is recorded for traceability. VMCP does not
                verify its origin.
              </p>
              <label className="block">
                Repository URL
                <input
                  type="url"
                  required
                  placeholder="https://github.com/organization/repository"
                  className={input}
                  value={draft.repository}
                  onChange={(e) => set({ ...draft, repository: e.target.value })}
                />
              </label>
              <label className="block">
                CLI package (up to 16 MiB)
                <input
                  className={input}
                  type="file"
                  required
                  onChange={(e) => {
                    const f = e.target.files?.[0]
                    choose(f)
                    set({ ...draft, fileName: f?.name ?? '' })
                  }}
                />
              </label>
            </>
          )}
          <TeamField
            teams={teams}
            value={draft.team}
            onChange={(team) => set({ ...draft, team })}
          />
          <p className="text-sm text-ink-muted">
            Tenant-wide versions are selectable by all teams. A team version can only be selected by
            that team’s upstreams.
          </p>
          <Limits
            version={v}
            value={draft.settings}
            change={(settings) => set({ ...draft, settings })}
          />
          {v && (
            <section className="space-y-2 border-t border-line pt-4">
              <h2 className="font-semibold">Affected tools</h2>
              <p className="text-sm">
                Disabling this version or narrowing its scope can withdraw these tools. Settings
                changes apply to all consumers.
              </p>
              {!uses.length && <p>No saved mappings.</p>}
              {uses.map((x) => (
                <div key={JSON.stringify(x)} className="break-all">
                  <Link className="underline" to={'/upstreams/' + encodeURIComponent(x.upstream)}>
                    {x.upstream} / {x.tool}
                  </Link>{' '}
                  {!x.enabled && '· disabled'}{' '}
                  {x.server && (
                    <Link
                      className="underline"
                      to={'/virtual-servers/' + encodeURIComponent(x.server)}
                    >
                      → {x.server} / {x.exposed}
                    </Link>
                  )}
                </div>
              ))}
            </section>
          )}
        </fieldset>
        {error && <ErrorBox>{error}</ErrorBox>}
        <div className="flex gap-2">
          <button className={primary} disabled={busy || (!!v && !dirty)}>
            {busy ? 'Saving…' : v ? 'Save version' : 'Upload package'}
          </button>
          <button
            type="button"
            className={btn}
            disabled={busy}
            onClick={async () => {
              if (!dirty || (await confirm(discardConfirmation))) close()
            }}
          >
            Cancel
          </button>
        </div>
      </form>
      {v && <History id={v.id} />}
    </>
  )
}

export default function Plugins() {
  const [inventory, set] = useState<PluginInventory>(),
    [teams, setTeams] = useState<Team[]>([]),
    [selected, select] = useState<string>(),
    [notice, tell] = useState('')
  const { load, loading, readError } = useSources(() => [
    source('Plugins', api.plugins, set),
    source('Teams', api.teams, (r) => setTeams(r.items)),
  ])
  useEffect(() => {
    void load()
  }, [load])
  const v = inventory?.items.find((x) => x.id === selected)
  return (
    <div className="page-layout">
      <Link className={btn} to="/upstreams">
        Back to upstreams
      </Link>
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="page-title">Composite REST plugins</h1>
          <p className="page-description">
            Manage immutable package versions, visibility and execution limits.
          </p>
        </div>
        {selected === undefined && (
          <div className="flex flex-wrap gap-2">
            <button className={btn} disabled={loading} onClick={() => void load()}>
              Refresh versions
            </button>
            <button
              className={primary}
              disabled={!inventory || loading}
              onClick={() => {
                tell('')
                select('')
              }}
            >
              Upload plugin
            </button>
          </div>
        )}
      </header>
      {notice && <p role="status">{notice}</p>}
      {readError && (
        <ErrorBox onRetry={load} busy={loading}>
          {readError}
        </ErrorBox>
      )}
      {loading && <p role="status">Loading plugin inventory…</p>}
      {inventory &&
        (selected !== undefined ? (
          <Editor
            key={selected}
            inventory={inventory}
            version={v}
            teams={teams}
            close={() => {
              select(undefined)
              void load()
            }}
            saved={(item) => {
              tell(item.name + ' ' + item.version + ' saved.')
              select(undefined)
              void load()
            }}
          />
        ) : (
          <>
            {' '}
            <WarmBudget inventory={inventory} />{' '}
            <section className="surface-card divide-y divide-line">
              {!inventory.items.length && <p className="p-5">No versions uploaded yet.</p>}
              {inventory.items.map((x) => (
                <article
                  key={x.id}
                  className="flex flex-wrap items-center justify-between gap-3 p-5"
                >
                  <div className="min-w-0">
                    <h2 className="break-all font-semibold">
                      {x.name} · {x.version}
                    </h2>
                    <p className="text-sm">
                      {x.enabled ? 'Enabled' : 'Disabled'} · {x.team || 'Tenant-wide'} · Minimum
                      idle {x.settings.pool.minIdle ?? 'from gateway'} · {x.tools?.length ?? 0}{' '}
                      tools
                    </p>
                    <code className="break-all text-xs">{x.sha256}</code>
                  </div>
                  <button
                    className={btn}
                    onClick={() => {
                      tell('')
                      select(x.id)
                    }}
                  >
                    Manage version
                  </button>
                </article>
              ))}
            </section>
          </>
        ))}
    </div>
  )
}
