import { useChangeMode } from '../changes'
import { Requests } from '../ChangeRequests'
import type { ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Context, sections, useUpstreamView } from './upstream-view'
import { ConfigurationFields } from '../configuration-access'
import ToolAccess from '../ownership/ToolAccess'
import { usePendingGrants } from '../ownership/usePendingGrants'
import { RecentChanges } from './History'
export function UpstreamViews({
  slug,
  history,
  create,
  children,
}: {
  slug: string
  history: boolean
  create: boolean
  children: ReactNode
}) {
  if (create) return <>{children}</>
  return (
    <SavedViews slug={slug} history={history}>
      {children}
    </SavedViews>
  )
}
function SavedViews({
  slug,
  history,
  children,
}: {
  slug: string
  history: boolean
  children: ReactNode
}) {
  const [params, set] = useSearchParams()
  const { allowed: access, counts } = usePendingGrants(slug)
  const requested = sections.find(([id]) => id === params.get('view'))?.[0] ?? 'configuration'
  const active =
    (requested === 'access' && !access) || (requested === 'changes' && !history)
      ? 'configuration'
      : requested
  return (
    <Context.Provider
      value={{
        active,
        go: (view) => set({ view }),
        slug,
        history,
        access,
        pending: counts[slug] ?? 0,
      }}
    >
      {children}
    </Context.Provider>
  )
}
export function UpstreamTabs() {
  const supported = useChangeMode() !== undefined
  const { active, slug, history, access, pending } = useUpstreamView()
  return (
    <>
      <nav aria-label="Upstream views" className="flex gap-5 overflow-x-auto border-b border-line">
        {sections.map(([id, label, Icon]) =>
          (id === 'requests' && !supported) ||
          (id === 'changes' && !history) ||
          (id === 'access' && !access) ? null : (
            <Link
              key={id}
              aria-current={active === id ? 'page' : undefined}
              className={
                'inline-flex shrink-0 items-center gap-2 border-b-2 px-1 pb-3 pt-1 text-sm font-medium ' +
                (active === id
                  ? 'border-accent-500 text-accent-700'
                  : 'border-transparent text-ink-muted hover:text-ink')
              }
              to={'?view=' + id}
            >
              <Icon aria-hidden className="icon-control" />
              {label}
              {id === 'access' && pending > 0 && (
                <span className="rounded-full bg-accent-50 px-2 text-xs text-accent-700">
                  {pending}
                </span>
              )}
            </Link>
          ),
        )}
      </nav>
      {active === 'access' && (
        <ConfigurationFields.Provider value={() => true}>
          <ToolAccess upstream={slug} />
        </ConfigurationFields.Provider>
      )}
      {active === 'requests' && <Requests target={{ kind: 'upstream', slug }} />}
      {active === 'changes' && <RecentChanges type="upstream" />}
    </>
  )
}
