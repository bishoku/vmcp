import { useRef, useState } from 'react'
import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react'
import type { Guidance, GuidanceMessage, GuidancePrompt, ToolSelection } from './api'
import Button from './Button'
import { FormField } from './FormField'
import Select from './Select'
import TextField from './GuidanceTextField'

export default function PromptMessages({
  prompt,
  field,
  tools,
  guidance,
  setRefs,
  total,
  readOnly,
  onChange,
}: {
  prompt: GuidancePrompt
  field: string
  tools: ToolSelection[]
  guidance: Guidance
  setRefs: (refs: Guidance['toolReferences']) => void
  total: number
  readOnly: boolean
  onChange: (messages: GuidanceMessage[]) => void
}) {
  const { messages } = prompt
  const simple = messages.length === 1 && messages[0].role === 'user'
  // Keep focus and tool searches attached to the same message when moving it.
  const [ids, setIds] = useState(() => messages.map((_, i) => i))
  const next = useRef(ids.length)
  const section = useRef<HTMLElement>(null)
  const focus = (i: number) =>
    requestAnimationFrame(() => section.current?.querySelectorAll('textarea')[i]?.focus())
  const update = (index: number, change: Partial<GuidanceMessage>) =>
    onChange(messages.map((m, i) => (i === index ? { ...m, ...change } : m)))
  const move = (index: number, step: number) => {
    const reorder = <T,>(rows: T[]) => {
      const copy = rows.slice()
      copy.splice(index, 1)
      copy.splice(index + step, 0, rows[index])
      return copy
    }
    setIds(reorder(ids))
    onChange(reorder(messages))
    focus(index + step)
  }
  const add = () => {
    if (simple) {
      setIds([next.current++, next.current++, ...ids])
      onChange([{ role: 'user', text: '' }, { role: 'assistant', text: '' }, ...messages])
      focus(0)
    } else {
      setIds([...ids, next.current++])
      onChange([...messages, { role: 'user', text: '' }])
      focus(messages.length)
    }
  }
  return (
    <section ref={section} className="surface-card panel-body min-w-0 space-y-4">
      {!simple && (
        <div className="space-y-1">
          <h3 className="section-title">Conversation</h3>
          <p className="supporting-copy text-ink-muted">
            All messages are sent together. Use User for a request and Assistant for a sample reply
            you write.
          </p>
        </div>
      )}
      {messages.map((message, index) => (
        <div key={ids[index]} className={simple ? '' : 'space-y-3 border-t border-line pt-4'}>
          {!simple && (
            <div className="flex flex-wrap items-end justify-between gap-3">
              <FormField
                name={field + '.messages.' + index + '.role'}
                label={'Message ' + (index + 1) + ' role'}
                className="min-w-32 flex-1 sm:max-w-52"
              >
                <Select
                  disabled={readOnly}
                  value={message.role}
                  onChange={(e) =>
                    update(index, { role: e.target.value as GuidanceMessage['role'] })
                  }
                >
                  <option value="user">User</option>
                  <option value="assistant">Assistant</option>
                </Select>
              </FormField>
              {!readOnly && messages.length > 1 && (
                <div
                  role="group"
                  aria-label={'Message ' + (index + 1) + ' actions'}
                  className="flex shrink-0 items-center gap-2"
                >
                  <Button
                    iconOnly
                    title="Move up"
                    aria-label="Move up"
                    disabled={index === 0}
                    onClick={() => move(index, -1)}
                  >
                    <ArrowUp className="icon-control" aria-hidden />
                  </Button>
                  <Button
                    iconOnly
                    title="Move down"
                    aria-label="Move down"
                    disabled={index === messages.length - 1}
                    onClick={() => move(index, 1)}
                  >
                    <ArrowDown className="icon-control" aria-hidden />
                  </Button>
                  <Button
                    iconOnly
                    variant="danger-outline"
                    title="Remove message"
                    aria-label="Remove message"
                    onClick={() => {
                      setIds(ids.filter((_, i) => i !== index))
                      onChange(messages.filter((_, i) => i !== index))
                      focus(Math.min(index, messages.length - 2))
                    }}
                  >
                    <Trash2 className="icon-control" aria-hidden />
                  </Button>
                </div>
              )}
            </div>
          )}
          <TextField
            name={field + '.messages.' + index + '.text'}
            tools={tools}
            guidance={guidance}
            setRefs={setRefs}
            resources
            args={prompt.arguments}
            label={simple ? 'Prompt message' : 'Message ' + (index + 1)}
            value={message.text}
            onChange={readOnly ? undefined : (text) => update(index, { text })}
          />
        </div>
      ))}
      {messages.at(-1)?.role === 'assistant' && (
        <p role="status" className="rounded-lg bg-amber-50 p-3 text-sm text-amber-900">
          The last message is an assistant reply. End with a user request if you want the model to
          answer.
        </p>
      )}
      <div className="flex flex-wrap items-center justify-between gap-3">
        {!readOnly && (
          <Button disabled={messages.length >= 20} onClick={add}>
            <Plus aria-hidden className="icon-inline" />
            {simple ? 'Add conversation example' : 'Add message'}
          </Button>
        )}
        <p
          role={total > 20000 ? 'alert' : undefined}
          className={'text-xs ' + (total > 20000 ? 'text-red-700' : 'text-ink-muted')}
        >
          {total.toLocaleString()} / 20,000 characters
        </p>
      </div>
      {simple && !readOnly && (
        <p className="supporting-copy text-ink-muted">
          Show the model how to respond by adding a request and a sample reply before your prompt.
        </p>
      )}
    </section>
  )
}
