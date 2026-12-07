import { useEffect, useState, useRef } from 'react'
import { Link, useLocation, useMatch, useNavigate, useSearchParams } from 'react-router-dom'
import {
  Boxes,
  History as HistoryIcon,
  Package,
  Plus,
  RefreshCw,
  Settings2,
  ShieldCheck,
  Upload,
} from 'lucide-react'
import Button from '../Button'
import Select from '../Select'
import { FormField } from '../FormField'
import { Checkbox, Switch } from '../SelectionControls'
import { SearchField } from '../SearchControls'
import { DataTable } from '../DataTable'
import { StatusBadge } from '../Badge'
import { LoadingState } from '../Feedback'
import { ServerPanel } from '../connections/ServerPanels'
import { useNotifications } from '../notifications'
import { PluginOverview, Usage, SavedLimits } from './PluginOverview'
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

import { useDraft, useOperation } from '../interaction'
import EditorSaveBar from '../connections/EditorSaveBar'
import { useConfirm } from '../confirmation'
import { BackLink, TeamField } from './composite-ui'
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
    <ServerPanel
      title="Configuration history"
      description="Inspect earlier settings and who changed them."
      icon={HistoryIcon}
    >
      <div className="panel-body space-y-3">
        {done && !items.length && <p>No changes recorded.</p>}
        {items.map((x) => (
          <details key={x.revision}>
            <summary className="cursor-pointer text-sm">
              Revision {x.revision} · {new Date(x.changedAt).toLocaleString()} · {x.actor.id}
            </summary>
            <div className="mt-3 space-y-3">
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <StatusBadge status={x.configuration.enabled ? 'enabled' : 'disabled'} />
                {x.configuration.scope === 'tenant'
                  ? 'Tenant-wide'
                  : 'Team · ' + x.configuration.teamId}{' '}
                · Settings revision {x.configuration.settingsRevision}
              </div>
              <SavedLimits settings={x.configuration.settings} />
              <details>
                <summary className="cursor-pointer text-xs text-accent-700">
                  Raw configuration
                </summary>{' '}
                <pre className="surface-inset mt-2 overflow-auto p-3 text-xs">
                  {JSON.stringify(x.configuration, null, 2)}
                </pre>
              </details>
            </div>
          </details>
        ))}
        {error && <ErrorBox>{error}</ErrorBox>}
        {!done && (
          <button className={btn} disabled={busy} onClick={() => void more()}>
            {items.length ? 'Older changes' : 'Load history'}
          </button>
        )}
      </div>
    </ServerPanel>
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
    <FormField name={label} label={label}>
      <input
        className={input}
        type="number"
        min={min}
        max={max}
        required
        value={Number.isNaN(n) ? '' : n}
        onChange={(e) => update(e.target.valueAsNumber)}
      />
    </FormField>
  )
  return (
    <>
      <ServerPanel
        title="Execution limits"
        description="Gateways apply saved changes on refresh. Changing limits replaces pools and can interrupt active calls."
        icon={Settings2}
      >
        <div className="panel-body grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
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
          {number('Timeout (ms)', v.timeoutMs, 1, 60000, (timeoutMs) =>
            change({ ...v, timeoutMs }),
          )}
          {number('Data budget (bytes)', v.bytes, 1, 16777216, (bytes) => change({ ...v, bytes }))}
        </div>
      </ServerPanel>
      <ServerPanel
        title="Instance pool"
        description="Each instance serves one call at a time. Memory may retain caller data after SDK reset. Deploy only reviewed, stateless plugins."
        icon={Boxes}
      >
        <div className="panel-body space-y-4">
          <Checkbox
            label="Use the gateway minimum idle setting"
            checked={pool.minIdle == null}
            onChange={(e) =>
              change({ ...v, pool: { ...pool, minIdle: e.target.checked ? undefined : 0 } })
            }
          />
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
            Instances above the retained memory limit are discarded after use. Zero uses the
            instance memory limit. Idle timeout applies only above the warm target.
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
      </ServerPanel>
    </>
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
    [error, fail] = useState('')
  const { busy, run } = useOperation()
  const confirm = useConfirm()
  const form = useRef<HTMLFormElement>(null)
  const uses = inventory.uses.filter((x) => x.pluginId === v?.id)
  async function save() {
    if (busy) return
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
    if (
      v &&
      (v.enabled !== draft.enabled || (v.team ?? '') !== draft.team) &&
      !(await confirm({
        title: 'Change availability for ' + v.name + ' · ' + v.version + '?',
        description:
          'This can change which upstreams may use this version and withdraw published tools. Review the listed mappings before saving.',
        confirmLabel: 'Save availability',
        tone: 'warning',
      }))
    )
      return
    let result: PluginVersion | undefined
    await run(async () => {
      try {
        result = v
          ? await api.updatePlugin(v.id, v.revision, { ...config, enabled: draft.enabled })
          : await api.uploadPlugin(file!, { ...config, repository: draft.repository.trim() })
        reset(draft)
      } catch (e) {
        fail(problem(e))
        document.getElementById('main-content')?.scrollTo?.({ top: 0 })
      }
    })
    if (result) saved(result)
  }
  const limits = (
    <Limits version={v} value={draft.settings} change={(settings) => set({ ...draft, settings })} />
  )
  return (
    <form
      ref={form}
      className="layout-stack"
      onSubmit={(e) => {
        e.preventDefault()
        void save()
      }}
    >
      <header>
        <h1 className="page-title break-words">
          {v ? 'Edit ' + v.name + ' · ' + v.version : 'Upload plugin version'}
        </h1>
        <p className="page-description">
          {v
            ? 'Change availability and runtime settings for this version. Upload a new version to change the package or tools.'
            : 'Upload a package built with the vMCP CLI. Its manifest supplies the plugin name, version and tools.'}
        </p>
      </header>
      <EditorSaveBar
        status={v ? 'Editing revision ' + v.revision : 'New plugin version'}
        detail={
          v
            ? 'Changes apply to all upstreams using this version.'
            : 'Review the package and access scope before uploading.'
        }
        busy={busy}
        disabled={!!v && !dirty}
        saveLabel={v ? 'Save version' : 'Upload package'}
        onCancel={close}
        onSave={() => form.current?.requestSubmit()}
      />
      {error && <ErrorBox>{error}</ErrorBox>}
      <fieldset disabled={busy} className="min-w-0 space-y-5">
        {!v && (
          <ServerPanel
            title="Plugin package"
            description="The version becomes available after validation. Only upload reviewed code."
            icon={Upload}
          >
            <div className="panel-body grid gap-5 sm:grid-cols-2">
              <FormField
                name="package"
                label="CLI package (up to 16 MiB)"
                required
                hint="Select the .vmcp package containing the manifest and WASM module."
              >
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
              </FormField>
              <FormField
                name="repository"
                label="Repository URL"
                required
                hint="Recorded for traceability. vMCP does not verify the source."
              >
                <input
                  type="url"
                  required
                  placeholder="https://github.com/organization/repository"
                  className={input}
                  value={draft.repository}
                  onChange={(e) => set({ ...draft, repository: e.target.value })}
                />
              </FormField>
            </div>
          </ServerPanel>
        )}
        <ServerPanel
          title="Availability"
          description="Choose which composite upstreams can use this version."
          icon={ShieldCheck}
        >
          <div className="panel-body grid items-start gap-5 sm:grid-cols-2">
            <TeamField
              visibility
              teams={teams}
              value={draft.team}
              onChange={(team) => set({ ...draft, team })}
            />
            {v && (
              <Switch
                label="Enable this version"
                description="Disabling this version can withdraw tools from virtual servers."
                checked={draft.enabled}
                onChange={(e) => set({ ...draft, enabled: e.target.checked })}
              />
            )}
          </div>
        </ServerPanel>
        {v && uses.length > 0 && <Usage uses={uses} />}
        {v ? (
          limits
        ) : (
          <details
            className="space-y-4"
            onInvalidCapture={(e) => {
              e.currentTarget.open = true
            }}
          >
            <summary className="surface-card cursor-pointer p-5 text-sm font-semibold">
              Execution limits and instance pool{' '}
              <span className="ml-2 font-normal text-ink-muted">
                Optional · {draft.settings.memoryMiB} MiB · {draft.settings.calls} calls ·{' '}
                {draft.settings.timeoutMs} ms
              </span>
            </summary>
            {limits}
          </details>
        )}
      </fieldset>
    </form>
  )
}

const versionPath = (id: string) => '/plugins/versions/' + encodeURIComponent(id)

function DeleteVersion({
  version,
  used,
  deleted,
  refresh,
}: {
  version: PluginVersion
  used: boolean
  deleted: () => void
  refresh: () => void
}) {
  const confirm = useConfirm()
  const { busy, run } = useOperation()
  const [error, fail] = useState('')
  async function remove() {
    if (
      used ||
      busy ||
      !(await confirm({
        title: 'Delete ' + version.name + ' · ' + version.version + '?',
        description:
          'This permanently removes this version and its settings history. Audit events and packages shared with other versions are retained.',
        confirmLabel: 'Permanently delete',
        tone: 'danger',
      }))
    )
      return
    await run(async () => {
      fail('')
      try {
        await api.deletePlugin(version.id, version.revision)
      } catch (e) {
        fail(problem(e))
        refresh()
        return
      }
      deleted()
    })
  }
  return (
    <section className="layout-stack">
      {used && (
        <p>
          To delete this version, remove or change its upstream mappings, including disabled
          upstreams.
        </p>
      )}
      {error && <ErrorBox>{error}</ErrorBox>}
      <div>
        <Button variant="danger-outline" loading={busy} disabled={used} onClick={remove}>
          Delete version
        </Button>
      </div>
    </section>
  )
}

export default function Plugins() {
  const { pathname, search } = useLocation()
  const navigate = useNavigate()
  const { notify } = useNotifications()
  const [params, setParams] = useSearchParams()
  const query = params.get('q') ?? '',
    status = params.get('status') ?? ''
  function filter(key: string, value: string) {
    const next = new URLSearchParams(params)
    if (value) next.set(key, value)
    else next.delete(key)
    setParams(next, { replace: true })
  }
  const upload = !!useMatch('/plugins/upload')
  const edit = useMatch('/plugins/versions/:id/edit')
  const detail = useMatch('/plugins/versions/:id')
  const id = edit?.params.id ?? detail?.params.id
  const list = '/plugins' + search
  const [inventory, set] = useState<PluginInventory>(),
    [teams, setTeams] = useState<Team[]>([])
  const { load, loading, readError } = useSources(() => [
    source('Plugins', api.plugins, set),
    source('Teams', api.teams, (r) => setTeams(r.items)),
  ])
  useEffect(() => {
    void load()
  }, [load])
  useEffect(() => {
    document.getElementById('main-content')?.scrollTo?.({ top: 0 })
  }, [pathname])
  const v = inventory?.items.find((x) => x.id === id)
  const back = edit && v ? versionPath(v.id) + search : list
  const isList = !id && !upload
  const rows = (inventory?.items ?? []).filter(
    (x) =>
      (!status || x.enabled === (status === 'enabled')) &&
      [x.name, x.version, x.team || 'Tenant-wide', x.repository]
        .join(' ')
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  )
  return (
    <div className="page-layout">
      {isList ? (
        <BackLink to="/upstreams" label="Back to upstreams" />
      ) : (
        <BackLink to={back} label={edit && v ? 'Back to version' : 'All plugin versions'} />
      )}
      {isList && (
        <header className="flex flex-wrap items-start justify-between gap-4">
          <div>
            <h1 className="page-title">Composite REST plugins</h1>
            <p className="page-description">
              Upload WASM packages and manage access, tools and execution limits for each version.
            </p>
          </div>
          <div className="flex flex-wrap gap-2">
            <Button loading={loading} onClick={() => void load()}>
              <RefreshCw className="icon-control" aria-hidden />
              Refresh
            </Button>
            <Link className={primary} to={'/plugins/upload' + search}>
              <Plus className="icon-control" aria-hidden />
              Upload plugin
            </Link>
          </div>
        </header>
      )}
      {readError && (
        <ErrorBox onRetry={load} busy={loading}>
          {readError}
        </ErrorBox>
      )}
      {loading && !inventory && <LoadingState label="Loading plugin inventory…" />}
      {inventory &&
        (isList ? (
          <>
            <ServerPanel
              title="Plugin versions"
              description="Open a version to inspect its tools, see where it is used or edit its settings."
              icon={Package}
            >
              <div className="panel-body flex flex-wrap items-end gap-3">
                <SearchField
                  label="Search versions"
                  placeholder="Search by plugin, version, team or repository"
                  value={query}
                  onChange={(q) => filter('q', q)}
                  className="min-w-0 flex-[1_1_16rem]"
                />
                <Select
                  aria-label="Version status"
                  className={input + ' sm:w-44'}
                  value={status}
                  onChange={(e) => filter('status', e.target.value)}
                >
                  <option value="">All statuses</option>
                  <option value="enabled">Enabled</option>
                  <option value="disabled">Disabled</option>
                </Select>
                {(query || status) && (
                  <Button onClick={() => setParams({}, { replace: true })}>Clear filters</Button>
                )}
              </div>
              {rows.length ? (
                <DataTable
                  caption="Plugin versions"
                  columns={['Plugin', 'Version', 'Status', 'Available to', 'Tools', 'Actions']}
                  actions={5}
                >
                  {rows.map((x) => (
                    <tr key={x.id}>
                      <td>
                        <Link
                          className="break-all font-medium text-accent-700 hover:underline"
                          to={versionPath(x.id) + search}
                        >
                          {x.name}
                        </Link>
                      </td>
                      <td className="break-all">{x.version}</td>
                      <td>
                        <StatusBadge status={x.enabled ? 'enabled' : 'disabled'} />
                      </td>
                      <td>{x.team ? 'Team · ' + x.team : 'Tenant-wide'}</td>
                      <td>{x.tools?.length ?? 0}</td>
                      <td>
                        <Link
                          className={btn}
                          aria-label={'View ' + x.name + ' ' + x.version}
                          to={versionPath(x.id) + search}
                        >
                          View version
                        </Link>
                      </td>
                    </tr>
                  ))}
                </DataTable>
              ) : (
                <p className="panel-body supporting-copy">
                  {inventory.items.length
                    ? 'No versions match these filters.'
                    : 'No versions uploaded yet. Upload a plugin to make its tools available for mapping.'}
                </p>
              )}
            </ServerPanel>
            {inventory.items.length > 0 && <WarmBudget inventory={inventory} />}
          </>
        ) : !upload && !v ? (
          <ErrorBox onRetry={load} busy={loading}>
            This version is unavailable. Return to the plugin list or refresh your access.
          </ErrorBox>
        ) : upload || edit ? (
          <Editor
            key={pathname}
            inventory={inventory}
            teams={teams}
            version={v}
            close={() => navigate(back, { replace: true })}
            saved={(item) => {
              set({
                ...inventory,
                items: [item, ...inventory.items.filter((x) => x.id !== item.id)],
              })
              notify({
                title: upload ? 'Plugin uploaded' : 'Version saved',
                description: item.name + ' · ' + item.version,
              })
              navigate(versionPath(item.id) + search, { replace: true })
              void load()
            }}
          />
        ) : (
          v && (
            <>
              <PluginOverview
                version={v}
                uses={inventory.uses.filter((x) => x.pluginId === v.id)}
                edit={versionPath(v.id) + '/edit' + search}
              />
              <History key={v.id} id={v.id} />
              <DeleteVersion
                key={'delete-' + v.id}
                version={v}
                used={inventory.uses.some((x) => x.pluginId === v.id)}
                refresh={() => void load()}
                deleted={() => {
                  set({ ...inventory, items: inventory.items.filter((x) => x.id !== v.id) })
                  notify({
                    title: 'Plugin version deleted',
                    description: v.name + ' · ' + v.version,
                  })
                  navigate(list, { replace: true })
                  void load()
                }}
              />
            </>
          )
        ))}
    </div>
  )
}
