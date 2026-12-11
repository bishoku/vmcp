import type { ConfigurationCheck, ConfigurationAccess } from './api'

export type Summary = {
  authorizationRevision: number
  readable: Record<string, boolean>
  permissions: Record<string, string[]>
}
type Resolve = { resource: string; targets: string[]; actions: string[] }
const families = new Map(
  Object.entries({
    upstreams: 'upstreams',
    plugins: 'plugins',
    certificates: 'certificates',
    'virtual-servers': 'virtual_servers',
    'agent-keys': 'agent_keys',
    'identity-bindings': 'identity_bindings',
    'admin-tokens': 'control_tokens',
    teams: 'teams',
    projects: 'projects',
    'tool-grants': 'tool_grants',
    info: 'platform',
    'audit-settings': 'audit',
    export: 'config',
    omni: 'omni',
    'tool-catalog': 'tool_catalog',
    'admission-settings': 'admission',
    'invocation-security': 'invocation_security',
  }),
)
const targeted = new Set([
  'upstreams',
  'virtual_servers',
  'agent_keys',
  'identity_bindings',
  'control_tokens',
  'teams',
  'projects',
])
export function collection(path: string) {
  const match = /^\/([^/?]+)(?:\?.*)?$/.exec(path)
  return match ? families.get(match[1]) : undefined
}
// Instances belong to one authenticated identity. Only presentation decisions
// live here. Never retain request bodies, credentials or operation approvals.
export class PermissionSession {
  private overview?: Promise<Summary>
  private targets = new Map<string, boolean>()
  private load: () => Promise<Summary>
  private resolve: (input: Resolve) => Promise<Summary>
  constructor(load: () => Promise<Summary>, resolve: (input: Resolve) => Promise<Summary>) {
    this.load = load
    this.resolve = resolve
  }
  summary() {
    return (this.overview ??= this.load().catch((error) => {
      this.overview = undefined
      throw error
    }))
  }
  async inspect(
    checks: ConfigurationCheck[],
    exact: (checks: ConfigurationCheck[]) => Promise<ConfigurationAccess>,
  ): Promise<ConfigurationAccess> {
    const summary = await this.summary()
    const allowed = checks.map(() => false)
    const dynamic: number[] = []
    type Entry = { index: number; slug: string; action: string; key: string }
    const groups = new Map<string, Entry[]>()
    checks.forEach((check, index) => {
      if (check.method !== 'GET' || check.body !== undefined) {
        dynamic.push(index)
        return
      }
      const resourceRead =
        /^\/(upstreams|virtual-servers)\/([a-z0-9_-]+)(?:\/(tools|catalog))?(?:\?.*)?$/.exec(
          check.path,
        )
      if (
        resourceRead &&
        !check.permission &&
        (!resourceRead[3] || resourceRead[1] === 'upstreams')
      ) {
        const [, root, slug, child] = resourceRead
        check = {
          method: 'GET',
          path: '/' + root + '/' + slug,
          permission: families.get(root) + '.' + (child ? 'catalog.read' : 'read'),
        }
      }
      const [, root, slug, extra] = check.path.split('/')
      const family = families.get(root)
      if (!family || extra !== undefined) {
        dynamic.push(index)
        return
      }
      if (!check.permission) {
        if (!slug && Object.hasOwn(summary.readable, family)) {
          allowed[index] = summary.readable[family] === true
          return
        }
        dynamic.push(index)
        return
      }
      const action =
        check.permission === 'ownership.transfer'
          ? check.permission
          : check.permission.slice(family.length + 1)
      if (check.permission !== family + '.' + action && check.permission !== 'ownership.transfer') {
        dynamic.push(index)
        return
      }
      if (!slug && Object.hasOwn(summary.permissions, family)) {
        allowed[index] =
          Array.isArray(summary.permissions[family]) && summary.permissions[family].includes(action)
        return
      }
      if (!slug || !targeted.has(family)) {
        dynamic.push(index)
        return
      }
      const key = JSON.stringify([family, slug, action])
      if (this.targets.has(key)) {
        allowed[index] = this.targets.get(key) === true
        return
      }
      const entries = groups.get(family) ?? []
      entries.push({ index, slug, action, key })
      groups.set(family, entries)
    })
    await Promise.all(
      [...groups].map(async ([resource, entries]) => {
        const actions = [...new Set(entries.map((e) => e.action))]
        const targets = [...new Set(entries.map((e) => e.slug))]
        const size = Math.floor(64 / actions.length)
        if (!size) throw new Error('Too many permission actions')
        for (let i = 0; i < targets.length; i += size) {
          const batch = targets.slice(i, i + size)
          const result = await this.resolve({ resource, targets: batch, actions })
          for (const e of entries) {
            if (!batch.includes(e.slug)) continue
            const granted = result.permissions[e.slug]
            allowed[e.index] = Array.isArray(granted) && granted.includes(e.action)
            this.targets.set(e.key, allowed[e.index])
          }
        }
      }),
    )
    if (dynamic.length) {
      const result = await exact(dynamic.map((i) => checks[i]))
      if (result.allowed.length === dynamic.length)
        dynamic.forEach((index, i) => {
          allowed[index] = result.allowed[i] === true
        })
    }
    return { authorizationRevision: summary.authorizationRevision, allowed }
  }
}
