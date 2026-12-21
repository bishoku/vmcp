import { useOpenRequest } from '../useOpenRequest'
import { ReviewClosed, requiresReview, useChangeMode } from '../changes'
import { Impact, Locked } from '../ChangeRequests'
import { UpstreamTabs } from './UpstreamViews'
import { CopyButton } from '../ui'
import { useUpstreamView } from './upstream-view'
import { useUpstreamEdit } from './upstream-edit-session'
import { InvocationSecurityLink } from '../invocation/UpstreamSecurity'
import {
  useConfigurationPermissions,
  ConfigurationFields,
  configurationPatch,
  configurationCreate,
} from '../configuration-access'
import { TeamSelect } from '../OwnershipSelect'
import ConfigurationGroup from '../connections/ConfigurationGroup'
import RequestHeaderMappings from '../connections/RequestHeaderMappings'
import CallerContextEditor from '../connections/CallerContextEditor'
import Button from '../Button'
import RESTUpstreamEditor, { RESTConnectionSettings } from '../connections/RESTUpstreamEditor'
import { emptyREST } from '../connections/rest-config'
import UpstreamHeader from './UpstreamHeader'
import { Switch } from '../SelectionControls'
import Select from '../Select'
import { FormField, FormScope, FormErrors } from '../FormField'
import LocalToolsEditor from '../connections/LocalToolsEditor'
import {
  useFormValidation,
  slugError,
  slugFromName,
  requiredText,
  urlError,
} from '../form-validation'
import { useNotifications } from '../notifications'
import { EmptyState } from '../Feedback'
import { source, useSources } from '../requests'
import { useOperation, useUnsaved } from '../interaction'
import { useEffect, useState, useRef, type ChangeEvent } from 'react'
import {
  Activity,
  Cable,
  CheckCircle2,
  Code2,
  Fingerprint,
  KeyRound,
  PlugZap,
  ShieldCheck,
  Wrench,
  X,
  XCircle,
} from 'lucide-react'
import clsx from 'clsx'
import { ErrorBox, Modal, Pill, StaleRecovery } from '../ui'
import {
  api,
  ApiError,
  type RequestHeaderMapping,
  type CallerContextConfig,
  type Catalog,
  type ConnectionTestResult,
  type Tool,
  type Upstream,
  type UpstreamTLSInput,
  type UpstreamAuthInput,
} from '../api'

import EditorSaveBar from '../connections/EditorSaveBar'
import UpstreamDiscovery from '../connections/UpstreamDiscovery'
import { DetailRow, ServerPanel, SummaryTile } from '../connections/ServerPanels'
import { fmt } from '../format'
import { btn, input, primary } from '../styles'

const errMsg = (e: unknown) => (e instanceof ApiError ? e.message : String(e))

export default function UpstreamDetailForm({
  upstream,
  onClose,
  onSaved,
  onReload,
}: {
  upstream: Exclude<Upstream, { kind: 'composite_rest' }> | null
  onClose: () => void
  onReload: (upstream: Upstream) => void
  onSaved: (saved: Upstream) => void
}) {
  const { active, go } = useUpstreamView()
  const [localEditing, setLocalEditing] = useState(!upstream)
  const session = useUpstreamEdit()
  const editing = session?.editing ?? localEditing
  const setEditing = session?.setEditing ?? setLocalEditing
  const [ownerTeam, setOwnerTeam] = useState(upstream?.ownerTeam ?? '')
  const creationAccess = useConfigurationPermissions('upstreams', '', ['create'])
  const access = useConfigurationPermissions(
    'upstreams',
    upstream?.slug ?? '',
    [
      'read',
      'create',
      'update',
      'connection.update',
      'activation.update',
      'catalog.read',
      'catalog.refresh',
      'test',
      'ownership.transfer',
    ],
    { ownerTeam },
  )
  const mode = useChangeMode()
  const pendingChange = useOpenRequest('upstream', upstream?.slug ?? '')
  const canEdit = pendingChange
    ? false
    : upstream
      ? access.can('update') || session?.writable
      : creationAccess.can('create')
  const editable = canEdit && editing
  const fieldAllowed = (field: string) => {
    if (field === 'ownerTeam') return !upstream || access.can('ownership.transfer')
    if (field === 'enabled') return access.can('activation.update')
    const root = field.split('.')[0]
    if (
      [
        'tls',
        'auth',
        'headers',
        'headerValue',
        'url',
        'fallbackUrls',
        'transport',
        'kind',
        'local',
        'rest',
        'callerContext',
        'requestHeaderMappings',
      ].includes(root)
    )
      return access.can('connection.update')
    return access.can(upstream ? 'update' : 'create')
  }

  const [customSlug, setCustomSlug] = useState(false)
  const [slug, setSlug] = useState(upstream?.slug ?? '')
  const [kind, setKind] = useState<'mcp' | 'rest' | 'local'>(upstream?.kind ?? 'mcp')
  const [local, setLocal] = useState(upstream?.local ?? { tools: [] })
  const [rest, setRest] = useState(upstream?.rest ?? emptyREST())
  const [mockProvider, setMockProvider] = useState({ enabled: false, url: '' })
  useEffect(() => {
    const controller = new AbortController()
    void api
      .mockProvider(controller.signal)
      .then(setMockProvider)
      .catch(() => {})
    return () => controller.abort()
  }, [])

  const [callerContext, setCallerContext] = useState<CallerContextConfig>({
    enabled: upstream?.callerContext?.enabled ?? false,
    namespaces: upstream?.callerContext?.namespaces ?? [],
  })
  const [requestHeaderMappings, setRequestHeaderMappings] = useState<RequestHeaderMapping[]>(
    upstream?.requestHeaderMappings ?? [],
  )
  const operationsHeading = useRef<HTMLElement>(null)
  const [restBlocked, setRestBlocked] = useState(false)
  const [name, setName] = useState(upstream?.name ?? '')
  const [url, setUrl] = useState(upstream?.url ?? '')
  const [fallbacks, setFallbacks] = useState((upstream?.fallbackUrls ?? []).join('\n'))
  const fallbackUrls = () => fallbacks.split(/[\s,]+/).filter(Boolean)
  const [enabled, setEnabled] = useState(upstream?.enabled ?? true)
  const [transport, setTransport] = useState<'streamable_http' | 'sse'>(
    upstream?.transport ?? 'streamable_http',
  )
  // Headers: existing names are masked; only entries the user touches are sent.
  const [existing, setExisting] = useState<string[]>(upstream?.headerNames ?? [])
  const [replaced, setReplaced] = useState<Record<string, string>>({})
  const [removed, setRemoved] = useState<string[]>([])
  const [newName, setNewName] = useState('')
  const [newValue, setNewValue] = useState('')
  const [headerToReplace, setHeaderToReplace] = useState<string | null>(null)
  const [headerReplacement, setHeaderReplacement] = useState('')
  // TLS: the key is write-only; an empty key field keeps the stored one.
  const [caPem, setCaPem] = useState(upstream?.tls?.caPem ?? '')
  const [serverName, setServerName] = useState(upstream?.tls?.serverName ?? '')
  const [clientCert, setClientCert] = useState(upstream?.tls?.clientCertPem ?? '')
  const [clientKey, setClientKey] = useState('')
  const [authType, setAuthType] = useState<'none' | 'oauth_client_credentials'>(
    upstream?.auth?.type === 'oauth_client_credentials' ? 'oauth_client_credentials' : 'none',
  )
  const [tokenUrl, setTokenUrl] = useState(upstream?.auth?.tokenUrl ?? '')
  const [clientId, setClientId] = useState(upstream?.auth?.clientId ?? '')
  const [clientSecret, setClientSecret] = useState('')
  const [scopes, setScopes] = useState((upstream?.auth?.scopes ?? []).join(' '))
  const [audience, setAudience] = useState(upstream?.auth?.audience ?? '')

  const authInput = (): UpstreamAuthInput => {
    if (authType === 'none') {
      return { type: 'none' }
    }
    return {
      type: 'oauth_client_credentials',
      tokenUrl,
      clientId,
      ...(clientSecret && { clientSecret }),
      scopes: scopes.split(/[\s,]+/).filter(Boolean),
      audience: audience || undefined,
    }
  }

  const tlsInput = (): UpstreamTLSInput => ({
    caPem,
    serverName,
    clientCertPem: clientCert,
    ...(clientKey && { clientKeyPem: clientKey }),
  })
  const readFile = (set: (v: string) => void) => (e: ChangeEvent<HTMLInputElement>) => {
    e.target.files?.[0]?.text().then(set)
    e.target.value = ''
  }
  const [err, setErr] = useState('')
  const { busy, run } = useOperation()
  const setSaving = session?.setSaving
  useEffect(() => {
    setSaving?.(busy)
    return () => setSaving?.(false)
  }, [busy, setSaving])
  const { operations, ...connection } = rest
  const sectionValues = {
    identity: [ownerTeam, kind, slug, name, url, fallbacks, enabled, transport],
    security: [
      connection,
      replaced,
      removed,
      newName,
      newValue,
      headerReplacement,
      caPem,
      serverName,
      clientCert,
      clientKey,
      authType,
      tokenUrl,
      clientId,
      clientSecret,
      scopes,
      audience,
    ],
    context: [callerContext, requestHeaderMappings],
    operations,
    local,
  }
  const [initialSections] = useState(sectionValues)
  const modified = (key: keyof typeof sectionValues) =>
    editing &&
    !!upstream &&
    JSON.stringify(sectionValues[key]) !== JSON.stringify(initialSections[key])
  const unsaved = useUnsaved({
    ownerTeam,
    requestHeaderMappings,
    callerContext,
    kind,
    rest,
    restBlocked,
    local,
    slug,
    name,
    url,
    fallbacks,
    enabled,
    transport,
    replaced,
    removed,
    newName,
    newValue,
    headerReplacement,
    caPem,
    serverName,
    clientCert,
    clientKey,
    authType,
    tokenUrl,
    clientId,
    clientSecret,
    scopes,
    audience,
  })
  const dirty = unsaved.dirty || !!session?.dirty
  const identityHeading = useRef<HTMLElement>(null)
  const securityHeading = useRef<HTMLElement>(null)
  const discoveryHeading = useRef<HTMLElement>(null)
  const [discoveredAt, setDiscoveredAt] = useState(upstream?.lastRefreshAt)
  const jump = (heading: typeof identityHeading, label: string) => (
    <button
      type="button"
      className="text-accent-700 underline"
      onClick={() => {
        if (!editing && heading === discoveryHeading) {
          go('tools')
          return
        }
        const target = heading.current
        const group = target?.closest('details')
        if (group) group.open = true
        target?.focus({ preventScroll: true })
        target?.scrollIntoView?.({ block: 'start' })
      }}
    >
      {label}
    </button>
  )
  const close = () => {
    if (!busy) onClose()
  }
  const [test, setTest] = useState<ConnectionTestResult | null>(null)
  const [tools, setTools] = useState<Tool[]>([])

  const [catalog, setCatalog] = useState<Catalog | null>(null)
  const {
    load: loadDiscovery,
    loading: discoveryLoading,
    readError: discoveryError,
  } = useSources(() =>
    upstream
      ? [
          source('Tools', (signal) => api.listTools(upstream.slug, signal), setTools),
          source('Catalog', (signal) => api.listCatalog(upstream.slug, signal), setCatalog),
        ]
      : [],
  )
  useEffect(() => {
    const timer = setTimeout(() => {
      void loadDiscovery()
    }, 0)
    return () => clearTimeout(timer)
  }, [loadDiscovery])

  const addHeader = () => {
    if (!newName.trim()) return
    setReplaced((r) => ({ ...r, [newName.trim()]: newValue }))
    if (!existing.includes(newName.trim())) setExisting((e) => [...e, newName.trim()])
    setNewName('')
    setNewValue('')
  }

  const [openedAt] = useState(() => Date.now())

  const { notify } = useNotifications()
  const validation = useFormValidation()
  const save = async () => {
    let submitted = false
    let saved: Upstream | undefined
    let completed: string[] = []
    await run(async () => {
      if (!editable || session?.blocked || (kind === 'rest' && restBlocked)) return
      setErr('')
      if (
        !validation.check({
          slug: upstream ? undefined : slugError(slug),
          name: upstream
            ? requiredText(name, 'Name', 120)
            : name.length > 120
              ? 'Use 120 characters or fewer.'
              : undefined,
          url: kind === 'local' ? undefined : urlError(url),
          fallbackUrls:
            kind === 'rest'
              ? undefined
              : fallbackUrls().length > 5
                ? 'Use up to five fallback URLs.'
                : fallbackUrls().some((value) => urlError(value))
                  ? 'Each fallback must be an absolute HTTP or HTTPS URL without credentials or fragments.'
                  : undefined,
          'auth.tokenUrl':
            kind === 'mcp' && authType === 'oauth_client_credentials'
              ? urlError(tokenUrl)
              : undefined,
          'auth.clientId':
            kind === 'mcp' && authType === 'oauth_client_credentials'
              ? requiredText(clientId, 'Client ID')
              : undefined,
          headers:
            newName || newValue ? 'Add or clear the pending header before saving.' : undefined,
        })
      )
        return
      try {
        if (requiresReview() && session?.dirty && unsaved.dirty) {
          setErr('Submit connection settings and separately versioned policies one at a time.')
          return
        }
        completed = (await session?.saveSections()) ?? []
        const headers: Record<string, string | null> = { ...replaced }
        removed.forEach((h) => (headers[h] = null))
        if (upstream) {
          saved = !unsaved.dirty
            ? upstream
            : await api.patchUpstream(
                upstream.slug,
                configurationPatch(
                  kind === 'local'
                    ? { ownerTeam, name, enabled, kind, local }
                    : {
                        ownerTeam,
                        requestHeaderMappings,
                        callerContext,
                        name,
                        url,
                        fallbackUrls: kind === 'rest' ? [] : fallbackUrls(),
                        transport,
                        enabled,
                        tls: tlsInput(),
                        ...(kind === 'rest' ? { kind, rest } : { kind, auth: authInput() }),
                        ...(Object.keys(headers).length && { headers }),
                      },
                  {
                    ownerTeam: upstream.ownerTeam ?? '',
                    requestHeaderMappings: upstream.requestHeaderMappings ?? [],
                    callerContext: {
                      enabled: upstream.callerContext?.enabled ?? false,
                      namespaces: upstream?.callerContext?.namespaces ?? [],
                    },
                    name: upstream.name,
                    url: upstream.url,
                    fallbackUrls: upstream.fallbackUrls ?? [],
                    transport: upstream.transport,
                    enabled: upstream.enabled,
                    tls: {
                      caPem: upstream.tls?.caPem ?? '',
                      serverName: upstream.tls?.serverName ?? '',
                      clientCertPem: upstream.tls?.clientCertPem ?? '',
                    },
                    kind: upstream.kind ?? 'mcp',
                    rest: upstream.rest,
                    local: upstream.local,
                    auth:
                      upstream.auth?.type === 'oauth_client_credentials'
                        ? {
                            type: 'oauth_client_credentials',
                            tokenUrl: upstream.auth.tokenUrl ?? '',
                            clientId: upstream.auth.clientId ?? '',
                            scopes: upstream.auth.scopes ?? [],
                            audience: upstream.auth.audience || undefined,
                          }
                        : { type: 'none' },
                  },
                ),
                upstream.version,
              )
        } else {
          const body =
            kind === 'local'
              ? { ownerTeam, name: name || slug, enabled, kind, local, url: '', transport }
              : {
                  ownerTeam,
                  requestHeaderMappings,
                  callerContext,
                  name: name || slug,
                  url,
                  fallbackUrls: kind === 'rest' ? [] : fallbackUrls(),
                  transport,
                  enabled,
                  headers: replaced,
                  tls: tlsInput(),
                  ...(kind === 'rest' ? { kind, rest } : { kind, auth: authInput() }),
                }
          saved = await api.createUpstream(
            slug,
            configurationCreate(
              body,
              {
                enabled: 'activation.update',
                headers: 'connection.update',
                tls: 'connection.update',
                auth: 'connection.update',
                requestHeaderMappings: 'connection.update',
                callerContext: 'connection.update',
                rest: 'connection.update',
              },
              access.can,
            ),
          )
        }
        unsaved.clean()
      } catch (e) {
        if (e instanceof ReviewClosed) {
          if (e.submitted) {
            unsaved.clean()
            session?.discardSections()
            submitted = true
          }
          return
        }
        validation.fail(e)
        if (completed.length)
          setErr(
            `Already saved: ${completed.join(', ')}. Upstream configuration was not saved. Its draft is retained; retry Save after resolving the error.`,
          )
      }
    })
    if (submitted) {
      if (upstream) {
        setEditing(false)
        onSaved(upstream)
      } else onClose()
      return
    }
    if (saved) {
      setEditing(false)
      notify({ title: upstream ? 'Upstream saved' : 'Upstream created', description: saved.name })
      onSaved(saved)
    }
  }

  const runTest = () =>
    run(async () => {
      try {
        // Stored secrets are never readable, so the test uses only headers typed in this session.
        const result = await api.testConnection({
          url,
          transport,
          headers: replaced,
          tls: tlsInput(),
          auth: authInput(),
        })
        setTest(result)
        if (result.ok)
          notify({
            title: 'Connection test passed',
            description: 'The supplied upstream settings were verified.',
          })
      } catch (e) {
        setTest({ ok: false, error: errMsg(e) })
      }
    })

  return (
    <ConfigurationFields.Provider value={fieldAllowed}>
      <FormScope validation={validation}>
        <div className={session ? 'contents layout-stack' : 'page-layout'}>
          <UpstreamHeader
            slug={upstream?.slug}
            title={upstream?.name ?? 'New upstream'}
            description={upstream?.description || 'An upstream service for your virtual endpoints.'}
            version={upstream?.version}
            enabled={!!(upstream || access.can('activation.update')) && enabled}
            editing={editing}
            canEdit={!!canEdit}
            onEdit={() => setEditing(true)}
            close={close}
            actions={<InvocationSecurityLink />}
          />
          {pendingChange && <Locked change={pendingChange} />}
          {upstream && editing && mode === false && <Impact slug={upstream.slug} />}
          {upstream && !editing && <UpstreamTabs />}
          {editing && (
            <EditorSaveBar
              dirty={!!upstream && dirty}
              status={
                upstream
                  ? `Editing draft of saved version ${upstream.version}${dirty ? '' : ' · No unsaved changes'}`
                  : 'New upstream draft'
              }
              detail={
                kind === 'rest' && restBlocked
                  ? 'Finish or cancel the import, and resolve editor errors before saving.'
                  : newName || newValue
                    ? 'Add or clear the pending header before saving.'
                    : (!url && kind !== 'local') || (!upstream && !slug)
                      ? 'Enter an identifier and connection URL before saving.'
                      : session?.blocked
                        ? 'Check invocation security, audit masking and REST target quota settings for errors before saving.'
                        : session
                          ? 'Save applies all pending changes. Cancel discards unsaved changes.'
                          : 'Changes apply only after Save. Stored secrets are kept unless explicitly replaced.'
              }
              busy={busy}
              busyLabel="Working…"
              disabled={
                !editable ||
                (!!upstream && !dirty) ||
                !!session?.blocked ||
                (!upstream && !access.can('create')) ||
                (kind === 'rest' && restBlocked)
              }
              onSave={() => void save()}
              onCancel={() =>
                upstream
                  ? unsaved.guard(() => {
                      session?.discardSections()
                      unsaved.clean()
                      setEditing(false)
                      onReload(upstream)
                    }, session?.dirty)
                  : close()
              }
            />
          )}
          {err && <ErrorBox>{err}</ErrorBox>}
          <FormErrors validation={validation} />
          <StaleRecovery
            message={[err, ...validation.issues.map((issue) => issue.message)].join('; ')}
            reload={async () => {
              const latest = upstream ? await api.getUpstream(upstream.slug) : undefined
              if (!latest)
                throw new Error('This upstream was deleted. Cancel the draft and refresh the list.')
              unsaved.clean()
              onReload(latest)
            }}
          />
          <div className={editing || active === 'configuration' ? 'layout-stack' : 'hidden'}>
            {kind !== 'local' && (
              <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
                <SummaryTile
                  label="Transport"
                  value={
                    rest.mock
                      ? 'Mock / WireMock'
                      : kind === 'rest'
                        ? 'REST API'
                        : transport === 'sse'
                          ? 'Legacy SSE'
                          : 'Streamable HTTP'
                  }
                  detail={jump(
                    identityHeading,
                    editing ? 'Current draft transport' : 'Saved endpoint transport',
                  )}
                  icon={Cable}
                />
                <SummaryTile
                  label="Authentication"
                  value={
                    kind === 'rest'
                      ? {
                          none: 'None',
                          basic: 'Basic',
                          bearer: 'Bearer token',
                          oauth2: 'OAuth 2.0',
                        }[rest.auth.type] || 'None'
                      : authType === 'none'
                        ? existing.some((h) => !removed.includes(h))
                          ? 'Headers'
                          : 'None'
                        : 'OAuth 2.0'
                  }
                  detail={jump(
                    securityHeading,
                    kind === 'rest'
                      ? 'Service authentication'
                      : authType === 'none'
                        ? `${existing.filter((h) => !removed.includes(h)).length} configured headers`
                        : 'Client credentials grant',
                  )}
                  icon={KeyRound}
                />
                <SummaryTile
                  label={kind === 'rest' ? 'Enabled REST tools' : 'Discovered tools'}
                  value={
                    kind === 'rest'
                      ? rest.operations.filter((op) => op.enabled).length
                      : (upstream?.toolCount ?? '—')
                  }
                  detail={
                    kind === 'rest' ? (
                      <button
                        type="button"
                        className="text-accent-700 underline"
                        onClick={() => {
                          if (!editing) go('tools')
                          requestAnimationFrame(() => {
                            const heading = operationsHeading.current
                            if (!heading) return
                            const group = heading.closest('details')
                            if (group) group.open = true
                            heading.focus({ preventScroll: true })
                            heading.scrollIntoView({ block: 'start' })
                          })
                        }}
                      >
                        View REST operations ({rest.operations.length})
                      </button>
                    ) : upstream ? (
                      jump(discoveryHeading, 'View discovered tools')
                    ) : (
                      'Available after saving & discovery'
                    )
                  }
                  icon={Wrench}
                />
                <SummaryTile
                  label="Recorded health"
                  value={
                    upstream?.enabled === false
                      ? 'Disabled'
                      : (upstream?.health?.state ?? 'Unknown')
                  }
                  detail="Stored observation · not a live check"
                  icon={Activity}
                />
              </div>
            )}
            <ConfigurationGroup
              title="Connection & identity"
              key={String(editing)}
              summaryRef={identityHeading}
              modified={modified('identity')}
              description={
                kind === 'local'
                  ? 'Tools hosted by VMCP'
                  : upstream
                    ? `${name} · ${kind.toUpperCase()} · ${enabled ? 'Enabled' : 'Disabled'}`
                    : 'Start with a name, type and endpoint URL'
              }
              defaultOpen
            >
              <div className="layout-stack mt-4">
                <div
                  className={clsx(
                    'grid items-start layout-grid',
                    kind === 'mcp' && 'xl:grid-cols-[1.4fr_1fr]',
                  )}
                >
                  <ServerPanel
                    title="Connection settings"
                    description={
                      editing
                        ? 'Edit the endpoint and transport for this upstream'
                        : 'Saved endpoint and routing configuration'
                    }
                    icon={Cable}
                    actions={
                      upstream &&
                      url &&
                      /^https?:\/\/[^@?#*]+$/i.test(url) &&
                      !url.includes('…') ? (
                        <CopyButton value={url} label="Copy upstream URL" />
                      ) : undefined
                    }
                  >
                    <fieldset
                      disabled={!editable || busy}
                      className="min-w-0 space-y-4 border-0 panel-body m-0"
                    >
                      <div className={clsx(!upstream && 'grid items-start gap-4 sm:grid-cols-2')}>
                        <FormField
                          name="name"
                          label="Name"
                          hint="Display name, up to 120 characters. New upstreams use the slug if left empty."
                        >
                          <input
                            className={clsx(input, 'mt-1')}
                            value={name}
                            onChange={(e) => {
                              setName(e.target.value)
                              if (!upstream && !customSlug) {
                                validation.clear('slug')
                                setSlug(slugFromName(e.target.value))
                              }
                            }}
                          />
                        </FormField>
                        {!upstream && (
                          <FormField
                            name="slug"
                            label="Slug"
                            required
                            hint="Suggested from the name. Use up to 63 lowercase letters, numbers or hyphens. Cannot be changed after creation."
                          >
                            <input
                              className={clsx(input, 'mt-1')}
                              value={slug}
                              onChange={(e) => {
                                setCustomSlug(e.target.value !== '')
                                setSlug(e.target.value)
                              }}
                              placeholder="github"
                            />
                          </FormField>
                        )}
                      </div>
                      <fieldset
                        disabled={!fieldAllowed('ownerTeam')}
                        className="m-0 min-w-0 border-0 p-0"
                      >
                        <TeamSelect value={ownerTeam} onChange={setOwnerTeam} />
                      </fieldset>
                      <FormField
                        name="kind"
                        label="Upstream type"
                        hint="Type cannot change after creation."
                      >
                        <Select
                          className={input}
                          disabled={!!upstream}
                          value={kind === 'rest' && rest.mock ? 'mock' : kind}
                          onChange={(e) => {
                            const type = e.target.value
                            setKind(type === 'mock' ? 'rest' : (type as 'mcp' | 'rest' | 'local'))
                            if (type === 'mock') {
                              setRest({
                                ...emptyREST(),
                                allowInsecureHttp: mockProvider.url.startsWith('http:'),
                                mock: {},
                              })
                              setUrl(mockProvider.url)
                            } else if (rest.mock) {
                              setRest(emptyREST())
                              setUrl('')
                            }
                          }}
                        >
                          <option value="mcp">MCP server</option>
                          <option value="rest">REST API</option>
                          <option value="local">Local tools</option>
                          <option value="mock" disabled={!mockProvider.enabled}>
                            Mock upstream (WireMock)
                            {!mockProvider.enabled ? ' · not configured' : ''}
                          </option>
                        </Select>
                      </FormField>
                      {kind !== 'local' && (
                        <FormField
                          name="url"
                          label="URL"
                          required
                          hint={
                            rest.mock
                              ? 'Shared WireMock endpoint configured by the operator. Each mock upstream gets its own namespace.'
                              : kind === 'rest'
                                ? 'Base URL of your REST service. Operation paths are appended to it.'
                                : 'Absolute HTTP or HTTPS endpoint, without credentials or a fragment.'
                          }
                        >
                          <input
                            className={clsx(input, 'mt-1')}
                            readOnly={!!rest.mock}
                            value={url}
                            onChange={(e) => setUrl(e.target.value)}
                            placeholder={
                              kind === 'rest' ? 'https://api.example.com/v1' : 'https://host/mcp'
                            }
                          />
                        </FormField>
                      )}
                      {kind === 'mcp' && (
                        <>
                          <FormField
                            name="fallbackUrls"
                            label="Fallback URLs"
                            hint="Optional. Up to five distinct URLs, one per line, tried in order."
                          >
                            <textarea
                              className={clsx(input, 'mt-1 font-mono')}
                              rows={2}
                              value={fallbacks}
                              onChange={(e) => setFallbacks(e.target.value)}
                            />
                          </FormField>
                          <FormField
                            name="transport"
                            label="Transport"
                            required
                            help="Choose the protocol implemented by this MCP endpoint. Changing this setting does not automatically test or discover the server."
                            hint="Choose the protocol supported by the upstream."
                          >
                            <Select
                              className={clsx(input, 'mt-1')}
                              value={transport}
                              onChange={(e) =>
                                setTransport(e.target.value as 'streamable_http' | 'sse')
                              }
                            >
                              <option value="streamable_http">Streamable HTTP</option>
                              <option value="sse">Legacy SSE</option>
                            </Select>
                          </FormField>
                        </>
                      )}
                      <Switch
                        label="Enabled"
                        field="enabled"
                        checked={!!(upstream || access.can('activation.update')) && enabled}
                        description={
                          !upstream && !access.can('activation.update')
                            ? 'This upstream will be created disabled. Activation requires additional permission.'
                            : undefined
                        }
                        onChange={(e) => setEnabled(e.target.checked)}
                      />
                    </fieldset>
                  </ServerPanel>
                  {kind === 'mcp' && (
                    <div className="min-w-0 layout-stack">
                      <ServerPanel
                        title="Connection verification"
                        description="Explicit tests for saved or edited settings"
                        icon={PlugZap}
                        footer="A test checks the gateway-to-upstream connection. It does not verify a client’s access to virtual servers."
                      >
                        <div className="space-y-4 panel-body">
                          {upstream && (
                            <div>
                              <Button
                                loading={busy}
                                className={btn}
                                disabled={busy || !access.can('test')}
                                onClick={() =>
                                  run(async () => {
                                    setErr('')
                                    try {
                                      const result = await api.testStoredConnection(upstream.slug)
                                      setTest(result)
                                      if (result.ok)
                                        notify({
                                          title: 'Connection test passed',
                                          description: 'The saved upstream settings were verified.',
                                        })
                                    } catch (e) {
                                      setErr(errMsg(e))
                                    }
                                  })
                                }
                              >
                                Test stored credentials
                              </Button>
                              <p className="mt-2 text-xs leading-relaxed text-ink-muted">
                                Uses the saved upstream settings and stored credentials.
                              </p>
                            </div>
                          )}
                          {editing && (
                            <div className={upstream ? 'border-t border-line pt-4' : ''}>
                              <Button
                                loading={busy}
                                className={btn}
                                disabled={
                                  !editable || busy || !url || !access.can('connection.update')
                                }
                                onClick={runTest}
                              >
                                Test edited connection
                              </Button>
                              <p className="mt-2 text-xs leading-relaxed text-ink-muted">
                                The edited test only uses headers entered here; stored header values
                                cannot be read back.
                              </p>
                            </div>
                          )}
                          {!canEdit && (
                            <p className="text-xs text-ink-muted">
                              Connection tests require editor access.
                            </p>
                          )}
                          {busy && (
                            <p className="text-xs text-ink-muted">An operation is in progress…</p>
                          )}
                          {test && (
                            <div
                              role="status"
                              className={clsx(
                                'flex items-start gap-2 rounded-lg border p-3 text-xs leading-relaxed',
                                test.ok
                                  ? 'border-green-200 bg-green-50 text-green-700'
                                  : 'border-red-200 bg-red-50 text-red-700',
                              )}
                            >
                              {test.ok ? (
                                <CheckCircle2
                                  aria-hidden="true"
                                  className="mt-0.5 icon-control shrink-0"
                                />
                              ) : (
                                <XCircle
                                  aria-hidden="true"
                                  className="mt-0.5 icon-control shrink-0"
                                />
                              )}
                              <span>
                                {test.ok
                                  ? `Connected${test.toolCount != null ? ` · ${test.toolCount} tools` : ''}`
                                  : (test.error ?? 'Connection failed')}
                              </span>
                            </div>
                          )}
                        </div>
                      </ServerPanel>
                      {upstream && (
                        <ServerPanel
                          title="Recorded node health"
                          description="Last received health and discovery observations"
                          icon={Activity}
                          footer="Stored observations may be stale. Use an explicit connection test to check connectivity."
                        >
                          <dl className="divide-y divide-line panel-inset">
                            <DetailRow label="Health">
                              <Pill
                                status={
                                  upstream.enabled
                                    ? (upstream.health?.state ?? 'unknown')
                                    : 'disabled'
                                }
                              />
                            </DetailRow>
                            <DetailRow label="Last discovery">
                              {fmt(upstream.lastRefreshAt)}
                            </DetailRow>
                          </dl>
                          {upstream.lastRefreshError && (
                            <p className="mx-5 mb-4 break-words rounded-lg bg-red-50 p-3 text-xs text-red-700">
                              {upstream.lastRefreshError}
                            </p>
                          )}
                          <div className="divide-y divide-line border-t border-line">
                            {(upstream.health?.nodes ?? []).map((node) => (
                              <details key={node.node} className="panel-inset py-4">
                                <summary className="cursor-pointer text-xs">
                                  <span className="font-medium">{node.node}</span>
                                  <span className="ml-2 text-ink-muted">
                                    {node.state} · {node.latencyMs} ms
                                  </span>
                                </summary>
                                <dl className="mt-2 divide-y divide-line">
                                  <DetailRow label="Checked">{fmt(node.checkedAt)}</DetailRow>
                                  <DetailRow label="Circuit breaker">
                                    {node.breaker.replaceAll('_', ' ')}
                                  </DetailRow>
                                  <DetailRow label="URL">
                                    <span className="break-all font-mono">{node.url}</span>
                                  </DetailRow>
                                </dl>
                                {node.error && (
                                  <p className="mt-2 break-words text-xs text-red-700">
                                    {node.error}
                                  </p>
                                )}
                              </details>
                            ))}
                            {!upstream.health?.nodes?.length && (
                              <EmptyState title="No node health observations available." compact />
                            )}
                          </div>
                        </ServerPanel>
                      )}
                    </div>
                  )}
                </div>
              </div>
            </ConfigurationGroup>
            {kind !== 'local' && (
              <>
                <ConfigurationGroup
                  title="Authentication, TLS & headers"
                  summaryRef={securityHeading}
                  modified={modified('security')}
                  key={String(editing)}
                  description={`${kind === 'rest' ? rest.auth.type : authType === 'none' ? 'No OAuth' : 'OAuth enabled'} · ${existing.filter((h) => !removed.includes(h)).length} headers${caPem ? ' · Custom CA' : ''}${clientCert ? ' · Client certificate' : ''}`}
                >
                  <div className="layout-stack mt-4">
                    {kind === 'rest' && (
                      <RESTConnectionSettings
                        value={rest}
                        onChange={
                          editable && !busy && access.can('connection.update') ? setRest : undefined
                        }
                      />
                    )}
                    <div>
                      <h2 className="section-title">Security & credentials</h2>
                      <p className="section-description mt-1 text-sm text-ink-muted">
                        Transport trust, upstream authentication and write-only secrets.
                      </p>
                    </div>
                    <div className="grid items-start layout-grid xl:grid-cols-2">
                      <ServerPanel
                        title="Transport security"
                        description="Custom trust and mutual TLS settings"
                        icon={ShieldCheck}
                      >
                        <fieldset
                          disabled={!editable || busy || !access.can('connection.update')}
                          className="min-w-0 border-0 panel-body m-0"
                        >
                          <>
                            {!editing && !(caPem || serverName || clientCert) && (
                              <p className="mb-3 text-xs leading-relaxed text-ink-muted">
                                Uses system trust. No custom CA, server name or client certificate
                                is configured.
                              </p>
                            )}
                            <details
                              className="min-w-0"
                              open={!!(caPem || serverName || clientCert)}
                            >
                              <summary className="cursor-pointer text-sm font-medium">
                                TLS (custom CA, server name, mTLS)
                              </summary>
                              <div className="mt-3 space-y-3">
                                <FormField
                                  name="tls.caPem"
                                  label="CA certificate(s)"
                                  hint="Optional. PEM certificates trusted only for this upstream."
                                >
                                  <textarea
                                    className={clsx(input, 'mt-1 font-mono text-xs')}
                                    rows={4}
                                    value={caPem}
                                    onChange={(e) => setCaPem(e.target.value)}
                                    placeholder="-----BEGIN CERTIFICATE-----"
                                  />
                                </FormField>
                                <input
                                  type="file"
                                  accept=".pem,.crt,.cer"
                                  onChange={readFile(setCaPem)}
                                  className="max-w-full text-xs"
                                  aria-label="Upload CA PEM"
                                />
                                {upstream &&
                                  (upstream.tls?.caCerts?.length ?? 0) > 0 &&
                                  caPem === upstream.tls.caPem && (
                                    <ul className="text-xs text-ink-muted">
                                      {upstream.tls.caCerts.map((c, i) => (
                                        <li key={i} className="truncate" data-tooltip={c.subject}>
                                          {c.subject} · expires{' '}
                                          {new Date(c.notAfter).toLocaleDateString()}
                                          {Date.parse(c.notAfter) < openedAt && (
                                            <span className="ml-1 text-red-700">expired</span>
                                          )}
                                        </li>
                                      ))}
                                    </ul>
                                  )}
                                <FormField
                                  name="tls.serverName"
                                  label="Server name"
                                  hint="Optional. Override the TLS server name."
                                >
                                  <input
                                    className={clsx(input, 'mt-1')}
                                    value={serverName}
                                    onChange={(e) => setServerName(e.target.value)}
                                    placeholder="mcp.internal.example"
                                  />
                                </FormField>
                                <FormField
                                  name="tls.clientCertPem"
                                  label="Client certificate"
                                  hint="Optional. PEM certificate used for mutual TLS."
                                >
                                  <textarea
                                    className={clsx(input, 'mt-1 font-mono text-xs')}
                                    rows={3}
                                    value={clientCert}
                                    onChange={(e) => setClientCert(e.target.value)}
                                  />
                                </FormField>
                                <input
                                  type="file"
                                  accept=".pem,.crt,.cer"
                                  disabled={!fieldAllowed('tls.clientCertPem')}
                                  onChange={readFile(setClientCert)}
                                  className="max-w-full text-xs"
                                  aria-label="Upload client certificate"
                                />
                                <FormField
                                  name="tls.clientKeyPem"
                                  label="Client key"
                                  hint="Write-only. Leave empty to keep the stored private key."
                                >
                                  <textarea
                                    className={clsx(input, 'mt-1 font-mono text-xs')}
                                    rows={3}
                                    value={clientKey}
                                    onChange={(e) => setClientKey(e.target.value)}
                                    placeholder={
                                      upstream?.tls?.hasClientKey
                                        ? '•••••••• stored — paste to replace'
                                        : '-----BEGIN PRIVATE KEY-----'
                                    }
                                  />
                                </FormField>
                                <p className="text-xs text-ink-muted">
                                  Certificate verification can't be disabled. Using the self-signed
                                  server certificate as the CA is fine.
                                </p>
                              </div>
                            </details>
                          </>
                        </fieldset>
                      </ServerPanel>
                      {kind === 'mcp' && (
                        <ServerPanel
                          title="OAuth authentication"
                          description="Token endpoint and client credentials"
                          icon={Fingerprint}
                        >
                          <fieldset
                            disabled={!editable || busy || !access.can('connection.update')}
                            className="min-w-0 border-0 panel-body m-0"
                          >
                            <details
                              className="min-w-0"
                              open={authType === 'oauth_client_credentials'}
                            >
                              <summary className="cursor-pointer text-sm font-medium">
                                OAuth 2.0 Client Credentials
                              </summary>
                              <div className="mt-3 space-y-3">
                                <Switch
                                  label="Enable OAuth client credentials"
                                  field="auth.type"
                                  checked={authType === 'oauth_client_credentials'}
                                  onChange={(e) =>
                                    setAuthType(
                                      e.target.checked ? 'oauth_client_credentials' : 'none',
                                    )
                                  }
                                />
                                {authType === 'oauth_client_credentials' && (
                                  <>
                                    <FormField
                                      name="auth.tokenUrl"
                                      label="Token URL"
                                      required
                                      hint="OAuth token endpoint. Use an absolute HTTP or HTTPS URL."
                                    >
                                      <input
                                        className={clsx(input, 'mt-1')}
                                        value={tokenUrl}
                                        onChange={(e) => setTokenUrl(e.target.value)}
                                        placeholder="https://idp.example.com/oauth/token"
                                      />
                                    </FormField>
                                    <FormField
                                      name="auth.clientId"
                                      label="Client ID"
                                      required
                                      hint="Client identifier registered with the upstream identity provider."
                                    >
                                      <input
                                        className={clsx(input, 'mt-1')}
                                        value={clientId}
                                        onChange={(e) => setClientId(e.target.value)}
                                      />
                                    </FormField>
                                    <FormField
                                      name="auth.clientSecret"
                                      label="Client secret"
                                      hint="Write-only. Leave empty to keep a stored secret."
                                    >
                                      <input
                                        type="password"
                                        className={clsx(input, 'mt-1')}
                                        value={clientSecret}
                                        onChange={(e) => setClientSecret(e.target.value)}
                                        placeholder={
                                          upstream?.auth?.hasClientSecret
                                            ? '•••••••• stored — type to replace'
                                            : 'Secret'
                                        }
                                      />
                                    </FormField>
                                    <FormField
                                      name="auth.scopes"
                                      label="Scopes"
                                      hint="Optional. Separate OAuth scopes with spaces."
                                    >
                                      <input
                                        className={clsx(input, 'mt-1 font-mono text-xs')}
                                        value={scopes}
                                        onChange={(e) => setScopes(e.target.value)}
                                        placeholder="mcp.read mcp.tools"
                                      />
                                    </FormField>
                                    <FormField
                                      name="auth.audience"
                                      label="Audience"
                                      hint="Optional. Resource audience expected by the upstream."
                                    >
                                      <input
                                        className={clsx(input, 'mt-1')}
                                        value={audience}
                                        onChange={(e) => setAudience(e.target.value)}
                                        placeholder="fixture"
                                      />
                                    </FormField>
                                    <p className="text-xs text-ink-muted">
                                      The gateway fetches and caches access tokens from the token
                                      endpoint and automatically retries once on 401. Cannot be
                                      combined with a static Authorization header.
                                    </p>
                                  </>
                                )}
                              </div>
                            </details>
                          </fieldset>
                        </ServerPanel>
                      )}
                    </div>

                    <ServerPanel
                      title="Request headers"
                      description="Stored values remain masked; only explicit changes are sent"
                      icon={Code2}
                      footer="Header values are write-only. Replacing or removing a header takes effect after Save."
                    >
                      {editing ? (
                        <fieldset
                          disabled={!editable || busy || !access.can('connection.update')}
                          className="min-w-0 border-0 panel-body m-0"
                        >
                          <div>
                            <div className="space-y-2">
                              {existing
                                .filter((h) => !removed.includes(h))
                                .map((h) => (
                                  <div
                                    key={h}
                                    className="flex min-w-0 flex-wrap items-center gap-2 text-sm"
                                  >
                                    <span className="min-w-0 flex-1 truncate surface-inset px-3 py-2">
                                      {h}{' '}
                                      <span className="text-ink-muted">
                                        {replaced[h] !== undefined ? '(new value)' : '••••••••'}
                                      </span>
                                    </span>
                                    <button
                                      className={btn}
                                      onClick={() => {
                                        setHeaderToReplace(h)
                                        setHeaderReplacement('')
                                      }}
                                    >
                                      Replace
                                    </button>
                                    <button
                                      className={`${btn} action-danger-outline action-icon`}
                                      aria-label="Remove header"
                                      onClick={() => setRemoved((r) => [...r, h])}
                                    >
                                      <X aria-hidden="true" className="icon-inline" />
                                    </button>
                                  </div>
                                ))}
                              <div className="flex flex-col items-start gap-3 sm:flex-row">
                                <FormField
                                  name="headers"
                                  label="New header name"
                                  className="w-full sm:flex-1"
                                  hint="Optional. Add the header to this draft before saving."
                                >
                                  <input
                                    className={input}
                                    aria-label="New header name"
                                    placeholder="Header"
                                    value={newName}
                                    onChange={(e) => setNewName(e.target.value)}
                                  />
                                </FormField>
                                <FormField
                                  name="headerValue"
                                  label="New header value"
                                  className="w-full sm:flex-1"
                                  hint="Write-only. Header values are never shown again."
                                >
                                  <input
                                    className={input}
                                    type="password"
                                    aria-label="New header value"
                                    placeholder="Value"
                                    value={newValue}
                                    onChange={(e) => setNewValue(e.target.value)}
                                  />
                                </FormField>
                                <button
                                  className={btn}
                                  disabled={!newName.trim()}
                                  onClick={addHeader}
                                >
                                  Add
                                </button>
                              </div>
                            </div>
                          </div>
                        </fieldset>
                      ) : (
                        <div className="divide-y divide-line panel-inset">
                          {existing.length ? (
                            existing.map((header) => (
                              <div
                                key={header}
                                className="flex min-w-0 items-center justify-between gap-4 py-4"
                              >
                                <span className="min-w-0 break-all font-mono text-xs">
                                  {header}
                                </span>
                                <span className="shrink-0 text-xs text-ink-muted">
                                  Value stored · masked
                                </span>
                              </div>
                            ))
                          ) : (
                            <EmptyState title="No request headers configured." compact />
                          )}
                        </div>
                      )}
                    </ServerPanel>
                  </div>
                </ConfigurationGroup>
                <ConfigurationGroup
                  title="Per-call context"
                  description={`${requestHeaderMappings.length} HTTP header mappings · Caller metadata ${callerContext.enabled ? 'enabled' : 'disabled'}`}
                  key={'ctx' + String(editing)}
                  modified={modified('context')}
                  defaultOpen={
                    (!editing || !upstream) &&
                    (callerContext.enabled || requestHeaderMappings.length > 0)
                  }
                >
                  <fieldset
                    id="upstream-call-context"
                    disabled={!editable || busy || !access.can('connection.update')}
                    className="layout-stack m-0 min-w-0 border-0 p-0"
                  >
                    <RequestHeaderMappings
                      value={requestHeaderMappings}
                      onChange={editable && !busy ? setRequestHeaderMappings : undefined}
                    />
                    <CallerContextEditor
                      value={callerContext}
                      kind={kind}
                      onChange={editable && !busy ? setCallerContext : undefined}
                    />
                  </fieldset>
                </ConfigurationGroup>
              </>
            )}
          </div>
          <div className={editing || active === 'tools' ? 'layout-stack' : 'hidden'}>
            {kind === 'local' && (
              <ConfigurationGroup
                plain={!editing || !upstream}
                title="Local tools"
                modified={modified('local')}
                description={`${local.tools.length} tools`}
              >
                <LocalToolsEditor
                  value={local.tools}
                  disabled={!editable || busy || !access.can('connection.update')}
                  onChange={(tools) => setLocal({ tools })}
                />
              </ConfigurationGroup>
            )}
            {kind === 'rest' && (
              <ConfigurationGroup
                summaryRef={operationsHeading}
                title="REST operations"
                key={String(editing)}
                modified={modified('operations')}
                description={`${operations.length} operations · ${operations.filter((o) => o.enabled).length} enabled · ${operations.filter((o) => !o.enabled).length} disabled`}
                defaultOpen={!editing || !upstream}
              >
                <RESTUpstreamEditor
                  refresh={
                    upstream &&
                    !editing &&
                    access.can('catalog.refresh') && (
                      <button
                        className={btn}
                        disabled={busy}
                        onClick={() =>
                          run(async () => {
                            try {
                              setErr('')
                              await api.refreshTools(upstream.slug)
                              notify({ title: 'REST tools refreshed', description: upstream.name })
                            } catch (error) {
                              setErr(errMsg(error))
                            }
                          })
                        }
                      >
                        Refresh Tools
                      </button>
                    )
                  }
                  value={rest}
                  onChange={
                    editable && !busy && access.can('connection.update') ? setRest : undefined
                  }
                  upstream={upstream}
                  onInvalidChange={setRestBlocked}
                />
              </ConfigurationGroup>
            )}
            {headerToReplace && (
              <Modal
                title={`Replace ${headerToReplace}`}
                description="The new header value stays in this draft until you save the upstream."
                onClose={() => {
                  setHeaderToReplace(null)
                  setHeaderReplacement('')
                }}
              >
                <div className="layout-stack">
                  <FormField
                    name="headers"
                    label="Replacement header value"
                    hint="Write-only. The replacement stays in this draft until Save."
                  >
                    <input
                      type="password"
                      autoComplete="off"
                      className={`${input} mt-2`}
                      value={headerReplacement}
                      onChange={(e) => setHeaderReplacement(e.target.value)}
                    />
                  </FormField>
                  <div className="flex flex-wrap justify-end gap-3">
                    <button
                      className={btn}
                      onClick={() => {
                        setHeaderToReplace(null)
                        setHeaderReplacement('')
                      }}
                    >
                      Cancel
                    </button>
                    <button
                      className={primary}
                      onClick={() => {
                        setReplaced((r) => ({ ...r, [headerToReplace]: headerReplacement }))
                        setHeaderToReplace(null)
                        setHeaderReplacement('')
                      }}
                    >
                      Use replacement
                    </button>
                  </div>
                </div>
              </Modal>
            )}
            {kind === 'mcp' && editing && !upstream && (
              <ServerPanel
                title="Capability discovery"
                description="Discover tools, resources and prompts after saving the upstream"
                icon={Wrench}
              >
                <div className="space-y-2 panel-body text-xs leading-relaxed text-ink-muted">
                  <p>
                    Save the connection settings, test stored credentials, then discover
                    capabilities on the saved upstream.
                  </p>
                  <p>
                    Capability selections and aliases are configured separately in a virtual server.
                  </p>
                </div>
              </ServerPanel>
            )}
            {kind === 'mcp' && upstream && (
              <ConfigurationGroup
                plain={!editing}
                summaryRef={discoveryHeading}
                title="Tool discovery"
                description={`${upstream.toolCount} stored tools`}
              >
                <UpstreamDiscovery
                  lastRefreshAt={discoveredAt}
                  tools={tools}
                  catalog={catalog}
                  loading={discoveryLoading}
                  error={discoveryError}
                  discover={
                    !editing && access.can('catalog.refresh')
                      ? () =>
                          run(async () => {
                            try {
                              setErr('')
                              const result = await api.refreshTools(upstream.slug)
                              await loadDiscovery()
                              setDiscoveredAt(new Date().toISOString())
                              notify({ title: 'Discovery refreshed', description: upstream.name })
                              if (result.orphanedSelections?.length)
                                setErr(
                                  'Removed capabilities are still selected by: ' +
                                    result.orphanedSelections
                                      .map((item) => item.virtualServer + ':' + item.tool)
                                      .join(', '),
                                )
                            } catch (error) {
                              setErr(errMsg(error))
                            }
                          })
                      : undefined
                  }
                  busy={busy}
                  reload={loadDiscovery}
                />
              </ConfigurationGroup>
            )}
          </div>
        </div>
      </FormScope>
    </ConfigurationFields.Provider>
  )
}
