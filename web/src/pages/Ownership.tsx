import { useConfigurationPermissions } from '../configuration-access'
import { useEffect, useState } from 'react'
import { Navigate, useSearchParams } from 'react-router-dom'
import { FolderKanban, Layers3, Plus, RefreshCw, Users } from 'lucide-react'
import { api, type Project, type Team, type VirtualServer } from '../api'
import { useNotifications } from '../notifications'
import { source, useSources } from '../requests'
import { btn, primary } from '../styles'
import { Badge } from '../Badge'
import Button from '../Button'
import { DataTable, LoadMore, RowActions } from '../DataTable'
import { EmptyState, LoadingState } from '../Feedback'
import { SearchField, ResultCount } from '../SearchControls'
import { useTableSort } from '../table-sorting'
import { ServerPanel, SummaryTile } from '../connections/ServerPanels'
import { ErrorBox } from '../ui'
import OwnershipEditor, { type OwnershipSelection } from '../ownership/OwnershipEditor'

const sections = [
  {
    id: 'teams',
    label: 'Teams',
    icon: Users,
    description: 'Map identity-provider groups to resource owners.',
  },
  {
    id: 'projects',
    label: 'Projects',
    icon: FolderKanban,
    description: 'Organize virtual servers under a single owner team.',
  },
] as const
const newTeam: Team = { slug: '', name: '', issuer: '', group: '', version: 0 }
const newProject: Project = { slug: '', name: '', ownerTeam: '', version: 0 }

export default function Ownership() {
  const [params] = useSearchParams()
  if (params.get('section') === 'access') {
    const next = new URLSearchParams(params)
    next.delete('section')
    return <Navigate replace to={'/tool-grants?' + next} />
  }
  return <Directory />
}
function Directory() {
  const teamAccess = useConfigurationPermissions('teams', '', ['manage'])
  const projectAccess = useConfigurationPermissions('projects', '', ['manage'])
  const [params, setParams] = useSearchParams()
  const section = sections.find((item) => item.id === params.get('section')) ?? sections[0]
  const [teams, setTeams] = useState<Team[]>([]),
    [projects, setProjects] = useState<Project[]>([])
  const [servers, setServers] = useState<VirtualServer[]>([])
  const [selection, setSelection] = useState<OwnershipSelection | null>(null)
  const { notify } = useNotifications()
  const [query, setQuery] = useState(''),
    [limit, setLimit] = useState(50)
  const { load, loading, readError } = useSources(() => [
    source('Teams', api.teams, (response) => setTeams(response.items)),
    source('Projects', api.projects, (response) => setProjects(response.items)),
    source('Virtual servers', api.listVirtualServers, setServers),
  ])
  useEffect(() => {
    const timer = setTimeout(() => {
      void load()
    }, 0)
    return () => clearTimeout(timer)
  }, [load])
  const teamName = (slug: string) =>
    teams.find((team) => team.slug === slug)?.name || slug || 'Default — unmanaged'
  const matches = (...values: string[]) =>
    values.join(' ').toLowerCase().includes(query.trim().toLowerCase())
  const shownTeams = teams.filter((team) => matches(team.name, team.slug, team.group, team.issuer))
  const shownProjects = projects.filter((project) =>
    matches(project.name, project.slug, teamName(project.ownerTeam)),
  )
  const teamSort = useTableSort(shownTeams, {
    Team: (team) => team.name,
    'Identity group': (team) => team.group,
    Projects: (team) => projects.filter((project) => project.ownerTeam === team.slug).length,
  })
  const projectSort = useTableSort(shownProjects, {
    Project: (project) => project.name,
    'Owner team': (project) => teamName(project.ownerTeam),
    'Virtual servers': (project) =>
      servers.filter((server) => (server.project || 'default') === project.slug).length,
  })

  const total = section.id === 'teams' ? teams.length : projects.length
  const count = section.id === 'teams' ? shownTeams.length : shownProjects.length
  const clear = () => {
    setQuery('')
    setLimit(50)
  }
  const create = () =>
    setSelection(
      section.id === 'teams'
        ? { kind: 'team', value: newTeam }
        : { kind: 'project', value: newProject },
    )
  const createLabel = section.id === 'teams' ? 'New team' : 'New project'
  const canCreate = section.id === 'teams' ? teamAccess.can('manage') : projectAccess.can('manage')
  const createBlocked = loading || (section.id === 'projects' && !!readError)
  const saved = async (title: string) => {
    setSelection(null)
    notify({ title })
    window.dispatchEvent(new Event('vmcp:ownership-changed'))
    await load()
  }
  const cell = 'panel-inset py-4'
  return (
    <div className="page-layout">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="page-title">Teams &amp; projects</h1>
          <p className="page-description mt-2 max-w-2xl text-sm leading-relaxed text-ink-muted">
            Manage resource ownership. Team membership stays in your identity provider.
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button
            loading={loading}
            className={btn}
            disabled={loading}
            onClick={() => {
              void load()
            }}
          >
            <RefreshCw aria-hidden="true" className="icon-inline" />
            Refresh list
          </Button>
          {canCreate && (
            <button className={primary} disabled={createBlocked} onClick={create}>
              <Plus aria-hidden="true" className="icon-control" />
              {createLabel}
            </button>
          )}
        </div>
      </header>
      {loading && <LoadingState compact label="Loading ownership configuration…" />}
      {readError && (
        <ErrorBox title="Saved configuration could not be loaded" onRetry={load} busy={loading}>
          {readError}. Available data remains visible; some sections may be incomplete.
        </ErrorBox>
      )}
      <div className="grid grid-cols-2 gap-3 xl:grid-cols-3">
        <SummaryTile
          label="Teams"
          value={teams.length}
          detail="Identity-provider group mappings"
          icon={Users}
        />
        <SummaryTile
          label="Projects"
          value={projects.length}
          detail="Including the Default workspace"
          icon={FolderKanban}
        />
        <SummaryTile
          label="Managed virtual servers"
          value={
            servers.filter((server) =>
              projects.some((project) => project.slug === server.project && project.ownerTeam),
            ).length
          }
          detail="Servers in team-owned projects"
          icon={Layers3}
        />
      </div>
      <nav aria-label="Ownership sections" className="flex flex-wrap gap-2">
        {sections.map((item) => (
          <button
            key={item.id}
            type="button"
            className={`${btn} aria-[current=page]:border-accent-100 aria-[current=page]:bg-accent-50 aria-[current=page]:text-accent-700`}
            aria-current={section.id === item.id ? 'page' : undefined}
            onClick={() => {
              setParams({ section: item.id })
              clear()
            }}
          >
            <item.icon aria-hidden="true" className="icon-inline" />
            {item.label}
          </button>
        ))}
      </nav>
      <ServerPanel title={section.label} description={section.description} icon={section.icon}>
        <div className="flex flex-wrap items-center gap-3 border-b border-line panel-body">
          <SearchField
            label={`Search ${section.label.toLowerCase()}`}
            value={query}
            onChange={(value) => {
              setQuery(value)
              setLimit(50)
            }}
            placeholder={
              section.id === 'teams'
                ? 'Name, identifier, group or issuer'
                : 'Name, identifier or owner'
            }
            className="w-full sm:max-w-sm"
          />
          <ResultCount
            matched={count}
            total={total}
            noun={section.id}
            busy={loading}
            note={readError ? 'last loaded configuration' : undefined}
          />
          {query && (
            <button className={btn} onClick={clear}>
              Clear filters
            </button>
          )}
        </div>
        {section.id === 'teams' && count > 0 && (
          <DataTable
            caption="Configured teams"
            columns={['Team', 'Identity group', 'Projects', 'Actions']}
            sorting={teamSort}
            actions={3}
          >
            {teamSort.rows.slice(0, limit).map((team) => (
              <tr key={team.slug} className="border-t border-line hover:bg-canvas/50">
                <td className={cell}>
                  <button
                    className="text-left font-medium text-accent-700 hover:underline break-words"
                    onClick={() => setSelection({ kind: 'team', value: team })}
                  >
                    {team.name}
                  </button>
                  <p className="mt-1 font-mono text-xs text-ink-muted break-all">{team.slug}</p>
                </td>
                <td className={`${cell} max-w-sm`}>
                  <p className="break-all">{team.group}</p>
                  <p className="mt-1 text-xs text-ink-muted break-all">{team.issuer}</p>
                </td>
                <td className={cell}>
                  {projects.filter((project) => project.ownerTeam === team.slug).length}
                </td>
                <td className={cell}>
                  <RowActions label={`Actions for ${team.name}`}>
                    <button
                      className={btn}
                      onClick={() => setSelection({ kind: 'team', value: team })}
                    >
                      View team
                    </button>
                  </RowActions>
                </td>
              </tr>
            ))}
          </DataTable>
        )}
        {section.id === 'projects' && count > 0 && (
          <DataTable
            caption="Configured projects"
            columns={['Project', 'Owner team', 'Virtual servers', 'Actions']}
            sorting={projectSort}
            actions={3}
          >
            {projectSort.rows.slice(0, limit).map((project) => (
              <tr key={project.slug} className="border-t border-line hover:bg-canvas/50">
                <td className={cell}>
                  <button
                    className="text-left font-medium text-accent-700 hover:underline break-words"
                    onClick={() => setSelection({ kind: 'project', value: project })}
                  >
                    {project.name}
                  </button>
                  <p className="mt-1 font-mono text-xs text-ink-muted break-all">{project.slug}</p>
                </td>
                <td className={cell}>
                  {project.ownerTeam ? (
                    <span className="break-words">{teamName(project.ownerTeam)}</span>
                  ) : (
                    <Badge>Unmanaged</Badge>
                  )}
                </td>
                <td className={cell}>
                  {
                    servers.filter((server) => (server.project || 'default') === project.slug)
                      .length
                  }
                </td>
                <td className={cell}>
                  <RowActions label={`Actions for ${project.name}`}>
                    <button
                      className={btn}
                      onClick={() => setSelection({ kind: 'project', value: project })}
                    >
                      View project
                    </button>
                  </RowActions>
                </td>
              </tr>
            ))}
          </DataTable>
        )}
        {!loading && count === 0 && (
          <EmptyState
            icon={section.icon}
            title={
              readError
                ? `${section.label} unavailable`
                : query
                  ? 'No matching results'
                  : section.id === 'teams'
                    ? 'No teams yet'
                    : 'No projects yet'
            }
            description={
              readError
                ? 'Retry loading before assuming there are no saved records.'
                : query
                  ? 'Try another search or clear the filters.'
                  : section.id === 'teams'
                    ? 'Map an identity group to a team, then assign it to projects and upstreams.'
                    : 'Create a project to organize virtual servers and assign their owner.'
            }
            actions={
              query ? (
                <button className={btn} onClick={clear}>
                  Clear filters
                </button>
              ) : canCreate && !createBlocked ? (
                <button className={btn} onClick={create}>
                  {createLabel}
                </button>
              ) : undefined
            }
          />
        )}
        {count > 0 && (
          <LoadMore
            shown={Math.min(limit, count)}
            total={count}
            noun={section.id}
            label="Show 50 more"
            onLoad={() => setLimit((value) => value + 50)}
          />
        )}
      </ServerPanel>
      <p className="text-xs leading-relaxed text-ink-muted">
        {section.id === 'teams'
          ? 'The issuer and group affect team membership and sign-in. Changing them requires teams.manage. Platform admins manage separate claim mappings in Access Management.'
          : 'Upstream ownership is configured independently on each upstream.'}
      </p>
      {selection && (
        <OwnershipEditor
          selection={selection}
          teams={teams}
          onClose={() => setSelection(null)}
          onSaved={saved}
        />
      )}
    </div>
  )
}
