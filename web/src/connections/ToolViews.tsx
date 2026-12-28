import Select from '../Select'
import { fieldRules } from './rest-operation-summary'
import { useId, useState, type ReactNode } from 'react'
import { btn, input } from '../styles'
import { schemaObject } from './rest-tool-preview'
import { Check, CircleAlert, Copy, ChevronLeft, ChevronRight } from 'lucide-react'

export function ToolTabs({
  responsive,
  label,
  tabs,
  active,
  select,
  children,
}: {
  responsive?: boolean
  label: string
  tabs: { id: string; label: string; error?: boolean; modified?: boolean; complete?: boolean }[]
  active: string
  select: (id: string) => void
  children: ReactNode
}) {
  const prefix = useId()
  return (
    <>
      {responsive && (
        <Select
          className={input + ' lg:hidden'}
          aria-label={label + ' section'}
          value={active}
          onChange={(e) => select(e.target.value)}
        >
          {tabs.map((t) => (
            <option value={t.id} key={t.id}>
              {t.label}
              {t.error ? ' · Needs attention' : t.modified ? ' · Modified' : ''}
            </option>
          ))}
        </Select>
      )}
      <div
        role="tablist"
        aria-label={label}
        className={
          (responsive ? 'hidden lg:flex lg:flex-wrap lg:gap-x-4 ' : 'flex gap-5 overflow-x-auto ') +
          'min-w-0 border-b border-line px-1'
        }
      >
        {tabs.map(({ id, label, error, modified, complete }, i) => (
          <button
            type="button"
            key={id}
            role="tab"
            aria-label={label}
            aria-description={
              error ? 'Needs attention' : modified ? 'Modified' : complete ? 'Complete' : undefined
            }
            id={prefix + id}
            aria-controls={prefix}
            aria-selected={active === id}
            tabIndex={active === id ? 0 : -1}
            className={
              'inline-flex shrink-0 items-center gap-2 border-b-2 px-1 pb-3 pt-2 text-sm font-medium ' +
              (active === id
                ? 'border-accent-500 text-accent-700'
                : 'border-transparent text-ink-muted hover:text-ink')
            }
            onClick={() => select(id)}
            onKeyDown={(e) => {
              const next = (
                {
                  Home: 0,
                  End: tabs.length - 1,
                  ArrowRight: (i + 1) % tabs.length,
                  ArrowLeft: (i + tabs.length - 1) % tabs.length,
                } as Record<string, number>
              )[e.key]
              if (next === undefined) return
              e.preventDefault()
              select(tabs[next].id)
              document.getElementById(prefix + tabs[next].id)?.focus()
            }}
          >
            {label}
            {error ? (
              <CircleAlert aria-hidden className="size-4 text-red-700" />
            ) : modified ? (
              <span aria-hidden className="size-1.5 rounded-full bg-amber-600" />
            ) : complete ? (
              <Check aria-hidden className="size-4 text-emerald-700" />
            ) : null}
          </button>
        ))}
      </div>
      <div role="tabpanel" id={prefix} aria-labelledby={prefix + active} className="min-w-0">
        {children}
      </div>
    </>
  )
}

export function BrowseTools({
  position,
  total,
  move,
}: {
  position: number
  total: number
  move: (index: number) => void
}) {
  return (
    <div className="flex items-center gap-2 text-xs">
      <button
        type="button"
        className={btn}
        disabled={position <= 0}
        onClick={() => move(position - 1)}
      >
        <ChevronLeft aria-hidden className="size-4" />
        Previous
      </button>
      <span aria-live="polite">
        {position + 1} / {total}
      </span>
      <button
        type="button"
        className={btn}
        disabled={position >= total - 1}
        onClick={() => move(position + 1)}
      >
        Next
        <ChevronRight aria-hidden className="size-4" />
      </button>
    </div>
  )
}

export function CodeView({
  label,
  text,
  copy = 'Copy JSON',
}: {
  label: string
  text: string
  copy?: string
}) {
  const [expanded, setExpanded] = useState(false)
  const [notice, setNotice] = useState('')
  return (
    <div className="min-w-0 space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          className={btn}
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? 'Collapse' : 'Expand'}
        </button>
        <button
          type="button"
          className={btn}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(text)
              setNotice('Copied')
            } catch {
              setNotice('Clipboard unavailable. Select the text to copy it.')
            }
          }}
        >
          <Copy className="size-4" aria-hidden />
          {copy}
        </button>
        <span role="status" className="text-xs">
          {notice}
        </span>
      </div>
      <pre
        aria-label={label}
        className={
          'surface-inset overflow-auto whitespace-pre-wrap break-all p-3 text-xs ' +
          (expanded ? '' : 'max-h-72')
        }
      >
        {text}
      </pre>
    </div>
  )
}

function SchemaField({
  name,
  value,
  required,
  depth,
}: {
  name: string
  value: unknown
  required?: boolean
  depth: number
}) {
  const [open, setOpen] = useState(depth === 0)
  const s = schemaObject(value)
  const children = Object.entries(schemaObject(s.properties))
  const rules = fieldRules(s)
  const nested = children.length > 0 || s.items !== undefined
  const kind =
    typeof value === 'boolean'
      ? value
        ? 'Any'
        : 'Never'
      : String(
          s.type ??
            (children.length ? 'object' : s.items !== undefined ? 'array' : 'See schema JSON'),
        )
  return (
    <div className="space-y-1 border-l border-line pl-3 text-sm [overflow-wrap:anywhere]">
      <div className="flex flex-wrap items-center gap-2">
        {nested && depth < 10 ? (
          <button
            type="button"
            className="font-mono font-semibold text-accent-700"
            aria-expanded={open}
            onClick={() => setOpen(!open)}
          >
            {open ? '▾' : '▸'} {name}
          </button>
        ) : (
          <code>{name}</code>
        )}
        <span className="text-ink-muted">{kind}</span>
        {required !== undefined && (
          <span className="text-xs">{required ? 'Required' : 'Optional'}</span>
        )}
      </div>
      {typeof s.description === 'string' && <p className="whitespace-pre-wrap">{s.description}</p>}
      {Array.isArray(s.enum) && <p className="text-xs">Allowed {JSON.stringify(s.enum)}</p>}
      {rules && <p className="text-xs text-ink-muted">{rules}</p>}
      {['allOf', 'oneOf', 'anyOf', 'if', '$ref'].some((k) => k in s) && (
        <p>See schema JSON for additional rules.</p>
      )}
      {nested && depth >= 10 && <p>Open schema JSON for deeper fields.</p>}
      {open && depth < 10 && (
        <>
          {children.slice(0, 100).map(([key, item]) => (
            <SchemaField
              key={key}
              name={key}
              value={item}
              required={Array.isArray(s.required) && s.required.includes(key)}
              depth={depth + 1}
            />
          ))}
          {children.length > 100 && <p>Showing 100 fields. See schema JSON for all fields.</p>}
          {s.items !== undefined && <SchemaField name="Items" value={s.items} depth={depth + 1} />}
        </>
      )}
    </div>
  )
}

export function SchemaView({ schema, label }: { schema: unknown; label: string }) {
  const [open, setOpen] = useState(false)
  if (schema == null) return <p>No {label.toLowerCase()} provided.</p>
  return (
    <div className="layout-stack">
      <SchemaField name={label} value={schema} depth={0} />
      <details onToggle={(e) => setOpen(e.currentTarget.open)}>
        <summary className="cursor-pointer text-sm font-medium text-accent-700">
          Schema JSON
        </summary>
        {open && (
          <CodeView
            label={label + ' JSON'}
            text={JSON.stringify(schema, null, 2)}
            copy="Copy schema JSON"
          />
        )}
      </details>
    </div>
  )
}
