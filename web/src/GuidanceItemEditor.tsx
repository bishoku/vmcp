import GuidanceRename from './GuidanceRename'
import { catalogExposedName } from './connections/model'
import { useState } from 'react'
import type { Guidance, GuidancePrompt, GuidanceResource, ToolSelection } from './api'
import { FormField } from './FormField'
import { Switch, Checkbox } from './SelectionControls'
import Select from './Select'
import { Modal } from './ui'
import { btn, primary, input } from './styles'
import { descriptionLength } from './description'
import { discardConfirmation, useConfirm } from './confirmation'
import { renderGuidance, previewMessages, textError } from './guidance'
import TextField from './GuidanceTextField'

type Item = { kind: 'resource' | 'prompt'; index: number; value: GuidanceResource | GuidancePrompt }
export default function GuidanceItem({
  item,
  catalog = [],
  guidance,
  tools,
  readOnly,
  onClose,
  onApply,
}: {
  item: Item
  catalog?: import('./api').CatalogSelection[]
  guidance: Guidance
  tools: ToolSelection[]
  readOnly: boolean
  onClose: () => void
  onApply: (value: GuidanceResource | GuidancePrompt, refs: Guidance['toolReferences']) => void
}) {
  const [refs, setRefs] = useState(guidance.toolReferences)
  const local = { ...guidance, toolReferences: refs }
  const [manual, setManual] = useState(!!item.value.name)
  const [value, setValue] = useState(item.value)
  const [preview, setPreview] = useState(false)
  const [args, setArgs] = useState<Record<string, string>>({})
  const confirm = useConfirm()
  const dirty =
    !readOnly &&
    (JSON.stringify(value) !== JSON.stringify(item.value) || refs !== guidance.toolReferences)
  const close = async () => {
    if (dirty && !(await confirm(discardConfirmation))) return
    onClose()
  }
  const patch = (update: Partial<GuidanceResource & GuidancePrompt>) =>
    setValue({ ...value, ...update })
  const prompt = 'messages' in value ? value : null
  const used = (name: string, index: number) =>
    !!name &&
    prompt?.arguments.findIndex((a) => a.name === name) === index &&
    prompt.messages.some((m) => m.text.includes('{{arg:' + name + '}}'))
  const missing = prompt
    ? [
        ...new Set(
          prompt.messages.flatMap((m) =>
            Array.from(m.text.matchAll(/\{\{arg:([A-Za-z][A-Za-z0-9_.-]{0,63})\}\}/g), (r) => r[1]),
          ),
        ),
      ].filter((key) => !prompt.arguments.some((a) => a.name === key))
    : []
  const field = `guidance.${prompt ? 'prompts' : 'resources'}.${Math.max(0, item.index)}`
  const total = prompt
    ? prompt.messages.reduce((n, message) => n + descriptionLength(message.text), 0)
    : descriptionLength((value as GuidanceResource).text)
  const siblings = prompt ? guidance.prompts : guidance.resources
  const nameError =
    !/^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/.test(value.name) || value.name.length > 63
      ? 'Use 1–63 lowercase letters, numbers or hyphens; start and end with a letter or number.'
      : siblings.some((other, index) => index !== item.index && other.name === value.name)
        ? 'This identifier is already used.'
        : catalog.some(
              (c) =>
                c.kind === item.kind &&
                catalogExposedName(c) ===
                  (prompt ? 'vmcp_local__' : 'vmcp://guidance/resource/') + value.name,
            )
          ? 'This identifier conflicts with a selected upstream capability.'
          : undefined
  const argumentErrors =
    prompt?.arguments.map((argument, index) => {
      if (!/^[A-Za-z][A-Za-z0-9_.-]{0,63}$/.test(argument.name))
        return 'Start with a letter; use up to 64 letters, numbers, dots, underscores or hyphens.'
      if (
        prompt.arguments.some(
          (other, otherIndex) => otherIndex !== index && other.name === argument.name,
        )
      )
        return 'Argument names must be unique.'
      if (descriptionLength(argument.description) > 1000)
        return 'Argument descriptions must be at most 1,000 characters.'
      return undefined
    }) ?? []
  const result = preview && prompt ? previewMessages(prompt, local, tools, args) : undefined
  const invalid = prompt
    ? prompt.messages.some((m) => textError(m.text, refs, prompt.arguments))
    : !!textError((value as GuidanceResource).text, refs)
  const valid =
    !invalid &&
    !nameError &&
    !argumentErrors.some(Boolean) &&
    total <= 20000 &&
    descriptionLength(value.description) <= 20000 &&
    descriptionLength(value.title) <= 120 &&
    (!prompt || prompt.messages.length > 0)
  return (
    <Modal
      hasUnsavedChanges={dirty}
      title={`${readOnly ? 'View' : item.index < 0 ? 'Add' : 'Edit'} ${item.kind}`}
      size="wide"
      onClose={() => void close()}
      description="Content is plain text or Markdown. Agent preview does not run tools or fetch resources; runtime policy and PII checks still apply."
      footer={
        <>
          <button type="button" className={btn} onClick={() => void close()}>
            {readOnly ? 'Close' : 'Cancel'}
          </button>
          {!readOnly && (
            <button
              type="button"
              className={primary}
              disabled={!valid}
              onClick={() => onApply(value, refs)}
            >
              Apply to draft
            </button>
          )}
        </>
      }
    >
      <div className="space-y-5">
        <div className="flex gap-2">
          <button
            type="button"
            className={btn}
            aria-pressed={!preview}
            onClick={() => setPreview(false)}
          >
            Definition
          </button>
          <button
            type="button"
            className={btn}
            aria-pressed={preview}
            onClick={() => setPreview(true)}
          >
            Agent preview
          </button>
        </div>
        {preview ? (
          <div className="space-y-4">
            {prompt && (
              <p className="text-xs text-ink-muted">
                Use sample values only. Avoid sensitive information.
              </p>
            )}
            {prompt?.arguments.map((argument, index) => (
              <FormField
                key={index}
                name={`preview.${argument.name}`}
                label={argument.name}
                required={argument.required}
                hint={argument.description}
              >
                <input
                  className={input}
                  value={Object.hasOwn(args, argument.name) ? args[argument.name] : ''}
                  onChange={(e) => setArgs({ ...args, [argument.name]: e.target.value })}
                />
              </FormField>
            ))}
            {result?.error && (
              <p role="alert" className="text-red-700">
                {result.error}
              </p>
            )}
            {(
              result?.messages ??
              (prompt
                ? []
                : [
                    {
                      role: 'resource',
                      text: renderGuidance((value as GuidanceResource).text, local, tools),
                    },
                  ])
            ).map((message, index) => (
              <div key={index}>
                <p className="text-xs font-semibold uppercase text-ink-muted">{message.role}</p>
                <pre className="surface-inset whitespace-pre-wrap break-words p-4 text-sm">
                  {message.text}
                </pre>
              </div>
            ))}
          </div>
        ) : (
          <>
            <div className="grid gap-4 sm:grid-cols-2">
              <FormField
                name={`${field}.name`}
                label="Identifier"
                required
                hint="Lowercase letters, numbers and hyphens; up to 63 characters."
                error={value.name ? nameError : undefined}
              >
                <input
                  className={input}
                  value={value.name}
                  readOnly={readOnly}
                  onChange={(e) => {
                    setManual(true)
                    patch({ name: e.target.value })
                  }}
                />
              </FormField>
              <FormField
                name={`${field}.title`}
                label="Title"
                error={
                  descriptionLength(value.title) > 120 ? 'Use 120 characters or fewer.' : undefined
                }
              >
                <input
                  className={input}
                  value={value.title}
                  readOnly={readOnly}
                  onChange={(e) => {
                    const title = e.target.value
                    patch({
                      title,
                      ...(!manual && item.index < 0
                        ? {
                            name: title
                              .toLowerCase()
                              .replace(/[^a-z0-9]+/g, '-')
                              .slice(0, 63)
                              .replace(/^-|-$/g, ''),
                          }
                        : {}),
                    })
                  }}
                />
              </FormField>
            </div>
            <Switch
              label="Publish this item"
              checked={value.enabled}
              disabled={readOnly}
              onChange={(e) => patch({ enabled: e.target.checked })}
            />
            <FormField
              label="Description"
              name={field + '.description'}
              error={
                descriptionLength(value.description) > 20000
                  ? 'Use up to 20,000 characters.'
                  : undefined
              }
            >
              <textarea
                className={input}
                value={value.description}
                readOnly={readOnly}
                onChange={(e) => patch({ description: e.target.value })}
              />
            </FormField>
            {item.index >= 0 && item.value.name !== value.name && (
              <p role="alert">
                Changing the identifier from {item.value.name} to {value.name} may break existing
                references.
              </p>
            )}
            {!prompt ? (
              <>
                <FormField name={`${field}.mimeType`} label="Content type">
                  <Select
                    className={input}
                    disabled={readOnly}
                    value={(value as GuidanceResource).mimeType}
                    onChange={(e) =>
                      patch({ mimeType: e.target.value as GuidanceResource['mimeType'] })
                    }
                  >
                    <option value="text/markdown">Markdown</option>
                    <option value="text/plain">Plain text</option>
                  </Select>
                </FormField>
                <p className="text-xs" role={total > 20000 ? 'alert' : undefined}>
                  {total} / 20,000 characters
                </p>
                <TextField
                  label="Resource content"
                  name={`${field}.text`}
                  value={(value as GuidanceResource).text}
                  onChange={readOnly ? undefined : (text) => patch({ text })}
                  tools={tools}
                  guidance={local}
                  setRefs={setRefs}
                />
              </>
            ) : (
              <>
                <section className="space-y-3">
                  <h3 className="section-title">Arguments</h3>
                  {prompt.arguments
                    .filter(
                      (a) =>
                        a.name &&
                        !prompt.messages.some((m) => m.text.includes('{{arg:' + a.name + '}}')),
                    )
                    .map((a, i) => (
                      <p key={i} className="text-xs text-ink-muted">
                        Unused argument: {a.name}
                      </p>
                    ))}
                  <p className="text-xs text-ink-muted">
                    Define an argument, then choose Insert argument under a message. Optional
                    arguments default to empty text.
                  </p>
                  {!readOnly &&
                    missing.map((name) => (
                      <button
                        key={name}
                        type="button"
                        className={btn}
                        disabled={prompt.arguments.length >= 20}
                        onClick={() =>
                          patch({
                            arguments: [
                              ...prompt.arguments,
                              { name, required: false, description: '' },
                            ],
                          })
                        }
                      >
                        Define argument {name}
                      </button>
                    ))}
                  {prompt.arguments.map((argument, index) => (
                    <div className="surface-inset space-y-3 p-3" key={index}>
                      <FormField
                        name={`${field}.arguments.${index}.name`}
                        label="Argument name"
                        required
                        error={argument.name ? argumentErrors[index] : undefined}
                      >
                        <input
                          className={input}
                          readOnly={readOnly || used(argument.name, index)}
                          value={argument.name}
                          onChange={(e) =>
                            patch({
                              arguments: prompt.arguments.map((other, j) =>
                                j === index ? { ...other, name: e.target.value } : other,
                              ),
                            })
                          }
                        />
                      </FormField>
                      {!readOnly && used(argument.name, index) && !argumentErrors[index] && (
                        <GuidanceRename
                          name={argument.name}
                          taken={prompt.arguments.map((a) => a.name)}
                          usage="this prompt"
                          onRename={(name) => {
                            setArgs({})
                            patch({
                              arguments: prompt.arguments.map((a, i) =>
                                i === index ? { ...a, name } : a,
                              ),
                              messages: prompt.messages.map((m) => ({
                                ...m,
                                text: m.text.replaceAll(
                                  '{{arg:' + argument.name + '}}',
                                  '{{arg:' + name + '}}',
                                ),
                              })),
                            })
                          }}
                        />
                      )}
                      <FormField
                        name={`${field}.arguments.${index}.description`}
                        label="Argument description"
                        hint="Up to 1,000 characters."
                      >
                        <input
                          className={input}
                          readOnly={readOnly}
                          value={argument.description}
                          onChange={(e) =>
                            patch({
                              arguments: prompt.arguments.map((other, j) =>
                                j === index ? { ...other, description: e.target.value } : other,
                              ),
                            })
                          }
                        />
                      </FormField>
                      <Checkbox
                        label="Required argument"
                        disabled={readOnly}
                        checked={argument.required}
                        onChange={(e) =>
                          patch({
                            arguments: prompt.arguments.map((other, j) =>
                              j === index ? { ...other, required: e.target.checked } : other,
                            ),
                          })
                        }
                      />
                      {!readOnly && (
                        <button
                          type="button"
                          className={btn}
                          onClick={() =>
                            patch({ arguments: prompt.arguments.filter((_, j) => j !== index) })
                          }
                        >
                          Remove argument
                        </button>
                      )}
                    </div>
                  ))}
                  {!readOnly && (
                    <button
                      type="button"
                      className={btn}
                      disabled={prompt.arguments.length >= 20}
                      onClick={() =>
                        patch({
                          arguments: [
                            ...prompt.arguments,
                            { name: '', description: '', required: false },
                          ],
                        })
                      }
                    >
                      Add argument
                    </button>
                  )}
                </section>
                <section className="space-y-4">
                  <h3 className="section-title">Messages</h3>
                  {prompt.messages.map((message, index) => (
                    <div className="surface-inset space-y-3 p-3" key={index}>
                      <FormField name={`${field}.messages.${index}.role`} label="Role">
                        <Select
                          className={input}
                          disabled={readOnly}
                          value={message.role}
                          onChange={(e) =>
                            patch({
                              messages: prompt.messages.map((other, j) =>
                                j === index
                                  ? { ...other, role: e.target.value as 'user' | 'assistant' }
                                  : other,
                              ),
                            })
                          }
                        >
                          <option value="user">User</option>
                          <option value="assistant">Assistant</option>
                        </Select>
                      </FormField>
                      <TextField
                        name={`${field}.messages.${index}.text`}
                        tools={tools}
                        guidance={local}
                        setRefs={setRefs}
                        resources
                        args={prompt.arguments}
                        label={`Message ${index + 1}`}
                        value={message.text}
                        onChange={
                          readOnly
                            ? undefined
                            : (text) =>
                                patch({
                                  messages: prompt.messages.map((other, j) =>
                                    j === index ? { ...other, text } : other,
                                  ),
                                })
                        }
                      />
                      {!readOnly &&
                        prompt.messages.length > 1 &&
                        [-1, 1].map((step) => (
                          <button
                            type="button"
                            className={btn}
                            key={step}
                            disabled={!prompt.messages[index + step]}
                            onClick={() => {
                              const messages = [...prompt.messages]
                              messages.splice(index, 1)
                              messages.splice(index + step, 0, message)
                              patch({ messages })
                            }}
                          >
                            Move {step < 0 ? 'up' : 'down'}
                          </button>
                        ))}
                      {!readOnly && (
                        <button
                          type="button"
                          className={btn}
                          disabled={prompt.messages.length === 1}
                          onClick={() =>
                            patch({ messages: prompt.messages.filter((_, j) => j !== index) })
                          }
                        >
                          Remove message
                        </button>
                      )}
                    </div>
                  ))}
                  {!readOnly && (
                    <button
                      type="button"
                      className={btn}
                      disabled={prompt.messages.length >= 20}
                      onClick={() =>
                        patch({ messages: [...prompt.messages, { role: 'user', text: '' }] })
                      }
                    >
                      Add message
                    </button>
                  )}
                  <p
                    role={total > 20000 ? 'alert' : undefined}
                    className={`text-xs ${total > 20000 ? 'text-red-700' : 'text-ink-muted'}`}
                  >
                    {total.toLocaleString()} / 20,000 total message characters
                  </p>
                </section>
              </>
            )}
          </>
        )}
      </div>
    </Modal>
  )
}
