import { fmt } from '../format'
import { ActiveFilters } from '../SearchControls'
import DateTimeField from '../DateTimeField'
import { localDateTime, auditDateErrors } from '../date-time'
import { Checkbox } from '../SelectionControls'
import Select from '../Select'
import { useState } from 'react'
import { CopyButton } from '../ui'
import { input, btn, primary } from '../styles'
import { ChevronDown, ChevronUp, Filter, SlidersHorizontal } from 'lucide-react'
import type { AuditQuery } from '../api'
import { labels } from './audit-search'

const activities: Record<string, string> = {
  omni: 'Omni MCP',
  virtual: 'Virtual MCP calls',
  control: 'Control plane API',
  system: 'System activity',
  upstream: 'Upstream calls only',
}
export default function AuditFilters({
  filters,
  set,
  when,
  reset,
  link,
  zone,
  search,
  busy,
  permissions,
  recent,
  rolling,
  canFilterIdentities = false,
}: {
  search: () => void
  busy: boolean
  permissions: () => void
  recent: (minutes: number) => void
  rolling: number
  canFilterIdentities?: boolean
  filters: AuditQuery
  set: (key: keyof AuditQuery, value: string) => void
  when: (key: 'from' | 'to', value: string) => void
  reset: () => void
  link: string
  zone: string
}) {
  const [expanded, setExpanded] = useState(false)
  const [advanced, setAdvanced] = useState(
    !!(
      filters.method ||
      filters.traceId ||
      filters.eventId ||
      filters.conversationId ||
      filters.rootConversationId ||
      filters.turnId ||
      filters.conversationGroupId ||
      filters.operationId ||
      filters.actorId ||
      filters.requestId ||
      filters.stage
    ),
  )
  const active = Object.entries(filters).filter(([key, value]) => key !== 'cursor' && !!value)
  const textField = (key: keyof AuditQuery) => (
    <label key={key} className="block min-w-0 text-xs font-medium">
      {labels[key]}
      <input
        className={`${input} mt-1 font-normal`}
        aria-label={labels[key]}
        placeholder={labels[key]}
        value={filters[key] ?? ''}
        onChange={(e) => set(key, e.target.value.trim())}
      />
    </label>
  )
  return (
    <section aria-label="Filter events" className="surface-card p-3 space-y-2">
      <div className="flex flex-wrap items-center gap-3">
        <Filter className="icon-inline" aria-hidden="true" />
        <h2 className="text-sm font-semibold">Filter events</h2>
        <button
          className="inline-flex items-center gap-1 text-xs font-medium text-accent-700"
          aria-expanded={expanded}
          aria-controls="audit-filter-controls"
          onClick={() => {
            if (!expanded) permissions()
            setExpanded((v) => !v)
          }}
        >
          {expanded ? (
            <>
              Hide filters
              <ChevronUp aria-hidden="true" className="icon-inline" />
            </>
          ) : (
            <>
              Show filters
              <ChevronDown aria-hidden="true" className="icon-inline" />
            </>
          )}
        </button>
        <div className="ml-auto flex flex-wrap gap-2 items-center">
          <CopyButton label="Copy audit filter link" text="Copy filter link" value={link} />
          <button
            className={primary}
            disabled={busy || !!Object.keys(auditDateErrors(filters)).length}
            onClick={search}
          >
            Search
          </button>
        </div>
      </div>
      <div className="space-y-2">
        {expanded && (
          <div id="audit-filter-controls" className="space-y-3">
            <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
              <label className="block min-w-0 text-xs font-medium">
                Activity
                <Select
                  aria-label="Activity"
                  className={`${input} mt-1 font-normal`}
                  value={filters.activity ?? ''}
                  onChange={(e) => set('activity', e.target.value)}
                >
                  <option value="">All activity</option>
                  {Object.entries(activities).map(([value, label]) => (
                    <option key={value} value={value}>
                      {label}
                    </option>
                  ))}
                </Select>
              </label>
              {textField('virtualServer')}
              {textField('tool')}
              <label className="block text-xs font-medium">
                Status
                <Select
                  aria-label="Status"
                  className={`${input} mt-1 font-normal`}
                  value={filters.status ?? ''}
                  onChange={(e) => set('status', e.target.value)}
                >
                  <option value="">Any status</option>
                  {['started', 'ok', 'tool_error', 'error', 'denied'].map((status) => (
                    <option key={status} value={status}>
                      {status.replace('_', ' ')}
                    </option>
                  ))}
                </Select>
              </label>
              {textField('upstream')}
              {canFilterIdentities && textField('agentKey')}
              {(['from', 'to'] as const).map((key) => (
                <DateTimeField
                  key={key}
                  name={key}
                  label={labels[key]!}
                  value={localDateTime(filters[key])}
                  onChange={(value) => when(key, value)}
                  emptyLabel="Clear date"
                  hint={key === 'from' ? zone : 'End time is exclusive'}
                  error={auditDateErrors(filters)[key]}
                />
              ))}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-3 border-t border-line pt-2">
              <div className="flex flex-wrap items-center gap-2">
                {[5, 15, 30, 60].map((minutes) => (
                  <button
                    key={minutes}
                    className={btn}
                    disabled={busy}
                    aria-pressed={rolling === minutes}
                    onClick={() => recent(minutes)}
                  >
                    Last {minutes} minutes
                  </button>
                ))}
                <span className="text-xs text-ink-muted">Maximum range 1 hour</span>
              </div>
              <Checkbox
                variant="plain"
                label="Incomplete operations only"
                checked={filters.incomplete === 'true'}
                onChange={(e) => set('incomplete', e.target.checked ? 'true' : '')}
              />
              <button
                className={`${btn} ${advanced ? 'text-accent-700' : ''}`}
                aria-expanded={advanced}
                aria-controls="audit-correlation-filters"
                onClick={() => setAdvanced((v) => !v)}
              >
                <SlidersHorizontal aria-hidden="true" className="icon-inline" />
                Correlation filters
              </button>
            </div>
            {advanced && (
              <div
                id="audit-correlation-filters"
                className="grid gap-2 surface-inset p-3 sm:grid-cols-2 xl:grid-cols-4"
              >
                {textField('conversationId')}
                {textField('rootConversationId')}
                {textField('turnId')}
                {textField('conversationGroupId')}
                {textField('operationId')}
                {canFilterIdentities && textField('subject')}
                {canFilterIdentities && textField('actorId')}
                {textField('requestId')}
                {textField('method')}
                {textField('traceId')}
                {textField('eventId')}
                <label className="block text-xs font-medium">
                  Stage
                  <Select
                    aria-label="Stage"
                    className={`${input} mt-1 font-normal`}
                    value={filters.stage ?? ''}
                    onChange={(e) => set('stage', e.target.value)}
                  >
                    <option value="">Any stage</option>
                    {['event', 'admission', 'outcome', 'mutation'].map((stage) => (
                      <option key={stage} value={stage}>
                        {stage}
                      </option>
                    ))}
                  </Select>
                </label>
              </div>
            )}
          </div>
        )}
        {rolling > 0 && (
          <p className="text-xs text-ink-muted">
            Last {rolling} minutes · Updated when you search · {zone}
          </p>
        )}
        <ActiveFilters
          className="text-xs"
          label="Active audit filters"
          resetLabel="Clear all filters"
          items={active.map(([key, value]) => ({
            id: key,
            label: labels[key as keyof AuditQuery] ?? key,
            value:
              key === 'activity'
                ? (activities[String(value)] ?? String(value))
                : key === 'incomplete'
                  ? 'yes'
                  : (key === 'from' || key === 'to') && Number.isFinite(Date.parse(String(value)))
                    ? fmt(String(value))
                    : String(value),
            onRemove: () => set(key as keyof AuditQuery, ''),
          }))}
          onReset={reset}
        />
      </div>
    </section>
  )
}
