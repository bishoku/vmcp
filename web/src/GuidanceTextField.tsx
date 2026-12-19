import { useRef, useLayoutEffect, useState } from 'react'
import { FormField } from './FormField'
import Select from './Select'
import { input } from './styles'
import type { Guidance, ToolSelection, GuidanceArgument } from './api'
import { referenceFor, toolName, textError } from './guidance'

export default function GuidanceTextField({
  name,
  label,
  value,
  onChange,
  tools,
  guidance,
  setRefs,
  args,
  resources = false,
}: {
  name: string
  label: string
  value: string
  onChange?: (value: string) => void
  tools: ToolSelection[]
  guidance: Guidance
  setRefs: (refs: Guidance['toolReferences']) => void
  args?: GuidanceArgument[]
  resources?: boolean
}) {
  const field = useRef<HTMLTextAreaElement>(null)
  const caret = useRef<number | null>(null)
  useLayoutEffect(() => {
    if (caret.current === null) return
    field.current?.focus()
    field.current?.setSelectionRange(caret.current, caret.current)
    caret.current = null
  })
  const [search, setSearch] = useState('')
  const refs = guidance.toolReferences
  const insert = (text: string) => {
    const el = field.current
    if (!el) return
    caret.current = el.selectionStart + text.length
    onChange?.(value.slice(0, el.selectionStart) + text + value.slice(el.selectionEnd))
  }
  const available = guidance.resources.filter((r) => r.enabled)
  return (
    <div className="space-y-2 min-w-0">
      <FormField name={name} label={label} error={textError(value, refs, args)}>
        <textarea
          ref={field}
          value={value}
          readOnly={!onChange}
          onChange={(e) => onChange?.(e.target.value)}
          className={input + ' min-h-40 font-mono leading-relaxed'}
        />
      </FormField>
      {onChange && (
        <div className="flex flex-wrap gap-2">
          {tools.length > 10 && (
            <input
              aria-label="Search selected tools"
              placeholder="Search selected tools"
              className={input + ' max-w-48'}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          )}
          {!!tools.length && (
            <Select
              className={input + ' max-w-48'}
              aria-label="Insert tool"
              value=""
              onChange={(e) => {
                const r = referenceFor(refs, tools[Number(e.target.value)])
                if (!refs.includes(r)) setRefs([...refs, r])
                insert('{{tool:' + r.key + '}}')
              }}
            >
              <option value="" disabled>
                Insert tool
              </option>
              {tools.map(
                (t, i) =>
                  (tools.length <= 10 ||
                    [toolName(t), t.tool, t.upstream]
                      .join(' ')
                      .toLowerCase()
                      .includes(search.toLowerCase())) && (
                    <option
                      key={i}
                      value={i}
                      disabled={
                        refs.length >= 100 &&
                        !refs.some((r) => r.upstream === t.upstream && r.tool === t.tool)
                      }
                    >
                      {toolName(t)} · {t.upstream}/{t.tool}
                    </option>
                  ),
              )}
            </Select>
          )}
          {resources && available.length > 0 && (
            <Select
              aria-label="Insert resource"
              className={input + ' max-w-48'}
              value=""
              onChange={(e) => insert(e.target.value)}
            >
              <option value="" disabled>
                Insert resource
              </option>
              {available.map((r) => (
                <option key={r.name} value={'vmcp://guidance/resource/' + r.name}>
                  {r.title || r.name} · {r.name}
                </option>
              ))}
            </Select>
          )}
          {args && args.length > 0 && (
            <Select
              aria-label="Insert argument"
              className={input + ' max-w-48'}
              value=""
              onChange={(e) => insert('{{arg:' + e.target.value + '}}')}
            >
              <option value="" disabled>
                Insert argument
              </option>
              {args.map((a, i) => (
                <option key={i} value={a.name} disabled={!a.name}>
                  {a.name}
                </option>
              ))}
            </Select>
          )}
        </div>
      )}
    </div>
  )
}
