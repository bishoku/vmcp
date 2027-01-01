import { requiresReview, reviewWrite, type ChangeRequest } from './changes'
import type { RoleAssignment, AssignmentInput } from './authorization/client'
export type TokenGrant = Omit<AssignmentInput, 'principal' | 'mappingId'>
type TokenRef = Pick<RoleAssignment, 'id' | 'version'>
export type TokenSnapshot = { items: RoleAssignment[]; etag: string }
export type TokenChanges = {
  add: TokenGrant[]
  update: (TokenGrant & TokenRef)[]
  remove: TokenRef[]
  roleVersions: Record<string, number>
}
import { PermissionSession, collection, type Summary } from './permission-session'
import { authorizationClient } from './authorization/client'
// Thin typed client for the vMCP control plane (api/openapi.yaml).
// Token login is deliberately memory-only. SSO uses the server's session cookie.
const downloadedConfiguration = new Set<string>()
let configurationIdentityRevision = 0
let session: PermissionSession | undefined
function ensureIdentity(revision: number) {
  if (revision !== configurationIdentityRevision)
    throw new ApiError(
      403,
      'Your session changed. Reload before continuing.',
      'configuration_identity_changed',
    )
}
function newSession() {
  const revision = configurationIdentityRevision
  return new PermissionSession(
    () => request<Summary>('GET', '/me/permissions'),
    (input) => {
      ensureIdentity(revision)
      return request<Summary>('POST', '/me/permissions/resolve', input)
    },
  )
}
export const resetConfigurationIdentity = (discovery = false) => {
  configurationIdentityRevision++
  session = discovery ? newSession() : undefined
  pendingReads.clear()
  downloadedConfiguration.clear()
}
export interface ConfigurationCheck {
  method: string
  path: string
  body?: unknown
  permission?: string
}
export interface ConfigurationAccess {
  authorizationRevision: number
  allowed: boolean[]
}
let token = ''
try {
  localStorage.removeItem('vmcp.adminToken')
} catch {
  /* Storage may be disabled; token login still works. */
}
export const getToken = () => token
export const setToken = (value: string) => {
  token = value
  resetConfigurationIdentity()
}
export const clearToken = () => {
  token = ''
  resetConfigurationIdentity()
}

export interface NodeHealth {
  node: string
  state: 'healthy' | 'unhealthy'
  breaker: 'closed' | 'open' | 'half_open'
  url: string
  latencyMs: number
  error: string | null
  checkedAt: string
}

export interface CertInfo {
  subject: string
  notAfter: string
}

export interface UpstreamTLS {
  caPem: string
  serverName: string
  clientCertPem: string
  hasClientKey: boolean
  caCerts: CertInfo[]
  clientCert: CertInfo | null
}

/** Writable TLS block. clientKeyPem is write-only; omitted keeps the stored key. */
export interface UpstreamTLSInput {
  caPem?: string
  serverName?: string
  clientCertPem?: string
  clientKeyPem?: string
}

export interface UpstreamAuth {
  type: 'none' | 'oauth_client_credentials'
  tokenUrl?: string
  clientId?: string
  scopes?: string[]
  audience?: string
  hasClientSecret?: boolean
}

export interface UpstreamAuthInput {
  type: 'none' | 'oauth_client_credentials'
  tokenUrl?: string
  clientId?: string
  clientSecret?: string
  scopes?: string[]
  audience?: string
}

export interface RESTImportOperation {
  id: string
  method: string
  path: string
  summary: string
  tags: string[]
  operation?: RESTOperation
  repairDraft?: RESTOperation
  warnings: string[]
  errors: string[]
}
export interface RESTImportResult {
  title: string
  version: string
  servers: string[]
  warnings: string[]
  operations: RESTImportOperation[]
}
export interface RESTAuth {
  type: 'none' | 'basic' | 'bearer' | 'oauth2'
  username?: string
  password?: string
  token?: string
  tokenUrl?: string
  clientId?: string
  clientSecret?: string
  scopes?: string[]
  audience?: string
  tokenAuthMethod?: 'client_secret_basic' | 'client_secret_post'
  hasPassword?: boolean
  hasToken?: boolean
  hasClientSecret?: boolean
}
export interface MockRule {
  name: string
  priority: number
  request?: Record<string, unknown>
  response: {
    status: number
    headers?: Record<string, string>
    jsonBody?: unknown
    body?: string
    fixedDelayMilliseconds?: number
    transformers?: string[]
  }
}
export interface MockStatus {
  state: 'active' | 'pending' | 'disabled' | 'unavailable'
  message?: string
  ruleCount?: number
  namespace?: string
}
export interface RESTOperation {
  mockRules?: MockRule[]
  name: string
  description: string
  enabled: boolean
  method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'
  path: string
  parameters: {
    name: string
    in: 'path' | 'query'
    required: boolean
    pathMode?: 'relative'
    exposeToMcp?: boolean
    defaultValue?: string | number | boolean
    schema: Record<string, unknown>
  }[]
  bodyArgumentName?: string
  bodySchema?: unknown
  responseFormat?: 'json' | 'text'
  responseSchema?: unknown
  responseFields?: string[]
  responseFieldPaths?: string[][]
  successStatuses?: number[]
  headers?: Record<string, string>
  headerNames?: string[]
  readOnly: boolean
}
export interface RESTConfig {
  mock?: { namespace?: string }
  auth: RESTAuth
  forwardIdentity: boolean
  requireIdentity: boolean
  allowInsecureHttp: boolean
  timeoutSeconds: number
  operations: RESTOperation[]
}

export interface RequestHeaderMapping {
  source: string
  target: string
  required?: boolean
}

export interface CallerContextConfig {
  enabled: boolean
  namespaces: CallerNamespace[]
}

export interface CallerNamespace {
  metaKey: string
  fields: { name: string; header?: string; bearer?: boolean; required?: boolean }[]
}

export interface LocalParameter {
  name: string
  type: 'string' | 'boolean' | 'string[]'
  required?: boolean
  choices?: string[]
  default?: string | boolean | string[]
}
export interface LocalTool {
  name: string
  description: string
  parameters: LocalParameter[]
  response: string
}
export interface RESTQuota {
  uses?: { upstream: string; tool: string; operation: string }[]
  upstreamId: string
  revision: number
  concurrent: number
  perMinute: number
}
export interface PluginSettings {
  memoryMiB: number
  calls: number
  parallel: number
  timeoutMs: number
  bytes: number
  pool: {
    minIdle?: number
    retainMiB: number
    idleSeconds: number
    lifetimeSeconds: number
    uses: number
  }
}
export interface PluginConfiguration {
  scope: 'tenant' | 'team'
  team?: string
  enabled: boolean
  settings: PluginSettings
}
export interface PluginOption {
  id: string
  name: string
  version: string
  sha256: string
  tools: {
    name: string
    description?: string
    dependencies: string[]
    inputSchema: unknown
    outputSchema: unknown
  }[]
}
export interface PluginVersion extends PluginOption, PluginConfiguration {
  repository: string
  revision: number
  settingsRevision: number
  sourceCheck?: string
  minPages: number
  abi: string
  bindingEligible: boolean
  uploadedBy: { id: string }
  uploadedAt: string
}
export interface PluginInventory {
  defaults: PluginSettings
  items: PluginVersion[]
  uses: {
    pluginId: string
    upstream: string
    tool: string
    enabled: boolean
    server?: string
    exposed?: string
  }[]
}
export interface PluginChange {
  revision: number
  changedAt: string
  actor: { id: string }
  configuration: {
    teamId?: string
    scope: string
    enabled: boolean
    settings: PluginSettings
    settingsRevision: number
  }
}
export interface CompositeOptions {
  items: PluginOption[]
  targets: { upstream: string; operations: string[] }[]
}
export interface CompositeDraft {
  enabled?: boolean
  pluginEligible?: boolean
  pluginName?: string
  pluginVersion?: string
  issues?: { tool: string; dependency: string; reason: string }[]
  selections?: { tool: string; server: string; exposed: string; status: string }[]
  needsReview: boolean
  version: number
  sha256: string
  definition: {
    slug: string
    name: string
    description?: string
    ownerTeam?: string
    pluginId: string
    tools: {
      name: string
      bindings: { dependency: string; upstream: string; operation: string }[]
    }[]
  }
}

export type Upstream = UpstreamBase &
  (
    | { kind?: 'mcp' | 'rest' | 'local'; transport: 'streamable_http' | 'sse' }
    | { kind: 'composite_rest'; transport: 'none' }
  )
interface UpstreamBase {
  updatedAt?: string
  ownerTeam?: string
  requestHeaderMappings?: RequestHeaderMapping[]
  callerContext?: CallerContextConfig
  local?: { tools: LocalTool[] }
  rest?: RESTConfig
  version: number
  slug: string
  name: string
  description: string
  url: string
  fallbackUrls: string[]
  health: { state: 'unknown' | 'healthy' | 'degraded' | 'unhealthy'; nodes: NodeHealth[] }
  enabled: boolean
  headerNames: string[]
  tls: UpstreamTLS
  auth?: UpstreamAuth
  toolCount: number
  lastRefreshAt: string | null
  lastRefreshError: string | null
}

export interface UpstreamInput {
  ownerTeam?: string
  requestHeaderMappings?: RequestHeaderMapping[]
  callerContext?: CallerContextConfig
  kind?: 'mcp' | 'rest' | 'local'
  local?: { tools: LocalTool[] }
  rest?: RESTConfig
  name: string
  description?: string
  url: string
  fallbackUrls?: string[]
  transport: 'streamable_http' | 'sse'
  enabled?: boolean
  /** Write-only. Omit to keep stored headers; null value deletes one header (PATCH). */
  headers?: Record<string, string | null>
  tls?: UpstreamTLSInput
  auth?: UpstreamAuthInput
}

export interface Tool {
  name: string
  title?: string
  inputSchema?: unknown
  outputSchema?: unknown
  fetchedAt?: string
  description?: string
  annotations?: { readOnlyHint?: boolean }
}

export type PolicyMode = 'allow' | 'deny' | 'read_only'
export interface ToolPolicy {
  default: PolicyMode
  tools?: Record<string, PolicyMode> | null
}

export interface RefreshResult {
  toolCount: number
  added: string[]
  removed: string[]
  changed: string[]
  orphanedSelections?: { virtualServer: string; tool: string }[]
}

export interface ConnectionTestResult {
  ok: boolean
  error?: string
  toolCount?: number
  [k: string]: unknown
}

export interface ToolSelection {
  upstream: string
  tool: string
  alias?: string
  /** Overrides the upstream description in tools/list of this virtual server; empty = upstream text. */
  description?: string
}

export interface PiiConfig {
  enabled: boolean
  detectors: string[]
  customRules: { name: string; pattern: string }[]
  maskArguments: boolean
}

export interface AuditCorrelation {
  conversationId?: string
  rootConversationId?: string
  turnId?: string
}
export interface AuditConversation {
  conversationGroupId: string
  rootConversationId: string
  actorId?: string
  firstTime: string
  lastTime: string
  lastId: number
  records: number
  operations: number
  errors: number
  conversations: number
}
export interface AgentKey {
  discoveryOnly?: boolean
  auditCorrelation?: AuditCorrelation
  version: number
  slug: string
  description: string
  keyPrefix: string
  virtualServers: string[]
  ipAllowlist: string[]
  rateLimitPerMinute: number | null
  expiresAt: string | null
  revokedAt: string | null
  status: 'active' | 'expired' | 'revoked'
  createdAt: string
}
export interface AgentKeyInput {
  auditCorrelation?: AuditCorrelation
  slug?: string
  description?: string
  virtualServers?: string[]
  ipAllowlist?: string[]
  rateLimitPerMinute?: number | null
  expiresAt?: string | null
}

export interface AdminToken {
  version: number
  slug: string
  description: string
  scope: 'admin' | 'read'
  tokenPrefix: string
  expiresAt: string | null
  revokedAt: string | null
  lastUsedAt: string | null
  status: 'active' | 'expired' | 'revoked'
  createdAt: string
}

export interface Condition {
  claim: string
  op: 'equals' | 'contains' | 'exists'
  value?: string
}
export interface IdentityBinding {
  auditCorrelation?: AuditCorrelation
  version: number
  slug: string
  description: string
  conditions: Condition[]
  virtualServers: string[]
  ipAllowlist: string[]
  rateLimitPerMinute: number | null
  enabled: boolean
}
export interface BindingEvaluation {
  decision?: { allowed: boolean; principal?: string; reason?: string }
  matches?: { slug: string; virtualServers: string[] }[]
}

export interface AuditRule {
  name: string
  pattern: string
}
export interface AdmissionSettings {
  revision: number
  total: number
  perServer: number
  perPrincipal: number
}
export interface AuditSettings {
  omni?: { candidates?: boolean; includeDenied?: boolean; maxCandidates?: number }
  mode: '' | 'strict' | 'relax'
  retentionDays: number
  maxPayloadBytes: number
  revision: number
  scopes: Record<string, { request: boolean; response: boolean }>
  rules: AuditRule[]
  virtualServers: Record<string, AuditRule[]>
  upstreams: Record<string, AuditRule[]>
  exportPayloads: Record<string, boolean>
}
export interface AuditPreview {
  state: string
  content?: unknown
  originalBytes: number
  storedBytes: number
  redactions: number
  revision: number
  matches: { source: string; name: string; count: number }[]
}
export interface AuditCapabilities {
  canPlaceLegalHold?: boolean
  canReadMetadata: boolean
  canReadIdentities: boolean
  canReadDetails: boolean
  canReadPayload: boolean
  canReadRequestPayload: boolean
  canReadResponsePayload: boolean
  authorizationRevision?: number
}
export interface AuditListCapabilities {
  canFilterIdentities: boolean
}
export interface AuditEvent {
  tenantId?: string
  capabilities?: AuditCapabilities
  conversationId?: string
  rootConversationId?: string
  turnId?: string
  conversationGroupId?: string
  correlationStatus?: string
  auditMode?: string
  policyRevision?: number
  scope?: string
  boundary?: string
  direction?: string
  parentOperationId?: string | null
  payloadState?: string
  payloadOriginalBytes?: number
  payloadStoredBytes?: number
  payloadRedactions?: number

  eventId: string
  operationId?: string | null
  requestId?: string | null
  traceId: string
  schemaVersion: number
  actorType: string
  actorId?: string
  issuer?: string
  action: string
  target?: string
  configRevision: number
  stage: 'event' | 'admission' | 'outcome' | 'mutation'
  id: number
  time: string
  virtualServer: string
  agentKey?: string | null
  clientIp?: string | null
  subject?: string | null
  method: string
  tool?: string | null
  upstream?: string | null
  status: 'started' | 'ok' | 'tool_error' | 'error' | 'denied'
  reason?: string | null
  durationMs: number
  step?: {
    method?: string
    dispatched: boolean
    offsetUs?: number
    durationUs?: number
    httpStatus?: number
    failedAt?: string
  }
  redactions?: number
}
export interface AuditQuery {
  upstream?: string
  traceId?: string
  method?: string
  eventId?: string
  page?: string
  limit?: string
  groupBy?: string
  conversationId?: string
  rootConversationId?: string
  turnId?: string
  conversationGroupId?: string
  activity?: string
  incomplete?: string
  operationId?: string
  requestId?: string
  actorId?: string
  stage?: string
  virtualServer?: string
  agentKey?: string
  subject?: string
  tool?: string
  status?: string
  from?: string
  to?: string
  cursor?: string
}

export interface ClientFeatures {
  sampling: boolean
  roots: boolean
  elicitation: boolean
}
export interface CatalogSelection {
  upstream: string
  kind: 'resource' | 'template' | 'prompt'
  name: string
  alias?: string
  description?: string
}
export interface Catalog {
  instructions?: string
  resources: Record<string, unknown>[]
  resourceTemplates: Record<string, unknown>[]
  prompts: Record<string, unknown>[]
  capabilities: Record<string, unknown>
}
export interface GuidanceResource {
  name: string
  title: string
  description: string
  enabled: boolean
  mimeType: 'text/plain' | 'text/markdown'
  text: string
}
export interface GuidanceArgument {
  name: string
  description: string
  required: boolean
}
export interface GuidanceMessage {
  role: 'user' | 'assistant'
  text: string
}
export interface GuidancePrompt {
  name: string
  title: string
  description: string
  enabled: boolean
  arguments: GuidanceArgument[]
  messages: GuidanceMessage[]
}
export interface Guidance {
  instructions: string
  resources: GuidanceResource[]
  prompts: GuidancePrompt[]
  toolReferences: { key: string; upstream: string; tool: string }[]
}
export interface VirtualServer {
  project?: string
  ownerTeam?: string
  upstreamMetadata?: UpstreamMetadata
  guidance?: Guidance
  hasGuidance?: boolean
  version: number
  slug: string
  name: string
  description: string
  enabled: boolean
  omniEnabled?: boolean
  authRequired: boolean
  // The server omits empty lists and optional masking settings in read responses.
  pii?: Pick<PiiConfig, 'enabled'> & Partial<Omit<PiiConfig, 'enabled'>>
  policy?: ToolPolicy
  rateLimitPerMinute?: number | null
  clientFeatures?: ClientFeatures
  endpoint: string
  catalog?: (CatalogSelection & {
    exposedName: string
    orphaned: boolean
    descriptionDrift: boolean
    upstreamDescription: string
  })[]
  tools: (ToolSelection & {
    exposedName: string
    approvalStatus?: string
    upstreamDescription: string
    descriptionDrift: boolean
    orphaned: boolean
  })[]
}

export interface ValidationProblem {
  field?: string
  code?: string
  message: string
}

export interface Me {
  changeManagement?: boolean
  manageChanges?: boolean
  permissionDiscovery?: boolean
  id?: string
  issuer?: string
  name: string
  role: 'viewer' | 'editor' | 'admin' | 'team' | 'custom'
  claimsFresh?: boolean
  claimsExpire?: string
  teamMember?: boolean
  via: 'bootstrap-token' | 'admin-token' | 'oidc'
}

export async function authConfig(): Promise<{ oidc: boolean }> {
  try {
    return await (await fetch('/auth/config')).json()
  } catch {
    return { oidc: false }
  }
}

/** Returns the identity provider's logout URL when the session came from SSO. */
export async function signOut(): Promise<string | null> {
  clearToken()
  const res = await fetch('/auth/logout', { method: 'POST' }).catch(() => undefined)
  if (res?.ok && res.status === 200) {
    const body = (await res.json().catch(() => null)) as { endSessionUrl?: string } | null
    return body?.endSessionUrl ?? null
  }
  return null
}

export class ApiError extends Error {
  status: number
  code?: string
  errors: ValidationProblem[]
  constructor(status: number, message: string, code?: string, errors: ValidationProblem[] = []) {
    super(message)
    this.status = status
    this.code = code
    this.errors = errors
  }
}

// Share only simultaneous bodyless reads with the same cancellation lifetime.
// Detach before dispatch so later reads always get a fresh decision.
type PendingRead = {
  resolve: (value: boolean) => void
  reject: (error: unknown) => void
}
const pendingReads = new Map<AbortSignal | undefined, Map<string, PendingRead[]>>()
function checkRead(path: string, signal?: AbortSignal): Promise<boolean> {
  let group = pendingReads.get(signal)
  if (!group) {
    const revision = configurationIdentityRevision
    const batch = new Map<string, PendingRead[]>()
    group = batch
    pendingReads.set(signal, batch)
    queueMicrotask(() => {
      if (pendingReads.get(signal) === batch) pendingReads.delete(signal)
      const entries = [...batch]
      for (let i = 0; i < entries.length; i += 64) {
        const chunk = entries.slice(i, i + 64)
        void (async () => {
          ensureIdentity(revision)
          const checks = chunk.map(([path]) => ({ method: 'GET', path }))
          const allowed = await api.inspectPermissions(checks, signal)
          chunk.forEach(([, waiters], index) =>
            waiters.forEach((w) => w.resolve(allowed[index] === true)),
          )
        })().catch((error) =>
          chunk.forEach(([, waiters]) => waiters.forEach((w) => w.reject(error))),
        )
      }
    })
  }
  const waiters = group.get(path) ?? []
  group.set(path, waiters)
  return new Promise((resolve, reject) => waiters.push({ resolve, reject }))
}

async function request<T>(
  method: string,
  path: string,
  body?: unknown,
  version?: number | string,
  signal?: AbortSignal,
  responseType: 'json' | 'blob' = 'json',
  extraHeaders: Record<string, string> = {},
): Promise<T> {
  const identityRevision = configurationIdentityRevision
  const changeWrite =
    method !== 'GET' &&
    /^\/(upstreams|virtual-servers|composite-upstreams)(\/[^/?]+(\/(invocation-security|rest-quota))?)?(\?.*)?$/.test(
      path,
    )
  if (
    changeWrite &&
    requiresReview() &&
    !extraHeaders['X-VMCP-Change-Preview'] &&
    !extraHeaders['X-VMCP-Apply-At']
  ) {
    return reviewWrite((headers) => {
      ensureIdentity(identityRevision)
      return request<ChangeRequest>(method, path, body, version, signal, 'json', {
        ...extraHeaders,
        ...headers,
      })
    })
  }
  const serverEdit = method === 'PATCH' && /^\/(upstreams|virtual-servers)\/[^/?]+$/.test(path)
  const uncertain = 'Could not confirm the save. Check the saved version before trying again.'
  // Start a separate deadline for each request, excluding time spent reviewing a draft.
  if (serverEdit && !signal) signal = AbortSignal.timeout(60_000)
  const protectedConfiguration =
    !/^\/upstreams\/[^/]+\/impact$/.test(path) &&
    !/^\/admin-tokens\/[^/]+\/assignments$/.test(path) &&
    !(method === 'POST' && path === '/local-tool-preview') &&
    !/^\/(change-requests|me|configuration-access|regex-preview|rest-schema-checks|rest-imports|audit-events|permissions|roles|role-assignments|identity-mappings|access)(?:[/?]|$)/.test(
      path,
    )
  // Metadata discovery uses POST for the selection list but shares catalog read access.
  const metadataLookup = method === 'POST' && path === '/tool-catalog/metadata-requirements'
  const read = method === 'GET' || metadataLookup
  const readPath = metadataLookup ? '/tool-catalog' : path
  const family = collection(readPath)
  // Older gateways still require the original discovery protocol. For related
  // inventories keep exact read checks until the UI can establish visibility.
  if (protectedConfiguration && (!session || read)) {
    const access =
      session && family
        ? (await session.summary()).readable[family] === true
        : metadataLookup || (method === 'GET' && body === undefined)
          ? await checkRead(readPath, signal)
          : (
              await request<ConfigurationAccess>(
                'POST',
                '/configuration-access',
                { checks: [{ method, path, body }] },
                undefined,
                signal,
              )
            ).allowed[0] === true
    ensureIdentity(identityRevision)
    if (!access) {
      if (downloadedConfiguration.has(path.split('?')[0])) {
        downloadedConfiguration.clear()
        window.dispatchEvent(new Event('vmcp:configuration-denied'))
      }
      throw new ApiError(
        403,
        'You do not have permission for this configuration operation.',
        'configuration_access_denied',
      )
    }
  }
  const multipart = body instanceof FormData
  const res = await fetch(`/api/v1${path}`, {
    method,
    signal,
    cache: 'no-store',
    headers: {
      // With SSO there is no token: the session cookie authenticates and the CSRF header is required.
      ...(getToken() && { Authorization: `Bearer ${getToken()}` }),
      'X-VMCP-CSRF': '1',
      ...extraHeaders,
      ...(version !== undefined && { 'If-Match': `"${version}"` }),
      ...(body !== undefined &&
        !multipart && {
          'Content-Type': method === 'PATCH' ? 'application/merge-patch+json' : 'application/json',
        }),
    },
    body: multipart ? body : body === undefined ? undefined : JSON.stringify(body),
  }).catch((error) => {
    if (serverEdit && (error instanceof TypeError || signal?.reason?.name === 'TimeoutError'))
      throw new Error(uncertain)
    throw error
  })
  ensureIdentity(identityRevision)
  if (res.status === 401) {
    clearToken()
    window.dispatchEvent(new Event('vmcp:session-expired'))
  }
  if (protectedConfiguration && res.ok && method === 'GET')
    downloadedConfiguration.add(path.split('?')[0])
  if (
    session &&
    (protectedConfiguration ||
      /^\/(roles|role-assignments|identity-mappings)(?:[/?]|$)/.test(path)) &&
    (res.status === 403 || (res.ok && !read && method !== 'HEAD'))
  )
    session = newSession()
  const data =
    res.status === 204
      ? undefined
      : res.ok && responseType === 'blob'
        ? await res.blob()
        : await res.json().catch(() => {
            if (serverEdit && res.ok) throw new Error(uncertain)
            return {}
          })
  // Reading the body can outlive the original session. A 401 already cleared it above.
  if (res.status !== 401) ensureIdentity(identityRevision)
  // Review requests return a change request. A direct edit must return the saved record.
  if (
    serverEdit &&
    res.ok &&
    !extraHeaders['X-VMCP-Change-Preview'] &&
    !extraHeaders['X-VMCP-Apply-At'] &&
    (res.status !== 200 ||
      typeof data?.slug !== 'string' ||
      encodeURIComponent(data.slug) !== path.split('/')[2] ||
      !Number.isInteger(data.version))
  )
    throw new Error(uncertain)
  if (
    res.ok &&
    !extraHeaders['X-VMCP-Change-Preview'] &&
    res.status !== 202 &&
    method !== 'GET' &&
    /^\/(upstreams|virtual-servers|composite-upstreams)(\/|$)/.test(path)
  )
    window.dispatchEvent(new Event('vmcp:server-saved'))
  // Omni's separately supplied runtime credential does not revoke console access.
  if (
    protectedConfiguration &&
    res.status === 403 &&
    !(path === '/omni/preview' && data.code === 'runtime_access_denied')
  ) {
    downloadedConfiguration.clear()
    window.dispatchEvent(new Event('vmcp:configuration-denied'))
  }
  if (!res.ok)
    throw new ApiError(
      res.status,
      res.status === 401
        ? 'Your session expired. Sign in again to continue.'
        : res.status === 412
          ? 'This item changed in another session. Reload before saving again.'
          : (data.detail ?? data.title ?? res.statusText),
      data.code,
      data.errors,
    )
  return data as T
}

async function listAll<T>(path: string, signal?: AbortSignal): Promise<T[]> {
  const all: T[] = []
  const seen = new Set<string>()
  let cursor = ''
  do {
    const params = new URLSearchParams({ limit: '200' })
    if (cursor) params.set('cursor', cursor)
    const page = await request<{ items: T[]; nextCursor?: string | null }>(
      'GET',
      `${path}?${params}`,
      undefined,
      undefined,
      signal,
    )
    all.push(...page.items)
    cursor = page.nextCursor ?? ''
    if (cursor && seen.has(cursor)) throw new Error('The server repeated a pagination cursor.')
    seen.add(cursor)
  } while (cursor)
  return all
}

export interface ConfigDocument {
  teams?: Team[]
  projects?: Project[]
  toolGrants?: ToolGrant[]
  apiVersion: string
  upstreams: unknown[]
  virtualServers: unknown[]
  bindings?: unknown[]
  auditSettings?: AuditSettings
}
export interface ApplyResult {
  changes: { kind: string; slug: string; action: string }[]
  configRevision?: number | null
}
export interface Team {
  etag?: string
  canManage?: boolean
  slug: string
  name: string
  issuer: string
  group: string
  version: number
}
export interface Project {
  etag?: string
  slug: string
  name: string
  ownerTeam: string
  version: number
}
export interface BulkToolGrantResult {
  items: {
    virtualServer: string
    upstream: string
    tool: string
    result: 'changed' | 'unchanged' | 'failed'
    code?: string
    message?: string
  }[]
  changed: number
  unchanged: number
  failed: number
}
export interface ToolGrant {
  consumerProject?: string
  consumerTeam?: string
  upstreamOwnerTeam?: string
  canDecide?: boolean
  virtualServer: string
  upstream: string
  tool: string
  status: 'pending' | 'approved' | 'rejected' | 'revoked'
  reason: string
  actor?: string
  version: number
}
export interface MetadataRequirement {
  target: string
  fields: { name: string; required: boolean }[]
}
export interface ToolCatalogEntry {
  upstream: string
  ownerTeam: string
  name: string
  description: string
}
export interface OmniStatus {
  configured: boolean
  endpoint: string
  index?: {
    rerankEnabled?: boolean
    rerankNoMatchScore?: number
    rerankConfidenceScore?: number
    rerankCandidates?: number
    rerankMinScore?: number
    rerankFailurePolicy?: string
    embeddedDocuments?: number
    dimensions?: number
    embeddingProfile?: string
    ready: boolean
    mode: string
    documents: number
    revision: number
    updatedAt: string
    error?: string
    refreshing: boolean
  }
}
export interface OmniHit {
  tool_ref: string
  server_id: string
  server_name: string
  name: string
  description: string
  project: string
  score: number
}
export type Directions = { request: boolean; response: boolean }
export interface LocalAuditSettings {
  capture?: { server: Directions; tools?: Record<string, Directions> }
  global?: Directions
  toolNames?: string[]
  revision: number
  rules: AuditRule[]
}
export interface InvocationRule {
  retry?: 'never' | 'once'
  readOnly?: boolean
  identity?: { source: 'oauth_subject' | 'caller_context'; service?: string; fields?: string[] }
  stepUp?: { acceptedAcrValues: string[]; maxAgeSeconds: number }
  approvalServices?: string[]
  shareFields?: string[]
}
export interface InvocationService {
  authType?: 'bearer' | 'none' | 'headers' | 'oauth_client_credentials'
  timeoutSeconds?: number
  headers?: Record<string, string>
  hasHeaders?: Record<string, boolean>
  oauth?: {
    tokenUrl: string
    clientId: string
    clientSecret?: string
    hasClientSecret?: boolean
    scopes?: string[]
    audience?: string
    authStyle?: 'client_secret_basic' | 'client_secret_post'
  }
  url: string
  approvalOrigin: string
  token?: string
  hasToken?: boolean
  caPem?: string
}
export type InvocationServices = Record<string, InvocationService>
export interface UpstreamInvocationPolicy extends InvocationRule {
  tools?: Record<string, InvocationRule>
  services?: InvocationServices
}
export interface SharedInvocationUpdate {
  revision: number
  services: InvocationServices
}
export interface SharedInvocationServices extends SharedInvocationUpdate {
  inUse: string[]
}
export interface UpstreamInvocationUpdate {
  upstreamId: string
  revision: number
  policy: UpstreamInvocationPolicy
}
export interface UpstreamInvocationSecurity extends UpstreamInvocationUpdate {
  sharedServices: string[]
  tools: string[]
  callerContextFields: string[]
}
export interface RegexPreview {
  parts: { text: string; match: boolean }[]
  masked: string
  count: number
}
export interface ManagedCertificate {
  id?: string
  name?: string
  pem: string
  fingerprint: string
  subject: string
  issuer: string
  serial: string
  kind: string
  notBefore: string
  notAfter: string
  dnsNames?: string[]
  ipAddresses?: string[]
}
export interface CertificateInspection {
  presented: ManagedCertificate[]
  verifiedPath?: ManagedCertificate[]
  reason?: string
}
export type ManagementMCPSettings = {
  enabled: boolean
  version: number
  roles: { id: string; name: string }[]
  grants: Record<string, string[]>
}
export const api = {
  managementMCP: () => request<ManagementMCPSettings>('GET', '/access/management-mcp'),
  saveManagementMCP: (grants: ManagementMCPSettings['grants'], version: number) =>
    request<void>('PUT', '/access/management-mcp', { grants }, version),
  changes: (params: string) =>
    request<{ items: ChangeRequest[]; more: boolean }>('GET', '/change-requests?' + params),
  change: (id: string) =>
    request<ChangeRequest>('GET', '/change-requests/' + encodeURIComponent(id)),
  decide: (id: string, action: string, comment: string, confirmImmediate: boolean) =>
    request('POST', '/change-requests/' + encodeURIComponent(id) + '/decision', {
      action,
      comment,
      confirmImmediate,
    }),
  impact: (slug: string) =>
    request<{ items: { slug: string; project: string; tools: number }[] }>(
      'GET',
      '/upstreams/' + encodeURIComponent(slug) + '/impact',
    ),
  certificates: () =>
    request<{ enabled: boolean; items: ManagedCertificate[] }>('GET', '/certificates'),
  certificateExpiry: () =>
    request<{ enabled: boolean; expired?: number; expiring?: number }>(
      'GET',
      '/certificates/expiry',
    ),
  previewCertificateChain: (pem: string) =>
    request<{ items: ManagedCertificate[] }>('POST', '/certificates/preview-chain', { pem }),
  importCertificates: (items: { name: string; pem: string }[]) =>
    request<{ imported: number }>('POST', '/certificates/import', { items }),
  inspectCertificates: (url: string) =>
    request<CertificateInspection>('POST', '/certificates/inspect', { url }),
  saveCertificate: (name: string, pem: string, id?: string) =>
    request<ManagedCertificate>(
      id ? 'PUT' : 'POST',
      '/certificates' + (id ? '/' + encodeURIComponent(id) : ''),
      { name, pem },
    ),
  removeCertificate: (id: string) =>
    request<void>('DELETE', '/certificates/' + encodeURIComponent(id)),
  history: <T>(path: string, signal: AbortSignal) =>
    request<T>('GET', '/access/changes' + path, undefined, undefined, signal),
  previewLocalTool: (tool: LocalTool, args?: Record<string, unknown>) =>
    request<{ text: string }>('POST', '/local-tool-preview', { tool, arguments: args }),
  previewRegex: (
    kind: 'audit' | 'pii',
    name: string,
    pattern: string,
    sample: string,
    signal?: AbortSignal,
  ) =>
    request<RegexPreview>(
      'POST',
      '/regex-preview',
      { kind, name, pattern, sample },
      undefined,
      signal,
    ),
  sharedInvocationServices: (signal?: AbortSignal) =>
    request<SharedInvocationServices>(
      'GET',
      '/invocation-security/shared-services',
      undefined,
      undefined,
      signal,
    ),
  saveSharedInvocationServices: (body: SharedInvocationUpdate) =>
    request<SharedInvocationServices>('PUT', '/invocation-security/shared-services', body),
  upstreamInvocationSecurity: (path: string, signal?: AbortSignal) =>
    request<UpstreamInvocationSecurity>('GET', path, undefined, undefined, signal),
  saveUpstreamInvocationSecurity: (path: string, body: UpstreamInvocationUpdate) =>
    request<UpstreamInvocationSecurity>('PUT', path, body),

  localAuditSettings: (path: string, signal?: AbortSignal) =>
    request<LocalAuditSettings>('GET', path, undefined, undefined, signal),
  saveLocalAuditSettings: (path: string, body: LocalAuditSettings) =>
    request<LocalAuditSettings>('PUT', path, {
      revision: body.revision,
      rules: body.rules,
      capture: body.capture,
    }),
  previewLocalAudit: (
    path: string,
    body: LocalAuditSettings & { direction: string; payload: unknown },
  ) =>
    request<AuditPreview>('POST', path + '/preview', {
      revision: body.revision,
      rules: body.rules,
      direction: body.direction,
      payload: body.payload,
    }),
  inspectPermissions: async (checks: ConfigurationCheck[], signal?: AbortSignal) => {
    const revision = configurationIdentityRevision
    const exact = async (items: ConfigurationCheck[]) => {
      const allowed: boolean[] = []
      let authorizationRevision = 0
      for (let i = 0; i < items.length; i += 64) {
        ensureIdentity(revision)
        const batch = items.slice(i, i + 64)
        const result = await api.configurationAccess(batch, signal)
        if (result.allowed.length !== batch.length)
          throw new Error('Incomplete permission response')
        allowed.push(...result.allowed.map((value) => value === true))
        authorizationRevision = result.authorizationRevision
      }
      return { allowed, authorizationRevision }
    }
    const result = await (session ? session.inspect(checks, exact) : exact(checks))
    ensureIdentity(revision)
    return result.allowed
  },
  configurationAccess: (checks: ConfigurationCheck[], signal?: AbortSignal) =>
    request<ConfigurationAccess>('POST', '/configuration-access', { checks }, undefined, signal),

  ...authorizationClient(request),
  omniStatus: (signal?: AbortSignal) =>
    request<OmniStatus>('GET', '/omni', undefined, undefined, signal),
  omniReindex: () => request<{ accepted: boolean }>('POST', '/omni/reindex'),
  omniPreview: (token: string, query: string, ref?: string) =>
    request<{ tools?: OmniHit[]; search_mode?: string; tool?: unknown; schema_version?: string }>(
      'POST',
      '/omni/preview',
      { query, tool_ref: ref },
      undefined,
      undefined,
      'json',
      { 'X-VMCP-Runtime-Authorization': `Bearer ${token}` },
    ),
  teams: (signal?: AbortSignal) =>
    request<{ items: Team[] }>('GET', '/teams', undefined, undefined, signal),
  deleteOwnership: (kind: 'team' | 'project', slug: string, etag: string) =>
    request<void>('DELETE', `/${kind}s/${encodeURIComponent(slug)}`, undefined, etag),
  saveTeam: (team: Team) => request('POST', '/teams', team),
  projects: (signal?: AbortSignal) =>
    request<{ items: Project[] }>('GET', '/projects', undefined, undefined, signal),
  saveProject: (project: Project) => request('POST', '/projects', project),
  toolGrants: (signal?: AbortSignal) =>
    request<{ items: ToolGrant[] }>('GET', '/tool-grants', undefined, undefined, signal),
  serverGrants: (server: string, signal?: AbortSignal) =>
    request<{ items: ToolGrant[] }>(
      'GET',
      '/tool-grants?server=' + encodeURIComponent(server),
      undefined,
      undefined,
      signal,
    ),
  grantPage: (params: URLSearchParams, signal: AbortSignal) =>
    request<{
      items: ToolGrant[]
      counts?: Record<string, number>
      decisions: Record<string, Partial<Record<ToolGrant['status'], boolean>>>
      total: number
    }>('GET', '/tool-grants?' + params, undefined, undefined, signal),
  pendingGrants: (upstream: string, signal: AbortSignal) =>
    request<{ pending: Record<string, number> }>(
      'GET',
      '/tool-grants?summary=pending' +
        (upstream ? '&upstream=' + encodeURIComponent(upstream) : ''),
      undefined,
      undefined,
      signal,
    ),
  bulkToolGrants: (items: ToolGrant[]) =>
    request<BulkToolGrantResult>('POST', '/tool-grants/bulk', { items }),
  saveToolGrant: (grant: ToolGrant) => request('POST', '/tool-grants', grant),
  metadataRequirements: (tools: Pick<ToolSelection, 'upstream' | 'tool'>[], signal?: AbortSignal) =>
    request<{ items: MetadataRequirement[] }>(
      'POST',
      '/tool-catalog/metadata-requirements',
      { tools },
      undefined,
      signal,
    ),
  toolCatalog: (signal?: AbortSignal) => listAll<ToolCatalogEntry>('/tool-catalog', signal),
  admissionSettings: (signal?: AbortSignal) =>
    request<AdmissionSettings>('GET', '/admission-settings', undefined, undefined, signal),
  saveAdmissionSettings: (settings: AdmissionSettings) =>
    request<AdmissionSettings>('PUT', '/admission-settings', settings),
  auditSettings: (signal?: AbortSignal) =>
    request<AuditSettings>('GET', '/audit-settings', undefined, undefined, signal),
  saveAuditSettings: (settings: AuditSettings) =>
    request<AuditSettings>('PUT', '/audit-settings', settings),
  previewAudit: (body: {
    editScope?: 'global' | 'virtual' | 'upstream'
    settings: AuditSettings
    scope: string
    direction: string
    virtualServer: string
    upstream: string
    payload: unknown
  }) => request<AuditPreview>('POST', '/audit-preview', body),
  placeLegalHold: (id: string, reason: string) =>
    request<{ created: boolean }>('POST', `/audit-events/${encodeURIComponent(id)}/legal-hold`, {
      reason,
    }),
  auditPayload: (id: string, signal?: AbortSignal) =>
    request<{ state: string; content?: unknown }>(
      'GET',
      `/audit-events/${encodeURIComponent(id)}/payload`,
      undefined,
      undefined,
      signal,
    ),

  downloadOpenAPI: (format: 'json' | 'yaml') =>
    request<Blob>('GET', `/openapi.${format}`, undefined, undefined, undefined, 'blob'),
  exportConfig: () => request<ConfigDocument>('GET', '/export'),
  applyConfig: (document: ConfigDocument, dryRun = true, prune = false, revision?: number) =>
    request<ApplyResult>('POST', `/apply?dryRun=${dryRun}&prune=${prune}`, document, revision),
  testStoredConnection: (slug: string) =>
    request<ConnectionTestResult>('POST', `/upstreams/${encodeURIComponent(slug)}/connection-test`),
  validateRESTSchemas: (checks: { schema: unknown; sample?: unknown }[]) =>
    request<{ issues: string[][] }>('POST', '/rest-schema-checks', { checks }),
  importREST: (document: string) =>
    request<RESTImportResult>('POST', '/rest-imports', { document }),
  restOperation: (
    slug: string,
    action: 'preview' | 'test',
    operation: string,
    args: unknown,
    version: number,
  ) =>
    request<unknown>(
      'POST',
      `/upstreams/${encodeURIComponent(slug)}/rest/${action}`,
      { operation, arguments: args },
      version,
    ),
  me: () => request<Me>('GET', '/me'),
  mockProvider: (signal?: AbortSignal) =>
    request<{ enabled: boolean; url: string }>(
      'GET',
      '/mock-provider',
      undefined,
      undefined,
      signal,
    ),
  mockStatus: (slug: string, signal?: AbortSignal) =>
    request<MockStatus>(
      'GET',
      `/upstreams/${encodeURIComponent(slug)}/mock/status`,
      undefined,
      undefined,
      signal,
    ),
  syncMock: (slug: string, version: number) =>
    request<MockStatus>('POST', `/upstreams/${encodeURIComponent(slug)}/mock/sync`, {}, version),
  info: (signal?: AbortSignal) =>
    request<{ version: string; configRevision: number; tenantId?: string }>(
      'GET',
      '/info',
      undefined,
      undefined,
      signal,
    ),
  listUpstreams: async (signal?: AbortSignal) => listAll<Upstream>('/upstreams', signal),
  createUpstream: (slug: string, input: UpstreamInput) =>
    request<Upstream>('POST', '/upstreams', { slug, ...input }),
  patchUpstream: (slug: string, input: Partial<UpstreamInput>, version?: number) =>
    request<Upstream>('PATCH', `/upstreams/${encodeURIComponent(slug)}`, input, version),
  deleteUpstream: (slug: string, force = false, version?: number) =>
    request<void>(
      'DELETE',
      `/upstreams/${encodeURIComponent(slug)}${force ? '?force=true' : ''}`,
      undefined,
      version,
    ),
  listCatalog: (slug: string, signal?: AbortSignal) =>
    request<Catalog>(
      'GET',
      `/upstreams/${encodeURIComponent(slug)}/catalog`,
      undefined,
      undefined,
      signal,
    ),
  listTools: async (slug: string, signal?: AbortSignal) =>
    listAll<Tool>(`/upstreams/${encodeURIComponent(slug)}/tools`, signal),
  refreshTools: (slug: string) =>
    request<RefreshResult>('POST', `/upstreams/${encodeURIComponent(slug)}/refresh-tools`).then(
      (result) => {
        window.dispatchEvent(new CustomEvent('vmcp:tools-refreshed', { detail: slug }))
        return result
      },
    ),
  testConnection: (input: {
    url: string
    transport: string
    headers?: Record<string, string>
    tls?: UpstreamTLSInput
    auth?: UpstreamAuthInput
  }) => request<ConnectionTestResult>('POST', '/connection-tests', input),
  getRESTQuota: (path: string, signal?: AbortSignal) =>
    request<RESTQuota>('GET', path, undefined, undefined, signal),
  saveRESTQuota: (path: string, { revision, upstreamId, concurrent, perMinute }: RESTQuota) =>
    request<RESTQuota>('PUT', path, { upstreamId, concurrent, perMinute }, revision),
  plugins: (signal?: AbortSignal) =>
    request<PluginInventory>('GET', '/plugins', undefined, undefined, signal),
  uploadPlugin: (
    file: File,
    metadata: Omit<PluginConfiguration, 'enabled'> & { repository: string },
  ) => {
    const data = new FormData()
    data.append('metadata', JSON.stringify(metadata))
    data.append('package', file)
    return request<PluginVersion>('POST', '/plugins', data)
  },
  deletePlugin: (id: string, revision: number) =>
    request<void>('DELETE', '/plugins/' + encodeURIComponent(id), undefined, revision),
  updatePlugin: (id: string, revision: number, config: PluginConfiguration) =>
    request<PluginVersion>('PUT', '/plugins/' + encodeURIComponent(id), config, revision),
  pluginChanges: (id: string, before?: number, signal?: AbortSignal) =>
    request<{ items: PluginChange[] }>(
      'GET',
      '/plugins/' + encodeURIComponent(id) + '/changes' + (before ? '?before=' + before : ''),
      undefined,
      undefined,
      signal,
    ),
  compositeOptions: (slug: string, team: string, signal?: AbortSignal) =>
    request<CompositeOptions>(
      'GET',
      slug
        ? '/upstreams/' + encodeURIComponent(slug) + '/plugin-options?targets=true'
        : '/composite-options?targets=true&ownerTeam=' + encodeURIComponent(team),
      undefined,
      undefined,
      signal,
    ),
  saveComposite: (d: CompositeDraft['definition'], version?: number) =>
    request<CompositeDraft>(
      version === undefined ? 'POST' : 'PUT',
      '/composite-upstreams' + (version === undefined ? '' : '/' + encodeURIComponent(d.slug)),
      d,
      version,
    ),
  getCompositeDraft: (slug: string, signal?: AbortSignal) =>
    request<CompositeDraft>(
      'GET',
      `/composite-upstreams/${encodeURIComponent(slug)}`,
      undefined,
      undefined,
      signal,
    ),
  getUpstream: (slug: string, signal?: AbortSignal) =>
    request<Upstream>(
      'GET',
      `/upstreams/${encodeURIComponent(slug)}`,
      undefined,
      undefined,
      signal,
    ),
  patchVirtualServer: (slug: string, v: Record<string, unknown>, version?: number) =>
    request<VirtualServer>('PATCH', `/virtual-servers/${encodeURIComponent(slug)}`, v, version),
  selectedTool: (slug: string, exposed: string, signal: AbortSignal) =>
    request<{
      upstream: string
      original: string
      version: number
      missing: boolean
      inputSchema?: unknown
      outputSchema?: unknown
    }>(
      'GET',
      `/virtual-servers/${encodeURIComponent(slug)}/tools/${encodeURIComponent(exposed)}`,
      undefined,
      undefined,
      signal,
    ),
  getVirtualServer: (slug: string, signal?: AbortSignal) =>
    request<VirtualServer>(
      'GET',
      `/virtual-servers/${encodeURIComponent(slug)}`,
      undefined,
      undefined,
      signal,
    ),
  listVirtualServers: async (signal?: AbortSignal) =>
    listAll<VirtualServer>('/virtual-servers', signal),
  createVirtualServer: (slug: string, v: Record<string, unknown>) =>
    request<VirtualServer>('POST', '/virtual-servers', { slug, ...v }),
  putVirtualServer: (
    slug: string,
    v: {
      project?: string
      upstreamMetadata?: UpstreamMetadata
      guidance?: Guidance
      name: string
      description?: string
      enabled: boolean
      omniEnabled?: boolean
      authRequired: boolean
      pii?: PiiConfig
      policy?: ToolPolicy
      rateLimitPerMinute?: number | null
      tools: ToolSelection[]
      catalog?: CatalogSelection[]
      clientFeatures?: ClientFeatures
    },
    version?: number,
  ) => request<VirtualServer>('PUT', `/virtual-servers/${encodeURIComponent(slug)}`, v, version),
  deleteVirtualServer: (slug: string, version?: number) =>
    request<void>('DELETE', `/virtual-servers/${encodeURIComponent(slug)}`, undefined, version),

  listAgentKeys: async (signal?: AbortSignal) => listAll<AgentKey>('/agent-keys', signal),
  createAgentKey: (i: AgentKeyInput & { discoveryOnly?: boolean }) =>
    request<AgentKey & { key: string }>('POST', '/agent-keys', i),
  patchAgentKey: (slug: string, i: AgentKeyInput, version?: number) =>
    request<AgentKey>('PATCH', `/agent-keys/${encodeURIComponent(slug)}`, i, version),
  rotateAgentKey: (slug: string, version?: number) =>
    request<AgentKey & { key: string }>(
      'POST',
      `/agent-keys/${encodeURIComponent(slug)}/rotate`,
      undefined,
      version,
    ),
  revokeAgentKey: (slug: string, version?: number) =>
    request<AgentKey>('POST', `/agent-keys/${encodeURIComponent(slug)}/revoke`, undefined, version),
  deleteAgentKey: (slug: string, version?: number) =>
    request<void>('DELETE', `/agent-keys/${encodeURIComponent(slug)}`, undefined, version),
  listBindings: async (signal?: AbortSignal) =>
    listAll<IdentityBinding>('/identity-bindings', signal),
  createBinding: (b: Partial<IdentityBinding>) =>
    request<IdentityBinding>('POST', '/identity-bindings', b),
  patchBinding: (slug: string, b: Partial<IdentityBinding>, version?: number) =>
    request<IdentityBinding>('PATCH', `/identity-bindings/${encodeURIComponent(slug)}`, b, version),
  deleteBinding: (slug: string, version?: number) =>
    request<void>('DELETE', `/identity-bindings/${encodeURIComponent(slug)}`, undefined, version),
  evaluateBindings: (body: { claims: unknown; virtualServer?: string; clientIp?: string }) =>
    request<BindingEvaluation>('POST', '/identity-bindings/evaluate', body),
  listAdminTokens: async (signal?: AbortSignal) => listAll<AdminToken>('/admin-tokens', signal),
  tokenAssignments: (slug: string, signal?: AbortSignal) =>
    request<TokenSnapshot>(
      'GET',
      `/admin-tokens/${encodeURIComponent(slug)}/assignments`,
      undefined,
      undefined,
      signal,
    ),
  editTokenAssignments: (slug: string, changes: TokenChanges, etag: string) =>
    request<TokenSnapshot>(
      'PATCH',
      `/admin-tokens/${encodeURIComponent(slug)}/assignments`,
      changes,
      etag,
    ),
  createAdminToken: (i: {
    assignments?: TokenGrant[]
    roleVersions?: Record<string, number>
    slug: string
    description?: string
    scope: 'admin' | 'read'
    expiresAt?: string | null
  }) => request<AdminToken & { token: string }>('POST', '/admin-tokens', i),
  rotateAdminToken: (slug: string, version?: number) =>
    request<AdminToken & { token: string }>(
      'POST',
      `/admin-tokens/${encodeURIComponent(slug)}/rotate`,
      undefined,
      version,
    ),
  revokeAdminToken: (slug: string, version?: number) =>
    request<AdminToken>(
      'POST',
      `/admin-tokens/${encodeURIComponent(slug)}/revoke`,
      undefined,
      version,
    ),
  deleteAdminToken: (slug: string, version?: number) =>
    request<void>('DELETE', `/admin-tokens/${encodeURIComponent(slug)}`, undefined, version),
  auditPermissions: (signal?: AbortSignal) =>
    request<{ capabilities?: AuditListCapabilities }>(
      'GET',
      '/audit-events?capabilitiesOnly=true',
      undefined,
      undefined,
      signal,
    ),
  listAuditConversations: (q: AuditQuery, signal?: AbortSignal) => {
    const p = new URLSearchParams(
      Object.entries(q).filter((e): e is [string, string] => typeof e[1] === 'string' && !!e[1]),
    )
    p.set('groupBy', 'conversation')
    return request<{
      items: AuditConversation[]
      nextCursor?: string | null
      total?: number
      capabilities?: AuditListCapabilities
      authorizationRevision?: number
    }>('GET', `/audit-events?${p}`, undefined, undefined, signal)
  },
  listAudit: (q: AuditQuery, signal?: AbortSignal) => {
    const p = new URLSearchParams({ limit: '50' })
    Object.entries(q).forEach(([k, v]) => v && p.set(k, v))
    return request<{
      items: AuditEvent[]
      nextCursor?: string | null
      total?: number
      capabilities?: AuditListCapabilities
      authorizationRevision?: number
    }>('GET', `/audit-events?${p}`, undefined, undefined, signal)
  },
}

export type UpstreamMetadata = Record<string, Record<string, string>>
