import { useSearchParams } from 'react-router-dom'
import { useMemo, type ComponentProps } from 'react'
import { useMockProvider } from './useMockProvider'
import { ToolTabs } from '../connections/ToolViews'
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
import ServerHeader from '../connections/ServerHeader'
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

import { focusEditorField, revealEditorError } from '../connections/editor-focus'
import EditorSaveBar from '../connections/EditorSaveBar'
import UpstreamDiscovery from '../connections/UpstreamDiscovery'
import { DetailRow, ServerPanel, SummaryTile } from '../connections/ServerPanels'
import { fmt } from '../format'
import { btn, input, primary } from '../styles'

const errMsg = (e: unknown) => (e instanceof ApiError ? e.message : String(e))

type EditorProps = {
  upstream: Exclude<Upstream, { kind: 'composite_rest' }> | null
  onClose: () => void
  onReload: (upstream: Upstream) => void
  onSaved: (saved: Upstream) => void
}
export default function UpstreamDetailForm(props: EditorProps) {
  const [params] = useSearchParams()
  const provider = useMockProvider()
  const type = props.upstream ? null : params.get('kind')
  if (type === 'mock' && !provider?.enabled)
    return (
      <div className="page-layout">
        <p role="status">{provider ? 'WireMock is unavailable.' : 'Checking WireMock…'}</p>
        <Button onClick={props.onClose}>Back to upstreams</Button>
      </div>
    )
  return (
    <Editor {...props} initialType={type} mockProvider={provider ?? { enabled: false, url: '' }} />
  )
}
function Sections({ editing, ...props }: ComponentProps<typeof ToolTabs> & { editing: boolean }) {
  return editing ? <ToolTabs {...props} /> : <>{props.children}</>
}

function Editor({
  initialType,
  mockProvider,
  upstream,
  onClose,
  onSaved,
  onReload,
}: EditorProps & { initialType: string | null; mockProvider: { enabled: boolean; url: string } }) {
  const [section, setSection] = useState(upstream ? 'all' : 'general')
  const sections = useRef<HTMLDivElement>(null)
  function showSection(id: string) {
    setSection(id)
    const panel = sections.current?.querySelector<HTMLElement>('[data-section="' + id + '"]')
    const disclosure = panel?.querySelector('details')
    if (disclosure) disclosure.open = true
  }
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
  const [kind, setKind] = useState<'mcp' | 'rest' | 'local'>(
    upstream?.kind ??
      (initialType === 'local'
        ? 'local'
        : initialType === 'rest' || initialType === 'mock'
          ? 'rest'
          : 'mcp'),
  )
  const [local, setLocal] = useState(upstream?.local ?? { tools: [] })
  const newMock = () => ({
    ...emptyREST(),
    mock: {},
    allowInsecureHttp: mockProvider.url.startsWith('http:'),
  })
  const [rest, setRest] = useState(
    () => upstream?.rest ?? (initialType === 'mock' ? newMock() : emptyREST()),
  )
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
  const [url, setUrl] = useState(upstream?.url ?? (initialType === 'mock' ? mockProvider.url : ''))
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

  const authInput = useMemo<UpstreamAuthInput>(() => {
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
  }, [authType, tokenUrl, clientId, clientSecret, scopes, audience])

  const tlsInput = useMemo<UpstreamTLSInput>(
    () => ({
      caPem,
      serverName,
      clientCertPem: clientCert,
      ...(clientKey && { clientKeyPem: clientKey }),
    }),
    [caPem, serverName, clientCert, clientKey],
  )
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
  // Isolate live service credentials and mappings from WireMock, even during type switches.
  const endpoint = {
    rest,
    url,
    replaced,
    existing,
    removed,
    newName,
    newValue,
    callerContext,
    requestHeaderMappings,
    caPem,
    serverName,
    clientCert,
    clientKey,
  }
  const alternate = useRef<typeof endpoint | null>(null)
  function changeType(type: string) {
    if ((type === 'mock') !== !!rest.mock) {
      const next = alternate.current
      alternate.current = endpoint
      setRest(next?.rest ?? (type === 'mock' ? newMock() : emptyREST()))
      setUrl(next?.url ?? (type === 'mock' ? mockProvider.url : ''))
      setReplaced(next?.replaced ?? {})
      setExisting(next?.existing ?? [])
      setRemoved(next?.removed ?? [])
      setNewName(next?.newName ?? '')
      setNewValue(next?.newValue ?? '')
      setCallerContext(next?.callerContext ?? { enabled: false, namespaces: [] })
      setRequestHeaderMappings(next?.requestHeaderMappings ?? [])
      setCaPem(next?.caPem ?? '')
      setServerName(next?.serverName ?? '')
      setClientCert(next?.clientCert ?? '')
      setClientKey(next?.clientKey ?? '')
    }
    setKind(type === 'local' ? 'local' : type === 'mcp' ? 'mcp' : 'rest')
  }
  const savedOps = new Map(upstream?.rest?.operations.map((op) => [op.name, op]))
  const newCount = operations.filter((op) => !savedOps.has(op.name)).length
  const changedCount = operations.filter(
    (op) => savedOps.has(op.name) && JSON.stringify(savedOps.get(op.name)) !== JSON.stringify(op),
  ).length
  const removedCount = savedOps.size - operations.length + newCount
  const [initialSections] = useState(sectionValues)
  const modified = (key: keyof typeof sectionValues) =>
    editing && JSON.stringify(sectionValues[key]) !== JSON.stringify(initialSections[key])
  const unsaved = useUnsaved({
    ownerTeam,
    requestHeaderMappings,
    callerContext,
    kind,
    rest,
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
  const jump = (id: 'general' | 'security' | 'tools', label: string) => (
    <button
      type="button"
      className="text-accent-700 underline"
      onClick={() => {
        if (id === 'tools') {
          go('tools')
          return
        }
        requestAnimationFrame(() => {
          const target = {
            general: identityHeading,
            tools: discoveryHeading,
            security: securityHeading,
          }[id].current
          const group = target?.closest('details')
          if (group) group.open = true
          target?.focus({ preventScroll: true })
          target?.scrollIntoView?.({ block: 'start' })
        })
      }}
    >
      {label}
    </button>
  )
  const close = () => {
    if (!busy) onClose()
  }
  // Retain an opaque identity only. Never store copies of secrets with test results.
  const testDraft = useMemo(
    () => ({
      revision: Symbol(),
      input: { url, transport, headers: replaced, tls: tlsInput, auth: authInput },
      kind,
      fallbacks,
      removed,
      newName,
      newValue,
    }),
    [url, transport, replaced, tlsInput, authInput, kind, fallbacks, removed, newName, newValue],
  )
  const [verification, setVerification] = useState<{
    result: ConnectionTestResult
    revision?: symbol
  }>()
  const outdated = !!verification?.revision && verification.revision !== testDraft.revision
  const test = outdated ? undefined : verification?.result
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

  const validation = useFormValidation()
  const addHeader = () => {
    const inputName = newName.trim()
    if (!inputName) return
    const header = existing.find((h) => h.toLowerCase() === inputName.toLowerCase()) ?? inputName
    setReplaced((r) => ({ ...r, [header]: newValue }))
    if (!existing.includes(header)) setExisting((e) => [...e, header])
    setRemoved((r) => r.filter((h) => h !== header))
    validation.clear('headers')
    setNewName('')
    setNewValue('')
  }

  const removeHeader = (header: string) => {
    setReplaced((previous) => {
      const next = { ...previous }
      delete next[header]
      return next
    })
    // Only persisted headers need a null entry in the PATCH.
    if (upstream?.headerNames?.includes(header)) setRemoved((r) => [...r, header])
    else setExisting((names) => names.filter((name) => name !== header))
  }

  const [openedAt] = useState(() => Date.now())

  const { notify } = useNotifications()
  function address(id: string) {
    showSection(id)
    requestAnimationFrame(() => {
      const panel = sections.current?.querySelector<HTMLElement>('[data-section="' + id + '"]')
      const field =
        id === 'general'
          ? !upstream && !slug
            ? 'slug'
            : 'url'
          : id === 'security'
            ? !newName
              ? 'headers'
              : 'headerValue'
            : null
      const target =
        (field
          ? panel?.querySelector<HTMLElement>('[data-validation-field="' + field + '"]')
          : null) ?? panel?.querySelector('summary')
      if (target) focusEditorField(target)
    })
  }
  const issue = (pattern: RegExp) =>
    validation.issues.some((item) => pattern.test(item.field ?? ''))
  const activeSection = editing ? section : 'all'
  const visible = (id: string) => activeSection === 'all' || activeSection === id
  const tabs = [
    {
      id: 'general',
      label: 'General',
      modified: modified('identity'),
      error: issue(/^(name|slug|url|fallbackUrls)/),
    },
    ...(kind === 'local'
      ? []
      : [
          {
            id: 'security',
            label: 'Authentication & TLS',
            modified: modified('security'),
            error: !!(newName || newValue) || issue(/^(auth|headers|tls|rest.auth)/),
          },
          {
            id: 'context',
            label: 'Metadata',
            modified: modified('context'),
            error: issue(/^(callerContext|requestHeaderMappings)/),
          },
        ]),
    {
      id: 'tools',
      modified: kind === 'local' ? modified('local') : kind === 'rest' && modified('operations'),
      error: issue(/^(rest.operations|local)/),
      label:
        kind === 'rest'
          ? 'Operations (' + operations.length + ')'
          : kind === 'local'
            ? 'Local tools'
            : 'Discovery',
    },
    { id: 'all', label: 'All sections' },
  ]
  const summary = [
    modified('identity') && 'General settings',
    kind !== 'local' && modified('security') && 'Security settings',
    kind !== 'local' && modified('context') && 'Metadata',
    kind === 'local' && modified('local') && 'Local tools',
    kind === 'rest' && newCount > 0 && newCount + ' added',
    kind === 'rest' && changedCount > 0 && changedCount + ' modified',
    kind === 'rest' && removedCount > 0 && removedCount + ' removed',
    session?.dirty && 'Additional policies',
  ]
    .filter(Boolean)
    .join(' · ')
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
      ) {
        setSection('all')
        return
      }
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
                        tls: tlsInput,
                        ...(kind === 'rest' ? { kind, rest } : { kind, auth: authInput }),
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
                  tls: tlsInput,
                  ...(kind === 'rest' ? { kind, rest } : { kind, auth: authInput }),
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
        setSection('all')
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
        setVerification(undefined)
        const result = await api.testConnection(testDraft.input)
        setVerification({ result, revision: testDraft.revision })
      } catch (e) {
        setVerification({ result: { ok: false, error: errMsg(e) }, revision: testDraft.revision })
      }
    })

  return (
    <ConfigurationFields.Provider value={fieldAllowed}>
      <FormScope validation={validation}>
        <div className={session ? 'contents layout-stack' : 'page-layout'}>
          <ServerHeader
            slug={upstream?.slug}
            title={upstream?.name ?? 'New upstream'}
            description={upstream?.description || 'An upstream service for your virtual endpoints.'}
            version={upstream?.version}
            enabled={!!(upstream || access.can('activation.update')) && enabled}
            editing={editing}
            canEdit={!!canEdit}
            onEdit={() => {
              setEditing(true)
              setSection(active === 'tools' ? 'tools' : 'all')
            }}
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
              attention={
                newName || newValue
                  ? {
                      message: 'Add or clear the pending header before saving.',
                      go: () => address('security'),
                    }
                  : (!url && kind !== 'local') || (!upstream && !slug)
                    ? {
                        message:
                          !upstream && !slug
                            ? kind === 'local' || url
                              ? 'Enter an identifier'
                              : 'Enter an identifier and connection URL'
                            : 'Enter a connection URL',
                        go: () => address('general'),
                      }
                    : undefined
              }
              detail={
                session?.blocked
                  ? 'Check invocation security, audit masking and REST target quota settings for errors.'
                  : summary
                    ? 'Pending · ' + summary
                    : kind === 'rest'
                      ? operations.length +
                        ' operations · ' +
                        operations.filter((o) => o.enabled).length +
                        ' enabled'
                      : 'Stored secrets are kept unless explicitly replaced.'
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
          <FormErrors
            validation={validation}
            onNavigate={(field) => revealEditorError(validation.root.current, field, showSection)}
          />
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
          {editing && !editable && (
            <p className="text-sm text-amber-800">
              Editing requires permission for this upstream. Check your team and role assignments.
            </p>
          )}
          {editing && editable && !access.can('connection.update') && (
            <p className="text-sm text-amber-800">
              Your role cannot change the connection or tool definitions.
            </p>
          )}
          {editing && ownerTeam && (
            <p className="text-xs text-ink-muted">
              Other teams may need approval from {ownerTeam} to use these tools.
            </p>
          )}
          <Sections
            editing={editing}
            responsive
            label="Upstream editor"
            tabs={tabs}
            active={activeSection}
            select={showSection}
          >
            <div className="layout-stack" ref={sections}>
              <div className={editing || active === 'configuration' ? 'layout-stack' : 'hidden'}>
                <div
                  data-section="general"
                  className={visible('general') ? 'layout-stack' : 'hidden'}
                >
                  {!editing && kind !== 'local' && (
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
                        detail={jump('general', 'Saved endpoint transport')}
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
                          'security',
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
                                go('tools')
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
                            jump('tools', 'View discovered tools')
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
                            <div
                              className={clsx(!upstream && 'grid items-start gap-4 sm:grid-cols-2')}
                            >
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
                                onChange={(e) => changeType(e.target.value)}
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
                                    kind === 'rest'
                                      ? 'https://api.example.com/v1'
                                      : 'https://host/mcp'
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
                                            setVerification(undefined)
                                            const result = await api.testStoredConnection(
                                              upstream.slug,
                                            )
                                            setVerification({ result })
                                          } catch (e) {
                                            setVerification({
                                              result: { ok: false, error: errMsg(e) },
                                            })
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
                                        !editable ||
                                        busy ||
                                        !url ||
                                        !access.can('connection.update')
                                      }
                                      onClick={runTest}
                                    >
                                      Test edited connection
                                    </Button>
                                    <p className="mt-2 text-xs leading-relaxed text-ink-muted">
                                      The edited test only uses headers entered here; stored header
                                      values cannot be read back.
                                    </p>
                                  </div>
                                )}
                                {!canEdit && (
                                  <p className="text-xs text-ink-muted">
                                    Connection tests require editor access.
                                  </p>
                                )}
                                {busy && (
                                  <p className="text-xs text-ink-muted">
                                    An operation is in progress…
                                  </p>
                                )}
                                {outdated && (
                                  <p className="text-sm text-amber-800" role="status">
                                    Configuration changed. Test the edited connection again.
                                  </p>
                                )}
                                {!verification && !busy && (
                                  <p className="text-xs text-ink-muted">
                                    Not tested in this session
                                  </p>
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
                                      <strong>
                                        {verification?.revision
                                          ? 'Draft settings · '
                                          : 'Saved settings · '}
                                      </strong>
                                      {test.ok
                                        ? `Connected${test.toolCount != null ? ` · ${test.toolCount} tool${test.toolCount === 1 ? '' : 's'}` : ''}`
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
                                    <EmptyState
                                      title="No node health observations available."
                                      compact
                                    />
                                  )}
                                </div>
                              </ServerPanel>
                            )}
                          </div>
                        )}
                      </div>
                    </div>
                  </ConfigurationGroup>
                </div>
                {kind !== 'local' && (
                  <>
                    <div
                      data-section="security"
                      className={visible('security') ? 'layout-stack' : 'hidden'}
                    >
                      <ConfigurationGroup
                        title="Authentication, TLS & headers"
                        summaryRef={securityHeading}
                        modified={modified('security')}
                        key={String(editing)}
                        description={`${kind === 'rest' ? rest.auth.type : authType === 'none' ? 'No OAuth' : 'OAuth enabled'} · ${existing.filter((h) => !removed.includes(h)).length} headers${caPem ? ' · Custom CA' : ''}${clientCert ? ' · Client certificate' : ''}`}
                      >
                        <div className="layout-stack mt-4">
                          {kind === 'rest' && (
                            <div className="grid items-start layout-grid xl:grid-cols-2">
                              <RESTConnectionSettings
                                value={rest}
                                onChange={
                                  editable && !busy && access.can('connection.update')
                                    ? setRest
                                    : undefined
                                }
                              />
                            </div>
                          )}
                          <div>
                            <h2 className="section-title">Security & credentials</h2>
                            <p className="section-description mt-1 text-sm text-ink-muted">
                              Transport trust, upstream authentication and write-only secrets.
                            </p>
                          </div>
                          <div
                            className={clsx(
                              'grid items-start layout-grid',
                              kind === 'mcp' && 'xl:grid-cols-2',
                            )}
                          >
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
                                      Uses system trust. No custom CA, server name or client
                                      certificate is configured.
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
                                              <li
                                                key={i}
                                                className="truncate"
                                                data-tooltip={c.subject}
                                              >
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
                                        Certificate verification can't be disabled. Using the
                                        self-signed server certificate as the CA is fine.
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
                                            The gateway fetches and caches access tokens from the
                                            token endpoint and automatically retries once on 401.
                                            Cannot be combined with a static Authorization header.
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
                            footer="Header values are write-only. Changes take effect when the configuration is applied."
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
                                              {replaced[h] !== undefined
                                                ? '(new value)'
                                                : '••••••••'}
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
                                            onClick={() => removeHeader(h)}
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
                                          onChange={(e) => {
                                            setNewValue(e.target.value)
                                            if (!newName && !e.target.value)
                                              validation.clear('headers')
                                          }}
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
                    </div>
                    <div
                      data-section="context"
                      className={visible('context') ? 'layout-stack' : 'hidden'}
                    >
                      <ConfigurationGroup
                        title="Metadata & header mappings"
                        description={`${requestHeaderMappings.length} HTTP header mappings · Metadata forwarding ${callerContext.enabled ? 'enabled' : 'disabled'}`}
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
                    </div>
                  </>
                )}
              </div>
              <div
                data-section="tools"
                className={
                  visible('tools') && (editing || active === 'tools') ? 'layout-stack' : 'hidden'
                }
              >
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
                    defaultOpen={!editing || !upstream || section === 'tools'}
                  >
                    <RESTUpstreamEditor
                      connectionChanged={
                        !!upstream &&
                        editing &&
                        (url !== upstream.url || modified('security') || modified('context'))
                      }
                      key={rest.mock ? 'mock' : 'rest'}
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
                                  notify({
                                    title: 'REST tools refreshed',
                                    description: upstream.name,
                                  })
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
                    description="The new header value stays in this draft until the configuration is applied."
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
                        {mode
                          ? 'Get the connection settings approved'
                          : 'Save the connection settings'}
                        , test stored credentials, then discover capabilities on the saved upstream.
                      </p>
                      <p>
                        Capability selections and aliases are configured separately in a virtual
                        server.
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
                                  notify({
                                    title: 'Discovery refreshed',
                                    description: upstream.name,
                                  })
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
          </Sections>
        </div>
      </FormScope>
    </ConfigurationFields.Provider>
  )
}
