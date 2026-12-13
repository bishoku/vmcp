import type { Relationship } from './model'
import type { useInventory } from './useInventory'
import { nodeId } from './flow'

type Inventory = Pick<
  ReturnType<typeof useInventory>,
  'servers' | 'upstreams' | 'keys' | 'bindings'
>
export type Selection = {
  server?: string
  upstream?: string
  tool?: string
  alias?: string
  source?: string
}
export const fields = ['server', 'upstream', 'tool', 'alias', 'source'] as const
export type Option = { group: string; label: string; value: Selection }
export function choices(data: Inventory, edges: Relationship[]) {
  const options: Option[] = []
  const add = (group: string, label: string, value: Selection) =>
    options.push({ group, label, value })
  for (const u of data.upstreams) add('Upstream', u.name + ' · ' + u.slug, { upstream: u.slug })
  for (const v of data.servers) add('Virtual server', v.name + ' · ' + v.slug, { server: v.slug })
  for (const k of data.keys) add('Agent key', k.slug, { source: nodeId('agent-key', k.slug) })
  for (const b of data.bindings) add('JWT binding', b.slug, { source: nodeId('binding', b.slug) })
  if (data.servers.some((v) => !v.authRequired))
    add('Anonymous', 'Anonymous', { source: nodeId('anonymous', 'Anonymous') })
  const seen = new Set<string>()
  for (const edge of edges)
    for (const c of edge.capabilities) {
      if (c.kind !== 'tool') continue
      const id = nodeId(c.upstream, c.original)
      if (!seen.has(id))
        add('Tool', c.upstream + ' / ' + c.original, { upstream: c.upstream, tool: c.original })
      seen.add(id)
      add('Exposed tool', edge.server + ' / ' + c.exposed, {
        server: edge.server,
        alias: c.exposed,
      })
    }
  return options
}

export function narrow(data: Inventory, edges: Relationship[], filter: Selection) {
  const { upstream, server, source, tool, alias } = filter
  const active = fields.some((k) => filter[k])
  if (!active) return { ...data, edges, active }
  const routes: Relationship[] = [],
    access: Relationship[] = []
  for (const edge of edges) {
    if (server && edge.server !== server) continue
    if (edge.kind !== 'upstream') {
      if (!source || source === nodeId(edge.kind, edge.from)) access.push(edge)
      continue
    }
    if (upstream && upstream !== edge.to) continue
    if (!tool && !alias) {
      routes.push(edge)
      continue
    }
    const capabilities = edge.capabilities.filter(
      (c) => c.kind === 'tool' && (!tool || c.original === tool) && (!alias || c.exposed === alias),
    )
    if (capabilities.length)
      routes.push({
        ...edge,
        capabilities,
        detail: capabilities
          .map((c) => c.original + ' → ' + c.exposed + ' (' + c.policy + ')')
          .join('; '),
      })
  }
  const grantServers = new Set(access.map((r) => r.server)),
    routeServers = new Set(routes.map((r) => r.server))
  const visible = (slug: string) =>
    (!server || slug === server) &&
    (!source || grantServers.has(slug)) &&
    (!(upstream || tool || alias) || routeServers.has(slug))
  const scoped = [...access, ...routes].filter((r) => visible(r.server))
  const sources = new Set(
    scoped.filter((e) => e.kind !== 'upstream').map((e) => nodeId(e.kind, e.from)),
  )
  const targets = new Set(scoped.filter((e) => e.kind === 'upstream').map((e) => e.to))
  const justUpstream = upstream && !server && !source && !tool && !alias
  const justSource = source && !server && !upstream && !tool && !alias
  const hasSource = (id: string) => sources.has(id) || (justSource && source === id)
  return {
    active,
    edges: scoped,
    servers: data.servers.filter((v) => visible(v.slug)),
    upstreams: data.upstreams.filter(
      (u) => targets.has(u.slug) || (justUpstream && u.slug === upstream),
    ),
    keys: data.keys.filter((k) => hasSource(nodeId('agent-key', k.slug))),
    bindings: data.bindings.filter((b) => hasSource(nodeId('binding', b.slug))),
  }
}

// Keep one block per mapping. Expand the identity cross product only for visible rows.
export function pathBlocks(edges: Relationship[]) {
  const sources = new Map<string, Relationship[]>()
  for (const e of edges)
    if (e.kind !== 'upstream') {
      const group = sources.get(e.server) ?? []
      group.push(e)
      sources.set(e.server, group)
    }
  return edges.flatMap((route) =>
    route.capabilities
      .filter((c) => c.kind === 'tool')
      .map((tool) => ({ route, tool, access: sources.get(route.server) ?? [] })),
  )
}
