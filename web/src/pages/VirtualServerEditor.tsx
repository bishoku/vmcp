import { ReviewClosed } from '../changes'
import { useConfirm } from '../confirmation'
import { lookupRequirements, useMetadataRequirements } from '../connections/useMetadataRequirements'
import MetadataEditor from '../connections/UpstreamMetadata'
import {
  metadataRows,
  metadataValues,
  metadataError,
  type MetadataRow,
} from '../connections/metadata-values'
import RegexEditor from '../RegexEditor'
import {
  useConfigurationPermissions,
  useConfigurationField,
  ConfigurationFields,
  configurationPatch,
  configurationCreate,
} from '../configuration-access'
import ToolPicker from './ToolPicker'
import ServerToolAccess from '../ownership/ServerToolAccess'
import { approvalLabel } from '../ownership/grants'
import { ProjectSelect } from '../OwnershipSelect'
import ConfigurationGroup from '../connections/ConfigurationGroup'
import GuidanceEditor from '../GuidanceEditor'
import { normalizeGuidance, guidanceError, usages } from '../guidance'
import type { Guidance } from '../api'
import DescriptionOverride from '../DescriptionOverride'
import { Checkbox, Switch } from '../SelectionControls'
import Select from '../Select'
import ListPage from '../ListPage'
import { pageStart, pageSize } from '../list-page'
import { SearchField } from '../SearchControls'
import { FormField, FormScope, FormErrors, FormGroup } from '../FormField'
import {
  useFormValidation,
  requiredText,
  slugError,
  slugFromName,
  rateError,
} from '../form-validation'
import { useNotifications } from '../notifications'
import { EmptyState, LoadingState } from '../Feedback'
import { Link } from 'react-router-dom'
import { serverPath } from '../connections/model'
import type { SelectionProps } from '../connections/ManagementRoute'
import { useInitialSelection } from '../connections/useInitialSelection'
import { useSources, source, optionalSource } from '../requests'
import { StaleRecovery } from '../ui'
import { CopyButton, ErrorBox } from '../ui'
import { useDraft, useOperation } from '../interaction'
import CatalogPicker from './CatalogPicker'
import { connectionEndpoint } from '../endpoint'
import type { CatalogSelection, ClientFeatures } from '../api'
import { useEffect, useMemo, useState, useRef } from 'react'
import {
  DndContext,
  KeyboardSensor,
  PointerSensor,
  closestCenter,
  useSensor,
  useSensors,
  type DragEndEvent,
} from '@dnd-kit/core'
import {
  SortableContext,
  arrayMove,
  sortableKeyboardCoordinates,
  useSortable,
  verticalListSortingStrategy,
} from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import {
  Fingerprint,
  GripVertical,
  ChevronDown,
  Layers,
  ListChecks,
  Plus,
  ShieldCheck,
  SlidersHorizontal,
  Wrench,
  X,
} from 'lucide-react'
import clsx from 'clsx'
import {
  api,
  type PiiConfig,
  type PolicyMode,
  type ToolPolicy,
  type Tool,
  type ToolSelection,
  type Upstream,
  type VirtualServer,
} from '../api'

import { btn, input } from '../styles'

import { ServerPanel, SummaryTile } from '../connections/ServerPanels'
import EditorSaveBar from '../connections/EditorSaveBar'

const key = (s: ToolSelection) => `${s.upstream}\u0000${s.tool}`

interface Draft {
  shortNames?: string[]
  project: string
  metadata: MetadataRow[]
  guidance: Guidance
  version?: number
  isNew: boolean
  slug: string
  name: string
  description: string
  enabled: boolean
  omniEnabled: boolean
  authRequired: boolean
  pii: PiiConfig
  policy: { default: PolicyMode; tools: Record<string, PolicyMode> }
  rateLimit: string // calls per minute, '' = unlimited
  tools: ToolSelection[]
  clientFeatures: ClientFeatures
  catalog: CatalogSelection[]
}

const noPii: PiiConfig = { enabled: false, detectors: [], customRules: [], maskArguments: false }
const DETECTORS = [
  ['email', 'Email'],
  ['phone', 'Phone'],
  ['iban', 'IBAN'],
  ['credit_card', 'Credit card'],
  ['tckn', 'TC Kimlik No'],
  ['us_ssn', 'US SSN'],
]

const blank: Draft = {
  project: 'default',
  metadata: [],
  guidance: normalizeGuidance(),
  isNew: true,
  slug: '',
  name: '',
  description: '',
  enabled: true,
  omniEnabled: false,
  authRequired: true,
  pii: noPii,
  policy: { default: 'allow', tools: {} },
  rateLimit: '',
  tools: [],
  catalog: [],
  clientFeatures: { sampling: false, roots: false, elicitation: false },
}
const fromServer = (v: VirtualServer): Draft => ({
  project: v.project ?? 'default',
  metadata: metadataRows(v.upstreamMetadata),
  guidance: normalizeGuidance(v.guidance),
  isNew: false,
  version: v.version,
  slug: v.slug,
  name: v.name,
  description: v.description,
  enabled: v.enabled,
  omniEnabled: v.omniEnabled ?? false,
  authRequired: v.authRequired,
  pii: { ...noPii, ...v.pii },
  // Draft overrides use stable upstream/tool identities, never editable aliases.
  policy: {
    default: v.policy?.default ?? 'allow',
    tools: Object.fromEntries(
      v.tools.flatMap((t) => {
        const mode = v.policy?.tools?.[t.alias || `${t.upstream}__${t.tool}`]
        return mode ? [[key(t), mode]] : []
      }),
    ),
  },
  rateLimit: v.rateLimitPerMinute?.toString() ?? '',
  clientFeatures: v.clientFeatures ?? { sampling: false, roots: false, elicitation: false },
  catalog: (v.catalog ?? []).map(({ upstream, kind, name, alias, description }) => ({
    upstream,
    kind,
    name,
    alias,
    description,
  })),
  tools: v.tools.map(({ upstream, tool, alias, description }) => ({
    upstream,
    tool,
    ...(alias && { alias }),
    ...(description && { description }),
  })),
})

// Only new, automatically named selections may change while editing.
function resolveNames(d: Draft): Draft {
  const automatic = new Set(d.shortNames)
  const taken = new Set<string>()
  const counts = new Map<string, number>()
  for (const t of d.tools) {
    if (automatic.has(key(t))) counts.set(t.tool, (counts.get(t.tool) ?? 0) + 1)
    else taken.add(t.alias || t.upstream + '__' + t.tool)
  }
  // A generated prefix can itself collide with another short name.
  const pending = new Map(d.tools.filter((t) => automatic.has(key(t))).map((t) => [t.tool, t]))
  const queue = d.tools.filter(
    (t) => automatic.has(key(t)) && (taken.has(t.tool) || counts.get(t.tool)! > 1),
  )
  for (const t of queue) {
    if (!automatic.delete(key(t))) continue
    const other = pending.get(t.upstream + '__' + t.tool)
    if (other) queue.push(other)
  }
  const managed = new Set(d.shortNames)
  return {
    ...d,
    tools: d.tools.map((t) => {
      if (!managed.has(key(t))) return t
      const next = { ...t }
      if (automatic.has(key(t))) next.alias = t.tool
      else delete next.alias
      return next
    }),
  }
}

const MODES: [PolicyMode, string][] = [
  ['allow', 'Allow'],
  ['read_only', 'Read-only'],
  ['deny', 'Deny'],
]

/** Convert stable draft identities to final exposed names only at save time. */
function cleanPolicy(d: Draft): ToolPolicy {
  return {
    default: d.policy.default,
    tools: Object.fromEntries(
      d.tools.flatMap((t) => {
        const mode = d.policy.tools[key(t)]
        return mode ? [[t.alias || `${t.upstream}__${t.tool}`, mode]] : []
      }),
    ),
  }
}

export default function VirtualServerEditor({
  sourceView = 'overview',
  initialSelection,
  onSaved,
  onCancel,
}: SelectionProps & {
  sourceView?: string
  onSaved?: (slug: string) => void
  onCancel?: () => void
}) {
  const { notify, available } = useNotifications()

  const [servers, setServers] = useState<VirtualServer[]>([])
  const [upstreams, setUpstreams] = useState<Upstream[]>([])
  const [sharedTools, setSharedTools] = useState<import('../api').ToolCatalogEntry[]>([])
  const [catalog, setCatalog] = useState<Record<string, Tool[]>>({})
  const [customSlug, setCustomSlug] = useState(false)
  const [draft, setDraft, resetDraft, openDraft, dirty] = useDraft<Draft | null>(
    initialSelection ? null : blank,
    (d) => (d ? (d.isNew ? 'new' : d.slug) : null),
  )
  const discovery = useMetadataRequirements(draft?.tools ?? [])
  const requirements = discovery?.items ?? []
  const missing = requirements.flatMap(({ target, fields }) =>
    fields
      .filter(
        (f) =>
          f.required &&
          !draft?.metadata.some((row) => row.target === target && row.name === f.name && row.value),
      )
      .map((f) => target + '/' + f.name),
  )
  const creationAccess = useConfigurationPermissions('virtual_servers', '', ['create'])
  const access = useConfigurationPermissions(
    'virtual_servers',
    draft?.isNew ? '' : (draft?.slug ?? initialSelection ?? ''),
    [
      'read',
      'create',
      'update',
      'publication.update',
      'policy.update',
      'client_features.update',
      'ownership.transfer',
    ],
    { project: draft?.project ?? 'default' },
  )
  const canEdit = draft?.isNew ? creationAccess.can('create') : access.can('update')
  const fieldAllowed = (field: string) =>
    (draft?.isNew && field === 'project') === true ||
    access.can(
      field === 'project'
        ? 'ownership.transfer'
        : ['enabled', 'omniEnabled'].includes(field)
          ? 'publication.update'
          : field === 'authRequired' ||
              field === 'rateLimitPerMinute' ||
              field.startsWith('pii') ||
              field.startsWith('policy')
            ? 'policy.update'
            : field.startsWith('clientFeatures')
              ? 'client_features.update'
              : draft?.isNew
                ? 'create'
                : 'update',
    )
  const validation = useFormValidation()
  const problems = validation.issues.map((issue) => issue.message)
  const compositionHeading = useRef<HTMLHeadingElement>(null)
  const catalogHeading = useRef<HTMLDivElement>(null)
  const identityHeading = useRef<HTMLElement>(null)
  const jump = (target: HTMLElement | null) => {
    if (!target) return
    const group = target.closest('details')
    if (group) group.open = true
    target.focus({ preventScroll: true })
    target.scrollIntoView?.({ block: 'start' })
  }
  const [toolPage, setToolPage] = useState(0)
  const [toolQuery, setToolQuery] = useState('')
  const [sourceFilter, setSourceFilter] = useState('')
  const [toolFilter, setToolFilter] = useState('')
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [editingTool, setEditingTool] = useState('')
  const resetPage = () => {
    setToolPage(0)
    setEditingTool('')
  }
  const clearFilters = () => {
    resetPage()
    setToolQuery('')
    setSourceFilter('')
    setToolFilter('')
  }
  const { busy, run } = useOperation()

  const [scope, setScope] = useState('')
  const [catalogLoading, setCatalogLoading] = useState(false)
  const [catalogError, setCatalogError] = useState('')
  const selectedSources = useMemo(
    () => new Set(draft?.tools.map((t) => t.upstream)),
    [draft?.tools],
  )
  const wanted = JSON.stringify(
    upstreams
      .filter((u) => scope === 'all' || scope === u.slug || selectedSources.has(u.slug))
      .map((u) => u.slug),
  )
  useEffect(() => {
    const controller = new AbortController()
    const missing = JSON.parse(wanted) as string[]
    const timer = setTimeout(() => {
      setCatalog({})
      setCatalogLoading(missing.length > 0)
      setCatalogError('')
    }, 0)
    void Promise.allSettled(
      missing.map(async (slug) => {
        const tools = await api.listTools(slug, controller.signal)
        return [slug, tools] as const
      }),
    ).then((results) => {
      if (controller.signal.aborted) return
      clearTimeout(timer)
      setCatalog(
        Object.fromEntries(results.flatMap((r) => (r.status === 'fulfilled' ? [r.value] : []))),
      )
      setCatalogError('')
      setCatalogLoading(false)
      if (results.some((r) => r.status === 'rejected'))
        setCatalogError('Some tool catalogs could not be loaded.')
    })
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [wanted, upstreams])
  const { load, loading, readError } = useSources(() => [
    source(
      'Virtual servers',
      async (signal) => {
        const items = initialSelection
          ? [await api.getVirtualServer(initialSelection, signal)]
          : await api.listVirtualServers(signal)
        return items
      },
      setServers,
    ),
    source('Shared tools', (signal) => api.toolCatalog(signal), setSharedTools),
    {
      name: 'Upstreams',
      load: async (signal) => {
        let us: Upstream[] = []
        await optionalSource(
          'Upstreams',
          (s) => api.listUpstreams(s),
          (items) => {
            us = items
          },
          [],
        ).load(signal)
        if (signal.aborted) return
        setUpstreams(us)
        setCatalog({})
      },
    },
  ])
  useEffect(() => {
    const timer = setTimeout(() => {
      void load()
    }, 0)
    return () => clearTimeout(timer)
  }, [load])

  const exposed = (s: ToolSelection) => s.alias || `${s.upstream}__${s.tool}`
  const dupes = useMemo(() => {
    const seen = new Map<string, number>()
    draft?.tools.forEach((t) => seen.set(exposed(t), (seen.get(exposed(t)) ?? 0) + 1))
    return new Set([...seen].filter(([, n]) => n > 1).map(([k]) => k))
  }, [draft])

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  )
  const onDragEnd = (e: DragEndEvent) => {
    if (!draft || !e.over || e.active.id === e.over.id) return
    if (filtering) return
    const keys = draft.tools.map(key)
    const from = keys.indexOf(String(e.active.id))
    const to = keys.indexOf(String(e.over.id))
    if (from >= 0 && to >= 0) setDraft({ ...draft, tools: arrayMove(draft.tools, from, to) })
  }

  const setPii = (p: Partial<PiiConfig>) =>
    draft && setDraft({ ...draft, pii: { ...draft.pii, ...p } })
  const setMode = (name: string, m: PolicyMode) =>
    draft &&
    setDraft({ ...draft, policy: { ...draft.policy, tools: { ...draft.policy.tools, [name]: m } } })
  const addTools = (tools: ToolSelection[], prefix: boolean) =>
    setDraft((previous) => {
      if (!previous) return previous
      const existing = new Set(previous.tools.map(key))
      const additions = tools.filter((tool) => {
        const id = key(tool)
        if (existing.has(id)) return false
        existing.add(id)
        return true
      })
      return resolveNames({
        ...previous,
        shortNames: [...(previous.shortNames ?? []), ...(prefix ? [] : additions.map(key))],
        tools: [...previous.tools, ...additions],
      })
    })
  const patchTool = (k: string, p: Partial<ToolSelection>) =>
    draft &&
    setDraft(
      resolveNames({
        ...draft,
        shortNames: 'alias' in p ? draft.shortNames?.filter((id) => id !== k) : draft.shortNames,
        tools: draft.tools.map((t) => {
          if (key(t) !== k) return t
          const next = { ...t, ...p }
          if (!next.alias) delete next.alias
          if (!next.description) delete next.description
          return next
        }),
      }),
    )
  const confirmRemoval = useConfirm()
  const removeTool = async (k: string) => {
    if (!draft) return
    const remaining = draft.tools.filter((t) => key(t) !== k)
    const refs = draft.guidance.toolReferences.filter((r) => key(r) === k)
    if (refs.length) {
      const affected = refs.flatMap((r) => usages(draft.guidance, r.key))
      if (
        !(await confirmRemoval({
          title: 'Remove referenced tool?',
          description: affected.length
            ? 'Review these uses in Agent guidance before saving: ' + affected.join(', ')
            : 'Remove the unused reference in Advanced before saving.',
          confirmLabel: 'Remove tool',
        }))
      )
        return
    }

    let metadata = draft.metadata
    if (metadata.length) {
      const candidates = new Set(requirements.map((item) => item.target))
      const removed = draft.tools.find((t) => key(t) === k)
      if (removed) candidates.add(removed.upstream)
      const retained = new Set(remaining.map((t) => t.upstream))
      const mayHaveDependencies = (tool: ToolSelection) =>
        !upstreams.some((u) => u.slug === tool.upstream && u.kind !== 'composite_rest')
      if (remaining.length) {
        try {
          if (removed && (!discovery || discovery.failed) && mayHaveDependencies(removed)) {
            for (const item of await lookupRequirements([removed])) candidates.add(item.target)
          }
          if (remaining.some(mayHaveDependencies)) {
            for (const item of await lookupRequirements(remaining)) retained.add(item.target)
          }
        } catch {
          // Keep manual values when the remaining dependency set cannot be verified.
          candidates.clear()
        }
      }
      const lost = new Set(
        metadata
          .filter(
            (row) => !remaining.length || (candidates.has(row.target) && !retained.has(row.target)),
          )
          .map((row) => row.target),
      )
      if (lost.size) {
        if (
          !(await confirmRemoval({
            title: 'Remove tool and metadata?',
            description:
              'These targets are no longer selected. Their metadata will be removed from this draft: ' +
              [...lost].join(', '),
            confirmLabel: 'Remove tool and metadata',
          }))
        )
          return
        metadata = metadata.filter((row) => !lost.has(row.target))
      }
    }
    setDraft((current) =>
      current !== draft
        ? current
        : resolveNames({
            ...draft,
            shortNames: draft.shortNames?.filter((id) => id !== k),
            tools: remaining,
            metadata,
            policy: {
              ...draft.policy,
              tools: Object.fromEntries(
                Object.entries(draft.policy.tools).filter(([id]) => id !== k),
              ),
            },
          }),
    )
  }
  const [saved, setSaved] = useState('')
  const save = async () => {
    let submittedNew = false
    let savedSlug: string | undefined
    await run(async () => {
      if (!draft || !canEdit) return
      if (
        !validation.check({
          guidance: guidanceError(draft.guidance, draft.tools),
          upstreamMetadata:
            metadataError(draft.metadata) ??
            (draft.enabled && (!draft.isNew || access.can('publication.update')) && missing.length
              ? 'Enter required metadata for ' + missing.join(', ')
              : undefined),
          name: requiredText(draft.name, 'Name', 120),
          slug: slugError(draft.slug),
          description:
            draft.description.length > 1000 ? 'Use 1,000 characters or fewer.' : undefined,
          rateLimitPerMinute: rateError(draft.rateLimit),
          tools: dupes.size ? 'Resolve duplicate exposed tool names before saving.' : undefined,
        })
      )
        return
      try {
        const body = {
          project: draft.project,
          name: draft.name,
          description: draft.description,
          enabled: draft.enabled,
          authRequired: draft.authRequired,
          omniEnabled: draft.omniEnabled,
          pii: draft.pii,
          policy: cleanPolicy(draft),
          rateLimitPerMinute: draft.rateLimit ? Number(draft.rateLimit) : null,
          tools: draft.tools,
          catalog: draft.catalog,
          clientFeatures: draft.clientFeatures,
          upstreamMetadata: metadataValues(draft.metadata),
          guidance: draft.guidance,
        }
        const original = servers.find((server) => server.slug === draft.slug)
        if (!draft.isNew && original) {
          const baseline = {
            project: original.project ?? 'default',
            name: original.name,
            description: original.description ?? '',
            enabled: original.enabled,
            omniEnabled: original.omniEnabled ?? false,
            authRequired: original.authRequired,
            pii: fromServer(original).pii,
            policy: cleanPolicy(fromServer(original)),
            rateLimitPerMinute: original.rateLimitPerMinute ?? null,
            tools: fromServer(original).tools,
            catalog: fromServer(original).catalog,
            clientFeatures: fromServer(original).clientFeatures,
            upstreamMetadata: original.upstreamMetadata ?? {},
            guidance: normalizeGuidance(original.guidance),
          }
          await api.patchVirtualServer(
            draft.slug,
            configurationPatch(body, baseline),
            draft.version,
          )
        } else if (draft.isNew) {
          await api.createVirtualServer(
            draft.slug,
            configurationCreate(
              body,
              {
                enabled: 'publication.update',
                omniEnabled: 'publication.update',
                authRequired: 'policy.update',
                pii: 'policy.update',
                policy: 'policy.update',
                rateLimitPerMinute: 'policy.update',
                clientFeatures: 'client_features.update',
              },
              access.can,
            ),
          )
        } else await api.putVirtualServer(draft.slug, body, draft.version)
        notify({ title: 'Virtual server saved', description: draft.name })
        setSaved(`Saved ${draft.name}. Refreshing the saved configuration.`)
        resetDraft(null)
        savedSlug = draft.slug
        if (!onSaved) await load()
      } catch (e) {
        if (e instanceof ReviewClosed) {
          if (e.submitted) {
            resetDraft(null)
            savedSlug = draft.isNew ? undefined : draft.slug
            submittedNew = draft.isNew
          }
          return
        }
        validation.fail(e)
      }
    })
    if (submittedNew) onCancel?.()
    else if (savedSlug && onSaved) onSaved(savedSlug)
  }

  const selectedServer = servers.find((server) => server.slug === draft?.slug)
  const savedTools = useMemo(
    () => new Map(selectedServer?.tools.map((tool) => [key(tool), tool])),
    [selectedServer],
  )
  const discovered = useMemo(
    () =>
      new Map(
        Object.entries(catalog).flatMap(([upstream, tools]) =>
          tools.map((tool) => [key({ upstream, tool: tool.name }), tool] as const),
        ),
      ),
    [catalog],
  )
  const toolErrors = validation.issues.some((issue) => issue.field?.startsWith('tools.'))
  const filtering = !!(toolQuery.trim() || sourceFilter || toolFilter)
  const terms = toolQuery.toLowerCase().trim().split(/\s+/)
  const rows =
    draft?.tools.map((t, index) => {
      const id = key(t),
        savedTool = savedTools.get(id),
        tool = discovered.get(id)
      const approval = savedTool?.approvalStatus
      const blocked = ['required', 'pending', 'rejected', 'revoked'].includes(approval ?? '')
      const mode = draft.policy.tools[id] ?? draft.policy.default
      const upstreamDesc = tool?.description ?? savedTool?.upstreamDescription ?? ''
      const attention =
        blocked || savedTool?.orphaned || savedTool?.descriptionDrift || dupes.has(exposed(t))
      const invalid = validation.issues.some(
        (issue) =>
          issue.field?.startsWith('tools.' + index + '.') || issue.field === 'tools.' + index,
      )
      return {
        t,
        index,
        id,
        savedTool,
        tool,
        approval,
        blocked,
        mode,
        upstreamDesc,
        attention,
        invalid,
      }
    }) ?? []
  const matches = rows.filter(({ t, id, mode, attention, upstreamDesc }) => {
    if (toolErrors || id === editingTool) return true
    if (sourceFilter && sourceFilter !== t.upstream) return false
    if (
      toolFilter === 'attention'
        ? !attention
        : toolFilter === 'duplicates'
          ? !dupes.has(exposed(t))
          : toolFilter && mode !== toolFilter
    )
      return false
    if (!toolQuery.trim()) return true
    const text = [t.upstream, t.tool, exposed(t), t.description, upstreamDesc]
      .join(' ')
      .toLowerCase()
    return terms.every((term) => text.includes(term))
  })
  const start = toolErrors ? 0 : pageStart(toolPage, matches.length)
  const visible = toolErrors ? matches : matches.slice(start, start + pageSize)
  const originalServer = servers.find((v) => v.slug === draft?.slug)
  const baseline = originalServer && fromServer(originalServer)
  const changed = (...keys: (keyof Draft)[]) =>
    !!(
      dirty &&
      draft &&
      baseline &&
      keys.some((key) => JSON.stringify(draft[key]) !== JSON.stringify(baseline[key]))
    )
  const startSection = ['capabilities', 'guidance', 'protection'].includes(sourceView)
    ? sourceView
    : 'identity'
  const endpointPath =
    draft && !draft.isNew ? (servers.find((v) => v.slug === draft.slug)?.endpoint ?? '') : ''
  const endpoint = connectionEndpoint(endpointPath)

  useInitialSelection(initialSelection, servers, (item) => openDraft(fromServer(item)))

  return (
    <ConfigurationFields.Provider value={fieldAllowed}>
      <FormScope validation={validation}>
        <div className="page-layout">
          <header className="mb-6 flex flex-wrap items-start justify-between gap-4">
            <div>
              <h1 className="page-title">
                {initialSelection ? 'Edit virtual server' : 'New virtual server'}
              </h1>
              <p className="page-description mt-1 text-sm text-ink-muted">
                Compose capabilities and configure access protection.
              </p>
            </div>
            <Link
              className={btn}
              to={initialSelection ? serverPath(initialSelection, sourceView) : '/virtual-servers'}
            >
              {initialSelection ? 'View saved configuration' : 'Back to virtual servers'}
            </Link>
          </header>
          {draft && (
            <EditorSaveBar
              status={`${draft.isNew ? 'New unsaved draft' : `Editing draft of saved version ${draft.version}`}. ${dirty ? '' : 'No unsaved changes.'}`}
              dirty={dirty}
              detail={
                dupes.size
                  ? 'Resolve duplicate exposed tool names before saving.'
                  : !draft.name || !draft.slug
                    ? 'Enter a name and identifier before saving.'
                    : 'Review capability selections and access protection before saving.'
              }
              busy={busy}
              disabled={
                !canEdit ||
                (!draft.isNew && !dirty) ||
                (draft.isNew && !access.can('create')) ||
                dupes.size > 0
              }
              onSave={() => void save()}
              onCancel={() => {
                if (onCancel) onCancel()
                else setDraft(null)
              }}
            />
          )}
          <FormErrors validation={validation} />
          {draft && (
            <StaleRecovery
              message={problems.join('; ')}
              reload={async () => {
                const latest = await api.getVirtualServer(draft.slug)
                if (!latest)
                  throw new Error('This item was deleted. Return to the list and refresh.')
                resetDraft(fromServer(latest))
                validation.reset()
              }}
            />
          )}
          {readError && (
            <ErrorBox title="Saved configuration could not be loaded" onRetry={load} busy={loading}>
              {readError}
            </ErrorBox>
          )}
          {loading && <LoadingState label="Loading capability catalogs…" compact />}
          {saved && !available && (
            <p role="status" className="mt-3 text-green-700">
              {saved}
            </p>
          )}
          <div className="mt-6">
            {draft ? (
              <div className="layout-stack">
                <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
                  <SummaryTile
                    label="Selected tools"
                    value={draft.tools.length}
                    detail={
                      <button
                        type="button"
                        className="text-accent-700 underline"
                        onClick={() => {
                          jump(compositionHeading.current)
                        }}
                      >
                        Go to capability composition
                      </button>
                    }
                    icon={Wrench}
                  />
                  <SummaryTile
                    label="Resources & prompts"
                    value={draft.catalog.length}
                    detail={
                      <button
                        type="button"
                        className="text-accent-700 underline"
                        onClick={() => jump(catalogHeading.current)}
                      >
                        Resources, templates and prompt selections
                      </button>
                    }
                    icon={ListChecks}
                  />
                  <SummaryTile
                    label="Upstream servers"
                    value={
                      new Set([...draft.tools, ...draft.catalog].map((item) => item.upstream)).size
                    }
                    detail={
                      <button
                        type="button"
                        className="text-accent-700 underline"
                        onClick={() => jump(compositionHeading.current)}
                      >
                        Sources composed into this draft
                      </button>
                    }
                    icon={Layers}
                  />
                  <SummaryTile
                    label="Authentication"
                    value={draft.authRequired ? 'Required' : 'Anonymous'}
                    detail={
                      draft.isNew ? (
                        'Draft client access requirement'
                      ) : (
                        <button
                          type="button"
                          className="text-accent-700 underline"
                          onClick={() => jump(identityHeading.current)}
                        >
                          Draft client access requirement
                        </button>
                      )
                    }
                    icon={Fingerprint}
                  />
                </div>
                <fieldset
                  disabled={!canEdit || busy}
                  className="min-w-0 layout-stack border-0 p-0 m-0"
                >
                  <ConfigurationGroup
                    title="Server identity"
                    region
                    summaryRef={identityHeading}
                    defaultOpen={draft.isNew || startSection === 'identity'}
                    modified={changed(
                      'project',
                      'name',
                      'description',
                      'enabled',
                      'omniEnabled',
                      'authRequired',
                    )}
                    description={
                      draft.isNew
                        ? 'Name, stable identifier and client access settings'
                        : `${draft.name} · ${draft.enabled ? 'Enabled' : 'Disabled'} · ${draft.authRequired ? 'Authenticated' : 'Anonymous'}`
                    }
                  >
                    <div className="space-y-4">
                      <fieldset
                        disabled={!fieldAllowed('project')}
                        className="m-0 min-w-0 border-0 p-0"
                      >
                        <ProjectSelect
                          value={draft.project}
                          onChange={(project) => setDraft({ ...draft, project })}
                        />
                      </fieldset>
                      <p className="text-xs text-ink-muted">
                        Tools from another owner team require approval. Save first, then use the
                        approval actions under Exposed tools to request access.
                      </p>
                      <div className="grid grid-cols-1 sm:grid-cols-3 gap-4">
                        <FormField
                          name="name"
                          label="Name"
                          required
                          hint="Display name shown to users; up to 120 characters."
                        >
                          <input
                            className={clsx(input, 'mt-1')}
                            value={draft.name}
                            onChange={(e) => {
                              const suggest = draft.isNew && !customSlug
                              if (suggest) validation.clear('slug')
                              setDraft({
                                ...draft,
                                name: e.target.value,
                                ...(suggest && { slug: slugFromName(e.target.value) }),
                              })
                            }}
                          />
                        </FormField>
                        <FormField
                          name="slug"
                          label="Slug"
                          required
                          hint="Stable identifier used in the endpoint. It cannot be changed after creation."
                        >
                          <input
                            className={clsx(input, 'mt-1')}
                            disabled={!draft.isNew}
                            value={draft.slug}
                            onChange={(e) => {
                              setCustomSlug(e.target.value !== '')
                              setDraft({ ...draft, slug: e.target.value })
                            }}
                          />
                        </FormField>
                        <Switch
                          className="self-start"
                          label="Enabled"
                          field="enabled"
                          checked={
                            (!draft.isNew || access.can('publication.update')) && draft.enabled
                          }
                          description={
                            draft.isNew && !access.can('publication.update')
                              ? 'This server will be created disabled. Publishing requires additional permission.'
                              : undefined
                          }
                          onChange={(e) => setDraft({ ...draft, enabled: e.target.checked })}
                        />
                        <Switch
                          className="sm:col-span-3"
                          label="Publish through Omni MCP"
                          field="omniEnabled"
                          checked={draft.omniEnabled}
                          onChange={(e) => setDraft({ ...draft, omniEnabled: e.target.checked })}
                          description={
                            draft.authRequired
                              ? 'Allow authorized agents to discover and invoke this server through Omni. Existing tool approvals and runtime access still apply. The server description is used for semantic search.'
                              : 'When anonymous Omni access is enabled by the platform, anonymous clients can discover this server, read its tool schemas and invoke its tools. Existing tool approvals still apply. The server description is used for semantic search.'
                          }
                        />
                        <Switch
                          className="sm:col-span-3"
                          label="Require an agent key"
                          field="authRequired"
                          checked={draft.authRequired}
                          onChange={(e) => setDraft({ ...draft, authRequired: e.target.checked })}
                          description={
                            !draft.authRequired ? (
                              <span className="text-amber-700">
                                Anyone who can reach the data plane can call these tools.
                              </span>
                            ) : (
                              'Clients must authenticate before using this server.'
                            )
                          }
                        />
                      </div>
                      <FormField
                        name="description"
                        label="Description"
                        hint="Optional. Explain the purpose in up to 1,000 characters."
                      >
                        <input
                          className={clsx(input, 'mt-1')}
                          value={draft.description}
                          onChange={(e) => setDraft({ ...draft, description: e.target.value })}
                        />
                      </FormField>
                      {endpointPath && (
                        <div className="mt-4 flex items-center gap-2 surface-inset px-3 py-2 text-xs">
                          <code className="min-w-0 flex-1 break-all">
                            {endpoint ?? endpointPath}
                          </code>
                          <CopyButton label="Copy endpoint" value={endpoint} />
                        </div>
                      )}

                      {endpointPath && !endpoint && (
                        <p role="status" className="mt-2 text-sm text-amber-700">
                          Public gateway URL is not configured. Ask your administrator to configure
                          the public gateway URL; the path above is not a complete connection URL.
                        </p>
                      )}
                    </div>
                  </ConfigurationGroup>
                  <ConfigurationGroup
                    plain={draft.isNew}
                    title="Capability composition"
                    modified={changed('tools', 'catalog', 'policy', 'shortNames')}
                    defaultOpen={startSection === 'capabilities'}
                    description={`${draft.tools.length} tools · ${new Set([...draft.tools, ...draft.catalog].map((item) => item.upstream)).size} upstreams · ${draft.catalog.length} resources, templates and prompts`}
                  >
                    <div>
                      <h2
                        ref={compositionHeading}
                        tabIndex={-1}
                        className={
                          draft.isNew ? 'section-title scroll-mt-36' : 'sr-only scroll-mt-36'
                        }
                      >
                        Capability composition
                      </h2>
                      <p className="section-description mt-1 text-sm text-ink-muted">
                        Select tools, resources, templates and prompts from stored upstream
                        discovery.
                      </p>
                    </div>
                    <div className="grid grid-cols-1 items-start xl:grid-cols-[minmax(0,0.8fr)_minmax(0,1.2fr)] layout-grid">
                      {catalogError && (
                        <ErrorBox title="Tool discovery" onRetry={load} busy={loading}>
                          {catalogError}
                        </ErrorBox>
                      )}
                      <ToolPicker
                        onScope={setScope}
                        upstreams={upstreams}
                        catalog={catalog}
                        shared={sharedTools}
                        selected={draft.tools}
                        disabled={!canEdit || busy}
                        loading={loading || catalogLoading}
                        onAdd={(tools, prefix) => {
                          clearFilters()
                          setToolPage(Math.floor(draft.tools.length / pageSize))
                          addTools(tools, prefix)
                        }}
                      />

                      <ServerPanel
                        title={`Exposed tools (${draft.tools.length})`}
                        description="Open a tool to edit its alias, description or policy. Drag the handle or use the keyboard to reorder."
                        icon={ListChecks}
                      >
                        {!draft.isNew && selectedServer && (
                          <ServerToolAccess
                            key={draft.slug}
                            server={selectedServer}
                            canEdit={canEdit && !dirty && !loading && !readError}
                            onReload={load}
                          />
                        )}

                        <div className="space-y-3 panel-body">
                          {draft.tools.length > 0 && (
                            <>
                              <SearchField
                                label="Search exposed tools"
                                placeholder="Alias, original name, upstream or description"
                                value={toolQuery}
                                onChange={(v) => {
                                  resetPage()
                                  setToolQuery(v)
                                }}
                              />
                              <div className="grid gap-2 sm:grid-cols-2">
                                <Select
                                  aria-label="Exposed tool upstream"
                                  value={sourceFilter}
                                  onChange={(e) => {
                                    resetPage()
                                    setSourceFilter(e.target.value)
                                  }}
                                >
                                  <option value="">All upstreams</option>
                                  {[
                                    ...new Set([
                                      ...draft.tools.map((t) => t.upstream),
                                      ...(sourceFilter ? [sourceFilter] : []),
                                    ]),
                                  ]
                                    .sort()
                                    .map((slug) => (
                                      <option key={slug}>{slug}</option>
                                    ))}
                                </Select>
                                <Select
                                  aria-label="Exposed tool filter"
                                  value={toolFilter}
                                  onChange={(e) => {
                                    resetPage()
                                    setToolFilter(e.target.value)
                                  }}
                                >
                                  <option value="">All tools</option>
                                  <option value="attention">
                                    Needs attention ({rows.filter((r) => r.attention).length})
                                  </option>
                                  <option value="duplicates">Duplicate names</option>
                                  {MODES.map(([value, label]) => (
                                    <option key={value} value={value}>
                                      Policy · {label}
                                    </option>
                                  ))}
                                </Select>
                              </div>
                              {filtering && (
                                <div className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
                                  <button className={btn} onClick={clearFilters}>
                                    Clear tool filters
                                  </button>
                                  Clear filters to reorder tools.
                                </div>
                              )}
                              {dupes.size > 0 && (
                                <p role="alert" className="text-sm text-amber-700">
                                  Resolve duplicate exposed names before saving. Choose Duplicate
                                  names to find them.
                                </p>
                              )}
                              {toolErrors ? (
                                <p className="text-sm">
                                  Showing all tools to resolve validation errors.
                                </p>
                              ) : (
                                <ListPage
                                  label="exposed tools"
                                  start={start}
                                  total={rows.length}
                                  matched={matches.length}
                                  onPage={(page) => {
                                    setEditingTool('')
                                    setToolPage(page)
                                  }}
                                />
                              )}
                              {!matches.length && (
                                <EmptyState
                                  compact
                                  title="No matching exposed tools"
                                  description="Clear filters or try a different name."
                                />
                              )}
                            </>
                          )}
                          <div
                            key={start}
                            className="space-y-2 md:max-h-[min(38rem,65vh)] md:overflow-y-auto md:p-1"
                          >
                            <DndContext
                              sensors={sensors}
                              collisionDetection={closestCenter}
                              onDragEnd={onDragEnd}
                            >
                              <SortableContext
                                items={visible.map((r) => r.id)}
                                strategy={verticalListSortingStrategy}
                              >
                                {visible.map(
                                  ({
                                    t,
                                    index,
                                    id,
                                    savedTool,
                                    tool,
                                    approval,
                                    blocked,
                                    mode,
                                    upstreamDesc,
                                    invalid,
                                  }) => {
                                    const open =
                                      invalid ||
                                      (expanded[id] ?? (rows.length <= 3 || editingTool === id))
                                    return (
                                      <div key={id} className="min-w-0">
                                        {blocked && (
                                          <p className="text-sm text-amber-700">
                                            {approvalLabel(approval)}. This tool is not available to
                                            agents.{' '}
                                            <Link
                                              to={`/tool-grants?server=${encodeURIComponent(draft.slug)}`}
                                              className="underline"
                                            >
                                              View requests and decisions
                                            </Link>
                                          </p>
                                        )}
                                        {savedTool?.orphaned && (
                                          <p className="break-all text-sm text-amber-700">
                                            Missing upstream tool: {t.upstream}/{t.tool}. Remove it
                                            or restore discovery before saving.
                                          </p>
                                        )}
                                        <Row
                                          index={index}
                                          id={id}
                                          t={t}
                                          mode={mode}
                                          inherited={!(id in draft.policy.tools)}
                                          open={open}
                                          toggle={() => {
                                            if (open && editingTool === id) setEditingTool('')
                                            setExpanded((prev) => ({ ...prev, [id]: !open }))
                                          }}
                                          filtered={filtering}
                                          count={rows.length}
                                          move={(to) => {
                                            setDraft({
                                              ...draft,
                                              tools: arrayMove(draft.tools, index, to),
                                            })
                                            setToolPage(Math.floor(to / pageSize))
                                          }}
                                          readOnlyHint={tool?.annotations?.readOnlyHint === true}
                                          onMode={(m) => {
                                            setEditingTool(id)
                                            setMode(id, m)
                                          }}
                                          dup={dupes.has(exposed(t))}
                                          upstreamDesc={upstreamDesc}
                                          drift={!!savedTool?.descriptionDrift}
                                          onDescription={(d) => {
                                            setEditingTool(id)
                                            patchTool(id, { description: d })
                                          }}
                                          onAlias={(a) => {
                                            setEditingTool(id)
                                            patchTool(id, { alias: a })
                                          }}
                                          onRemove={() => removeTool(id)}
                                        />
                                      </div>
                                    )
                                  },
                                )}
                              </SortableContext>
                            </DndContext>
                          </div>
                          {draft.tools.length === 0 && (
                            <EmptyState
                              title="Add tools with the tool picker."
                              description="Only selected tools are composed into this virtual server."
                              compact
                            />
                          )}
                        </div>
                      </ServerPanel>
                    </div>

                    <div tabIndex={-1} className="scroll-mt-36" ref={catalogHeading}>
                      <CatalogPicker
                        upstreams={upstreams}
                        value={draft.catalog}
                        savedCatalog={servers.find((s) => s.slug === draft.slug)?.catalog}
                        onChange={(catalog) => setDraft({ ...draft, catalog })}
                      />
                    </div>
                  </ConfigurationGroup>
                  <ConfigurationGroup
                    title="Upstream metadata"
                    description={`${draft.metadata.length} values · ${missing.length ? missing.length + ' required fields missing' : 'REST tool calls'}`}
                    modified={changed('metadata')}
                  >
                    {discovery?.failed && (
                      <p role="alert">
                        Could not load metadata requirements. You can enter fields manually.
                      </p>
                    )}
                    <MetadataEditor
                      requirements={requirements}
                      rows={draft.metadata}
                      tools={draft.tools}
                      upstreams={upstreams}
                      onChange={(metadata) => setDraft({ ...draft, metadata })}
                    />
                  </ConfigurationGroup>
                  <ConfigurationGroup
                    title="Agent guidance"
                    defaultOpen={startSection === 'guidance'}
                    modified={changed('guidance')}
                    description={
                      guidanceError(draft.guidance, draft.tools) ??
                      `${draft.guidance.instructions ? 'Instructions configured' : 'No instructions'} · ${draft.guidance.resources.length} resources · ${draft.guidance.prompts.length} prompts`
                    }
                  >
                    <GuidanceEditor
                      value={draft.guidance}
                      tools={draft.tools}
                      catalog={draft.catalog}
                      onChange={(guidance) => setDraft({ ...draft, guidance })}
                    />
                  </ConfigurationGroup>

                  <ConfigurationGroup
                    title="Access & protection"
                    defaultOpen={startSection === 'protection'}
                    modified={
                      changed('clientFeatures', 'rateLimit', 'pii') ||
                      (dirty && baseline?.policy.default !== draft.policy.default)
                    }
                    description={`${draft.authRequired ? 'Agent key required' : 'Anonymous'} · ${draft.rateLimit ? draft.rateLimit + ' calls/min' : 'No rate limit'} · PII masking ${draft.pii.enabled ? 'on' : 'off'}`}
                  >
                    {' '}
                    <ServerPanel
                      title="Client feature permissions"
                      description="Requires client negotiation and client approval. Roots never expose gateway files."
                      icon={Fingerprint}
                    >
                      <div className="grid gap-3 panel-body sm:grid-cols-3">
                        {(['sampling', 'roots', 'elicitation'] as const).map((feature) => (
                          <Checkbox
                            key={feature}
                            label={feature}
                            field={`clientFeatures.${feature}`}
                            checked={draft.clientFeatures[feature]}
                            onChange={(e) =>
                              setDraft({
                                ...draft,
                                clientFeatures: {
                                  ...draft.clientFeatures,
                                  [feature]: e.target.checked,
                                },
                              })
                            }
                          />
                        ))}
                      </div>
                    </ServerPanel>
                    <fieldset
                      className="m-0 min-w-0 border-0 p-0"
                      disabled={!access.can('policy.update')}
                    >
                      <div className="grid items-start layout-grid xl:grid-cols-2">
                        <ServerPanel
                          title="Rate limit"
                          description="Bound tool calls across client identities"
                          icon={SlidersHorizontal}
                        >
                          <div className="panel-body">
                            <FormField
                              name="rateLimitPerMinute"
                              label="Rate limit"
                              help="Server and credential limits can both apply. Empty means this configuration does not add a rate limit."
                              hint="Optional. 1–1,000,000 calls per minute; empty means unlimited."
                            >
                              <input
                                type="number"
                                min={1}
                                placeholder="unlimited"
                                className={`${input} max-w-40`}
                                value={draft.rateLimit}
                                onChange={(e) => setDraft({ ...draft, rateLimit: e.target.value })}
                              />
                            </FormField>
                            <p className="mt-1 text-xs text-ink-muted">
                              Shared by all agents. Each agent key can have its own limit too.
                              Excess calls get HTTP 429.
                            </p>
                          </div>
                        </ServerPanel>

                        <ServerPanel
                          title="Tool policy"
                          description="Default behavior for tools without an override"
                          icon={ShieldCheck}
                        >
                          <div className="panel-body">
                            <label className="mt-2 flex flex-wrap items-center gap-3 text-sm">
                              Default for tools without a rule
                              <Select
                                className={`${input} max-w-48`}
                                value={draft.policy.default}
                                onChange={(e) =>
                                  setDraft({
                                    ...draft,
                                    policy: {
                                      ...draft.policy,
                                      default: e.target.value as PolicyMode,
                                    },
                                  })
                                }
                              >
                                {MODES.map(([v, l]) => (
                                  <option key={v} value={v}>
                                    {l}
                                  </option>
                                ))}
                              </Select>
                            </label>
                            <p className="mt-1 text-xs text-ink-muted">
                              Read-only lets through only tools classified as read-only by an
                              operator. REST operations inherit their saved classification unless
                              overridden in invocation security. Upstream hints alone do not grant
                              access.
                            </p>
                          </div>
                        </ServerPanel>
                      </div>

                      <ServerPanel
                        title="PII masking"
                        description="Mask sensitive data in tool results and optionally in upstream arguments"
                        icon={ShieldCheck}
                      >
                        <div className="panel-body">
                          <Switch
                            label="Mask sensitive data in tool results"
                            field="pii.enabled"
                            checked={draft.pii.enabled}
                            onChange={(e) => setPii({ enabled: e.target.checked })}
                          />
                          {draft.pii.enabled && (
                            <div className="mt-3 space-y-3">
                              <p className="text-xs text-ink-muted">
                                Leaving detectors unselected uses all built-in detectors.
                              </p>
                              <FormGroup name="pii.detectors" label="Built-in detectors">
                                <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                                  {DETECTORS.map(([id, label]) => (
                                    <Checkbox
                                      key={id}
                                      label={label}
                                      checked={draft.pii.detectors.includes(id)}
                                      onChange={(e) =>
                                        setPii({
                                          detectors: e.target.checked
                                            ? [...draft.pii.detectors, id]
                                            : draft.pii.detectors.filter((d) => d !== id),
                                        })
                                      }
                                    />
                                  ))}
                                </div>
                              </FormGroup>
                              <Switch
                                label="Also mask tool arguments sent upstream"
                                field="pii.maskArguments"
                                checked={draft.pii.maskArguments}
                                onChange={(e) => setPii({ maskArguments: e.target.checked })}
                              />
                              <div className="space-y-2">
                                {draft.pii.customRules.map((r, i) => (
                                  <div key={i} className="flex flex-wrap gap-2">
                                    <FormField
                                      name={`pii.customRules.${i}.name`}
                                      label={`Custom rule ${i + 1} name`}
                                      className="w-full"
                                      required
                                      hint="Short identifier for this masking rule."
                                    >
                                      <input
                                        aria-label={`Custom rule ${i + 1} name`}
                                        className={input}
                                        placeholder="Name"
                                        value={r.name}
                                        onChange={(e) =>
                                          setPii({
                                            customRules: draft.pii.customRules.map((x, j) =>
                                              j === i ? { ...x, name: e.target.value } : x,
                                            ),
                                          })
                                        }
                                      />
                                    </FormField>
                                    <FormField
                                      name={`pii.customRules.${i}.pattern`}
                                      label={`Custom rule ${i + 1} pattern`}
                                      className="w-full"
                                      required
                                      renderControl={(control) => (
                                        <div className="flex gap-2">
                                          {control}
                                          <RegexEditor
                                            kind="pii"
                                            name={r.name}
                                            pattern={r.pattern}
                                            disabled={
                                              (control.props as { disabled?: boolean }).disabled
                                            }
                                            onApply={(pattern) => {
                                              validation.clear(`pii.customRules.${i}.pattern`)
                                              setPii({
                                                customRules: draft.pii.customRules.map((x, j) =>
                                                  j === i ? { ...x, pattern } : x,
                                                ),
                                              })
                                            }}
                                          />
                                        </div>
                                      )}
                                    >
                                      <input
                                        aria-label={`Custom rule ${i + 1} pattern`}
                                        className={clsx(input, 'font-mono')}
                                        placeholder="Regex (RE2)"
                                        value={r.pattern}
                                        onChange={(e) =>
                                          setPii({
                                            customRules: draft.pii.customRules.map((x, j) =>
                                              j === i ? { ...x, pattern: e.target.value } : x,
                                            ),
                                          })
                                        }
                                      />
                                    </FormField>
                                    <button
                                      className={`${btn} action-danger-outline action-icon`}
                                      aria-label="Remove rule"
                                      onClick={() => {
                                        validation.clear('pii.customRules')
                                        setPii({
                                          customRules: draft.pii.customRules.filter(
                                            (_, j) => j !== i,
                                          ),
                                        })
                                      }}
                                    >
                                      <X
                                        aria-hidden="true"
                                        className="icon-control text-ink-muted"
                                      />
                                    </button>
                                  </div>
                                ))}
                                <button
                                  className={btn}
                                  disabled={draft.pii.customRules.length >= 20}
                                  onClick={() =>
                                    setPii({
                                      customRules: [
                                        ...draft.pii.customRules,
                                        { name: '', pattern: '' },
                                      ],
                                    })
                                  }
                                >
                                  <Plus aria-hidden="true" className="icon-control" /> Custom rule
                                </button>
                              </div>
                            </div>
                          )}
                        </div>
                      </ServerPanel>
                    </fieldset>
                  </ConfigurationGroup>
                </fieldset>
              </div>
            ) : (
              <div className="surface-card">
                {initialSelection && loading ? (
                  <LoadingState label="Loading saved configuration…" />
                ) : (
                  <EmptyState
                    title={
                      initialSelection
                        ? 'Virtual server configuration is unavailable. Return to the list or refresh this page.'
                        : 'Saved. Select a virtual server from the list.'
                    }
                    description={
                      initialSelection
                        ? 'Your current draft is not replaced by a failed read.'
                        : 'Open the saved configuration to review your changes.'
                    }
                    actions={
                      initialSelection ? (
                        <button className={btn} onClick={() => void load()}>
                          Retry
                        </button>
                      ) : undefined
                    }
                  />
                )}
              </div>
            )}
          </div>
        </div>
      </FormScope>
    </ConfigurationFields.Provider>
  )
}

function Row({
  open,
  toggle,
  filtered,
  count,
  move,
  index,
  id,
  t,
  dup,
  mode,
  inherited,
  readOnlyHint,
  upstreamDesc,
  drift,
  onDescription,
  onMode,
  onAlias,
  onRemove,
}: {
  open: boolean
  toggle: () => void
  filtered: boolean
  count: number
  move: (index: number) => void
  index: number
  id: string
  t: ToolSelection
  upstreamDesc: string
  drift: boolean
  onDescription: (d: string) => void
  dup: boolean
  mode: PolicyMode
  inherited: boolean
  readOnlyHint: boolean
  onMode: (m: PolicyMode) => void
  onAlias: (a: string) => void
  onRemove: () => void
}) {
  const policyAllowed = useConfigurationField('policy')
  const { attributes, listeners, setNodeRef, transform, transition } = useSortable({
    id,
    disabled: filtered,
  })
  return (
    <div
      ref={setNodeRef}
      style={{ transform: CSS.Transform.toString(transform), transition }}
      className={clsx('surface-inset p-4', dup ? 'border-red-300' : 'border-line')}
    >
      <div className="flex items-start gap-2">
        <button
          className={`${btn} action-icon cursor-grab touch-none`}
          disabled={filtered}
          aria-label={`Reorder ${t.upstream}/${t.tool}`}
          {...attributes}
          {...listeners}
        >
          <GripVertical aria-hidden="true" className="icon-control" />
        </button>
        <button
          type="button"
          aria-expanded={open}
          aria-label={'Configure ' + t.upstream + '/' + t.tool}
          onClick={toggle}
          className="flex flex-1 min-w-0 items-center gap-2 text-left"
        >
          <span className="min-w-0 flex-1 break-all text-sm font-semibold">
            {index + 1}. {t.alias || t.upstream + '__' + t.tool}
            <span className="block text-xs font-normal text-ink-muted">
              {t.upstream} / {t.tool} · {MODES.find(([v]) => v === mode)?.[1]}
              {inherited ? ' (default)' : ' (override)'}
              {t.description ? ' · Custom description' : ''}
            </span>
            {dup && <span className="text-xs text-red-700">Duplicate exposed name</span>}
            {drift && <span className="text-xs text-amber-700">Upstream description changed</span>}
          </span>
          <ChevronDown
            aria-hidden="true"
            className={'icon-control ' + (open ? 'rotate-180' : '')}
          />
        </button>
        <button
          className={`${btn} action-danger-outline action-icon`}
          aria-label="Remove"
          onClick={onRemove}
        >
          <X aria-hidden="true" className="icon-inline text-ink-muted" />
        </button>
      </div>
      {open && (
        <div className="mt-3 space-y-3">
          <FormField
            name={`tools.${index}.alias`}
            label="Exposed alias"
            error={dup ? 'Choose a unique exposed name. Another tool uses this name.' : undefined}
            hint="Leave empty to use the upstream slug followed by __ and the tool name."
          >
            <input
              className={`${input} mt-2`}
              aria-label={`Alias for ${t.upstream}/${t.tool}`}
              placeholder={`${t.upstream}__${t.tool}`}
              value={t.alias ?? ''}
              onChange={(e) => onAlias(e.target.value)}
            />
          </FormField>
          <DescriptionOverride
            name={`tools.${index}.description`}
            identity={`${t.upstream}/${t.tool}`}
            exposedName={t.alias || `${t.upstream}__${t.tool}`}
            value={t.description ?? ''}
            upstream={upstreamDesc}
            drift={drift}
            onChange={onDescription}
          />
          <div className="flex flex-wrap items-end gap-3">
            <label className="min-w-0 flex-1 text-xs font-medium">
              Tool policy
              <Select
                disabled={!policyAllowed}
                aria-label="Policy"
                className={clsx(input, 'mt-2', mode === 'deny' && 'border-red-300 text-red-700')}
                value={mode}
                onChange={(e) => onMode(e.target.value as PolicyMode)}
              >
                {MODES.map(([v, l]) => (
                  <option key={v} value={v}>
                    {l}
                  </option>
                ))}
              </Select>
            </label>
            <span className="pb-2 text-xs text-ink-muted">
              {inherited ? 'Uses default' : 'Override'}
            </span>
          </div>
          {mode === 'read_only' && (
            <p className="text-xs text-ink-muted">
              Uses the tool rule, then the upstream rule, then the saved REST operation
              classification.
              {readOnlyHint ? ' The upstream also advertises a read-only hint.' : ''}
            </p>
          )}
          {!filtered && count > 1 && (
            <label className="flex flex-wrap items-center gap-2 text-xs">
              Move to position
              <Select
                aria-label={'Move ' + t.upstream + '/' + t.tool + ' to position'}
                className={input + ' max-w-28'}
                value={index}
                onChange={(e) => move(Number(e.target.value))}
              >
                {Array.from({ length: count }, (_, i) => (
                  <option key={i} value={i}>
                    {i + 1}
                  </option>
                ))}
              </Select>
            </label>
          )}
        </div>
      )}
    </div>
  )
}
