import { Checkbox, Switch } from '../SelectionControls'
import { useEffect, useMemo, useState } from 'react'
import { Wrench } from 'lucide-react'
import type { Tool, ToolSelection } from '../api'
import { ServerPanel } from '../connections/ServerPanels'
import { SearchField } from '../SearchControls'
import Select from '../Select'
import Button from '../Button'
import { LoadMore } from '../DataTable'
import { input } from '../styles'

export type ToolGroup = {
  slug: string
  name: string
  team?: string
  shared: boolean
  count?: number
  tools: Tool[]
}
export default function ToolPicker({
  groups,
  selected,
  disabled,
  loading,
  onBrowse,
  onRemove,
  onAdd,
}: {
  groups: ToolGroup[]
  selected: ToolSelection[]
  disabled: boolean
  loading: boolean
  onBrowse: (slug: string) => void
  onRemove: (tools: ToolSelection[]) => void
  onAdd: (tools: ToolSelection[], prefix: boolean) => void
}) {
  const [prefix, setPrefix] = useState(false)
  const [source, setSource] = useState('')
  const [team, setTeam] = useState('')
  const [scope, setScope] = useState('')
  const [query, setQuery] = useState('')
  const [opened, setOpened] = useState<Record<string, boolean>>({})
  const [limits, setLimits] = useState<Record<string, number>>({})
  const [hideSelected, setHideSelected] = useState(false)
  const [groupLimit, setGroupLimit] = useState(10)
  const [expanded, setExpanded] = useState(() => window.matchMedia('(min-width: 1280px)').matches)
  useEffect(() => {
    const media = window.matchMedia('(min-width: 1280px)')
    const change = () => setExpanded(media.matches)
    media.addEventListener('change', change)
    return () => media.removeEventListener('change', change)
  }, [])
  const reset = () => {
    setLimits({})
    setGroupLimit(10)
    setOpened({})
    setScope('')
  }
  const used = useMemo(() => {
    const bySlug = new Map<string, Set<string>>()
    for (const t of selected) {
      const names = bySlug.get(t.upstream) ?? new Set<string>()
      names.add(t.tool)
      bySlug.set(t.upstream, names)
    }
    return bySlug
  }, [selected])
  const teams = [...new Set(groups.flatMap((g) => (g.team ? [g.team] : [])))].sort()
  const sources = groups.filter(
    (g) => (!source || g.shared === (source === 'shared')) && (!team || team === g.team),
  )
  const search = query.trim().toLowerCase()
  const terms = search.split(/\s+/)
  const shown = sources
    .filter((g) => !scope || scope === g.slug)
    .map((g) => {
      const text = [g.name, g.slug, g.team].join(' ').toLowerCase()
      const tools = search
        ? g.tools.filter((t) => {
            const haystack = [text, t.name, t.description].join(' ').toLowerCase()
            return terms.every((word) => haystack.includes(word))
          })
        : g.tools
      return { ...g, tools }
    })
    .filter((g) => !search || g.tools.length)
  return (
    <details
      open={expanded}
      onToggle={(e) => setExpanded(e.currentTarget.open)}
      className="min-w-0 self-start"
    >
      <summary className="surface-card cursor-pointer p-4 font-medium xl:hidden">
        Add tools · {selected.length} selected
      </summary>
      <ServerPanel
        title="Tool picker"
        description="Select tools from your upstreams and shared catalogs."
        icon={Wrench}
      >
        <div className="panel-body space-y-3 border-b border-line">
          <SearchField
            label="Filter tools"
            value={query}
            onChange={(value) => {
              setOpened({})
              setQuery(value)
              setGroupLimit(10)
              setLimits({})
            }}
            placeholder="Search tools, upstreams or teams"
          />
          <div className="grid grid-cols-2 gap-2">
            <Select
              aria-label="Tool source"
              className={input}
              value={source}
              onChange={(e) => {
                setSource(e.target.value)
                reset()
              }}
            >
              <option value="">All sources</option>
              <option value="managed">Managed</option>
              <option value="shared">Shared</option>
            </Select>
            <Select
              aria-label="Tool team"
              className={input}
              value={team}
              onChange={(e) => {
                setTeam(e.target.value)
                reset()
              }}
            >
              <option value="">All teams</option>
              {teams.map((name) => (
                <option key={name} value={name}>
                  {name}
                </option>
              ))}
            </Select>
            <Select
              aria-label="Tool upstream"
              className={input + ' col-span-full'}
              value={scope}
              onChange={(e) => {
                reset()
                setScope(e.target.value)
                if (e.target.value) onBrowse(e.target.value)
              }}
            >
              <option value="">All upstreams</option>
              {sources.map((g) => (
                <option key={g.slug} value={g.slug}>
                  {g.name}
                  {g.count !== undefined
                    ? ' · ' + g.count + (g.count === 1 ? ' tool' : ' tools')
                    : ''}
                </option>
              ))}
            </Select>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-1">
            <Checkbox
              variant="plain"
              label="Hide selected tools"
              checked={hideSelected}
              onChange={(e) => {
                setHideSelected(e.target.checked)
                setLimits({})
              }}
            />
            {(scope || source || query || team || hideSelected) && (
              <Button
                variant="ghost"
                onClick={() => {
                  reset()
                  setTeam('')
                  setSource('')
                  setHideSelected(false)
                  setQuery('')
                }}
              >
                Clear picker filters
              </Button>
            )}
          </div>
          <details className="text-xs text-ink-muted">
            <summary className="cursor-pointer">
              Naming options · {prefix ? 'Always prefix' : 'Automatic'}
            </summary>
            <Switch
              label="Add upstream prefix to new tools"
              checked={prefix}
              disabled={disabled}
              onChange={(e) => setPrefix(e.target.checked)}
            />
            Matching names get a prefix automatically. Saved names and manual aliases stay
            unchanged.
          </details>
        </div>
        <div
          role="region"
          aria-label="Catalog results"
          className="max-h-[32rem] overflow-y-auto overscroll-contain panel-body space-y-3"
        >
          {loading && (
            <p role="status" className="text-sm">
              Loading stored tools…
            </p>
          )}
          {shown.slice(0, groupLimit).map((g) => {
            const names = used.get(g.slug)
            const remaining = g.tools.filter((t) => !names?.has(t.name))
            const checked = g.tools.length - remaining.length
            const listed = hideSelected ? remaining : g.tools
            const limit = limits[g.slug] ?? 25
            const open = opened[g.slug] ?? (!!search || scope === g.slug)
            const selection = (t: Tool) => ({ upstream: g.slug, tool: t.name })
            return (
              <details
                key={JSON.stringify([g.slug, scope, search, source, team])}
                open={open}
                onToggle={(e) => {
                  const next = e.currentTarget.open
                  if (next !== open) setOpened((prev) => ({ ...prev, [g.slug]: next }))
                  if (next && !g.tools.length) onBrowse(g.slug)
                }}
                className="rounded-xl border border-line bg-surface"
              >
                <summary className="cursor-pointer rounded-xl bg-canvas p-3 text-sm font-semibold break-words">
                  <span className="float-right ml-2 text-xs font-medium text-accent-700">
                    {checked} / {search ? g.tools.length : (g.count ?? '–')}
                  </span>
                  {g.name}
                  <span className="mt-1 block pl-4 text-xs font-normal text-ink-muted">
                    {g.shared ? 'Shared' : 'Managed'}
                    {g.team ? ' · ' + g.team : ''}
                    {g.name !== g.slug ? ' · ' + g.slug : ''}
                  </span>
                </summary>
                {open && (
                  <div className="p-2">
                    {!!remaining.length && (
                      <Button
                        variant="ghost"
                        disabled={disabled}
                        onClick={() => onAdd(remaining.map(selection), prefix)}
                      >
                        {search
                          ? 'Add ' +
                            remaining.length +
                            (remaining.length === 1 ? ' matching tool' : ' matching tools')
                          : 'Add all ' +
                            remaining.length +
                            (remaining.length === 1 ? ' remaining tool' : ' remaining tools')}
                      </Button>
                    )}
                    {g.tools.length > 0 && !remaining.length && (
                      <p className="p-2 text-xs text-ink-muted">
                        All matching tools are already selected.
                      </p>
                    )}
                    {listed.slice(0, limit).map((t) => {
                      const added = names?.has(t.name) ?? false
                      return (
                        <Checkbox
                          key={t.name}
                          className={
                            '[overflow-wrap:anywhere] rounded-lg px-2 ' +
                            (added ? 'bg-accent-50' : '')
                          }
                          variant="plain"
                          checked={added}
                          label={t.name}
                          description={
                            t.description && (
                              <span className="line-clamp-2" title={t.description}>
                                {t.description}
                              </span>
                            )
                          }
                          disabled={disabled}
                          onChange={() =>
                            added ? onRemove([selection(t)]) : onAdd([selection(t)], prefix)
                          }
                        />
                      )
                    })}
                    {listed.length > limit && (
                      <LoadMore
                        shown={limit}
                        total={listed.length}
                        noun="tools"
                        label="Show 25 more tools"
                        onLoad={() => setLimits((prev) => ({ ...prev, [g.slug]: limit + 25 }))}
                      />
                    )}
                    {!loading && !g.tools.length && (
                      <p className="text-xs text-ink-muted">
                        No stored tools available. Check upstream discovery.
                      </p>
                    )}
                  </div>
                )}
              </details>
            )
          })}
          {shown.length > groupLimit && (
            <LoadMore
              shown={groupLimit}
              total={shown.length}
              noun="upstreams"
              label="Show 10 more upstreams"
              onLoad={() => setGroupLimit((n) => n + 10)}
            />
          )}
          {!loading && !shown.length && (
            <p className="text-sm text-ink-muted">
              No matching tools. Try another upstream, team or search.
            </p>
          )}
        </div>
      </ServerPanel>
    </details>
  )
}
