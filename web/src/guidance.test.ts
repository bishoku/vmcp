import { expect, test } from 'vitest'
import {
  normalizeGuidance,
  renderGuidance,
  previewMessages,
  guidanceError,
  referenceFor,
  duplicatePrompt,
  renameReference,
} from './guidance'
test('preview follows stable tool references through alias changes without interpreting arguments', () => {
  const g = normalizeGuidance({
    toolReferences: [{ key: 'read', upstream: 'alpha', tool: 'lookup' }],
  })
  expect(
    renderGuidance(
      '{{tool:read}} {{arg:topic}}',
      g,
      [{ upstream: 'alpha', tool: 'lookup', alias: 'renamed' }],
      { topic: '{{tool:secret}}' },
    ),
  ).toBe('renamed {{tool:secret}}')
  expect(renderGuidance('{{tool:read}}', g, [])).toBe('[Unavailable tool: read]')
})
test('normalizes empty saved collections', () => {
  expect(normalizeGuidance()).toEqual({
    instructions: '',
    resources: [],
    prompts: [],
    toolReferences: [],
  })
})
test('preview bounds repeated large arguments before expanding the whole template', () => {
  expect(
    renderGuidance('{{arg:text}}'.repeat(1000), normalizeGuidance(), [], {
      text: 'x'.repeat(65536),
    }),
  ).toBe('[Preview exceeds 100,000 characters]')
})
const prompt = {
  name: 'triage',
  title: 'Triage',
  description: '',
  enabled: true,
  arguments: [{ name: 'text', required: true, description: '' }],
  messages: [
    { role: 'user' as const, text: '{{arg:text}}' },
    { role: 'assistant' as const, text: '{{arg:text}}' },
  ],
}
test('preview enforces byte and aggregate Unicode budgets and explicit empty inputs', () => {
  const preview = (samples: Record<string, string>) =>
    previewMessages(prompt, normalizeGuidance(), [], samples)
  expect(preview({}).error).toContain('text')
  expect(preview({ text: '' }).messages?.[0].text).toBe('')
  expect(preview({ text: '🙂'.repeat(16385) }).error).toContain('64 KiB')
  expect(preview({ text: 'a'.repeat(50000) }).messages).toHaveLength(2)
  expect(preview({ text: 'a'.repeat(50001) }).error).toContain('100,000')
})
test('auto references use the original identity and report dependent disabled content', () => {
  const tool = { upstream: 'a', tool: 'echo' }
  const r = referenceFor([], tool)
  expect(referenceFor([r], { ...tool, alias: 'second' })).toBe(r)
  const other = referenceFor([r], { ...tool, upstream: 'b' })
  expect(other.key).not.toEqual(r.key)
  const g = normalizeGuidance({
    toolReferences: [r],
    prompts: [
      { ...prompt, enabled: false, messages: [{ role: 'user', text: '{{tool:' + r.key + '}}' }] },
    ],
  })
  expect(guidanceError(g, [])).toContain('triage')
  expect(guidanceError(g, [tool])).toBeUndefined()
})
test('duplicates stay independent and disabled with collision-free identifiers', () => {
  const g = normalizeGuidance({ prompts: [prompt] })
  const first = duplicatePrompt(prompt, g)
  g.prompts.push(first)
  const next = duplicatePrompt(prompt, g)
  expect(next.name).toBe('triage-copy-2')
  expect(next.enabled).toBe(false)
  expect(next.messages[0]).not.toBe(prompt.messages[0])
})

test('rename only replaces exact tool tokens and preserves argument names', () => {
  const g = normalizeGuidance({
    instructions: '{{tool:text}} {{tool:text2}}',
    toolReferences: [{ key: 'text', upstream: 'a', tool: 'read' }],
    prompts: [prompt],
  })
  const next = renameReference(g, 'text', 'lookup')
  expect(next.instructions).toBe('{{tool:lookup}} {{tool:text2}}')
  expect(next.prompts[0]).toEqual(prompt)
  expect(next.toolReferences[0].key).toBe('lookup')
  expect(g.toolReferences[0].key).toBe('text')
})
