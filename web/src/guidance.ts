import type { Guidance, ToolSelection } from './api'
export function normalizeGuidance(g?: Partial<Guidance> | null): Guidance {
  return {
    instructions: g?.instructions ?? '',
    resources: g?.resources ?? [],
    prompts: (g?.prompts ?? []).map((p) => ({
      ...p,
      arguments: p.arguments ?? [],
      messages: p.messages ?? [],
    })),
    toolReferences: g?.toolReferences ?? [],
  }
}
// Preview mirrors literal substitution and bounds expansion before allocating it.
export function renderGuidance(
  text: string,
  g: Guidance,
  tools: ToolSelection[],
  args: Record<string, string> = {},
) {
  return expand(text, g, tools, args, 100000) ?? '[Preview exceeds 100,000 characters]'
}
function expand(
  text: string,
  g: Guidance,
  tools: ToolSelection[],
  args: Record<string, string>,
  limit: number,
) {
  const parts: string[] = []
  let cursor = 0,
    count = 0
  const append = (value: string) => {
    count += Array.from(value).length
    if (count > limit) return false
    parts.push(value)
    return true
  }
  for (const match of text.matchAll(/\{\{(tool|arg):([a-zA-Z0-9_.-]+)\}\}/g)) {
    if (!append(text.slice(cursor, match.index))) return undefined
    const [, kind, key] = match
    let value = Object.hasOwn(args, key) ? args[key] : `[Missing argument: ${key}]`
    if (kind === 'tool') {
      const ref = g.toolReferences.find((r) => r.key === key)
      const tool = ref && tools.find((t) => t.upstream === ref.upstream && t.tool === ref.tool)
      value = tool ? tool.alias || `${tool.upstream}__${tool.tool}` : `[Unavailable tool: ${key}]`
    }
    if (!append(value)) return undefined
    cursor = match.index + match[0].length
  }
  return append(text.slice(cursor)) ? parts.join('') : undefined
}

export const toolName = (t: ToolSelection) => t.alias || t.upstream + '__' + t.tool
export function referenceFor(refs: Guidance['toolReferences'], tool: ToolSelection) {
  const existing = refs.find((r) => r.tool === tool.tool && r.upstream === tool.upstream)
  if (existing) return existing
  let n = 1
  while (refs.some((r) => r.key === 'tool' + n)) n++
  return { key: 'tool' + n, upstream: tool.upstream, tool: tool.tool }
}
export function usages(g: Guidance, key: string) {
  const token = '{{tool:' + key + '}}'
  return [
    ...(g.instructions.includes(token) ? ['Server instructions'] : []),
    ...g.resources.filter((r) => r.text.includes(token)).map((r) => 'Resource ' + r.name),
    ...g.prompts
      .filter((p) => p.messages.some((m) => m.text.includes(token)))
      .map((p) => 'Prompt ' + p.name),
  ]
}
export function textError(
  text: string,
  refs: Guidance['toolReferences'],
  args: { name: string }[] = [],
) {
  for (const [, kind, key] of text.matchAll(/\{\{(tool|arg):([a-zA-Z0-9_.-]+)\}\}/g)) {
    if (kind === 'tool' && !refs.some((r) => r.key === key)) return 'Unknown tool reference: ' + key
    if (kind === 'arg' && !args.some((a) => a.name === key)) return 'Unknown argument: ' + key
  }
}
export function guidanceError(g: Guidance, tools: ToolSelection[]) {
  for (const [i, r] of g.toolReferences.entries()) {
    if (
      !/^[A-Za-z][A-Za-z0-9_.-]{0,63}$/.test(r.key) ||
      g.toolReferences.some((a, j) => i !== j && a.key === r.key)
    )
      return 'Check reference key ' + (i + 1) + ' in Advanced.'
    if (!tools.some((t) => r.tool === t.tool && r.upstream === t.upstream))
      return (
        'Unavailable tool: ' +
        r.upstream +
        ' / ' +
        r.tool +
        '. Review ' +
        r.key +
        ' in Advanced. ' +
        usages(g, r.key).join(', ')
      )
  }
  return (
    textError(g.instructions, g.toolReferences) ||
    g.resources.map((r) => textError(r.text, g.toolReferences)).find(Boolean) ||
    g.prompts
      .flatMap((p) => p.messages.map((m) => textError(m.text, g.toolReferences, p.arguments)))
      .find(Boolean)
  )
}
export function duplicatePrompt(p: Guidance['prompts'][number], g: Guidance) {
  let n = 1,
    name = ''
  do {
    const suffix = n === 1 ? '-copy' : '-copy-' + n
    name = p.name.slice(0, 63 - suffix.length).replace(/-+$/, '') + suffix
    n++
  } while (g.prompts.some((x) => x.name === name))
  return { ...structuredClone(p), name, enabled: false }
}
export function previewMessages(
  p: Guidance['prompts'][number],
  g: Guidance,
  tools: ToolSelection[],
  samples: Record<string, string>,
) {
  const args: Record<string, string> = Object.create(null)
  for (const a of p.arguments) {
    if (a.required && !Object.hasOwn(samples, a.name))
      return { error: 'Provide a sample for ' + a.name + '.' }
    args[a.name] = Object.hasOwn(samples, a.name) ? samples[a.name] : ''
    if (new TextEncoder().encode(args[a.name]).length > 65536)
      return { error: a.name + ' exceeds 64 KiB.' }
  }
  let left = 100000
  const messages = []
  for (const m of p.messages) {
    const result = expand(m.text, g, tools, args, left)
    if (result === undefined) return { error: 'Preview exceeds 100,000 characters.' }
    left -= Array.from(result).length
    messages.push({ ...m, text: result })
  }
  return { messages }
}

export function renameReference(g: Guidance, key: string, next: string): Guidance {
  const replace = (text: string) => text.replaceAll('{{tool:' + key + '}}', '{{tool:' + next + '}}')
  return {
    ...g,
    instructions: replace(g.instructions),
    resources: g.resources.map((r) => ({ ...r, text: replace(r.text) })),
    prompts: g.prompts.map((p) => ({
      ...p,
      messages: p.messages.map((m) => ({ ...m, text: replace(m.text) })),
    })),
    toolReferences: g.toolReferences.map((r) => (r.key === key ? { ...r, key: next } : r)),
  }
}
