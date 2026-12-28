import { useEffect, useState } from 'react'
import { api, type MetadataRequirement, type ToolSelection } from '../api'

export async function lookupRequirements(tools: ToolSelection[], signal?: AbortSignal) {
  const targets = new Map<string, MetadataRequirement>()
  for (let i = 0; i < tools.length; i += 500) {
    const { items } = await api.metadataRequirements(
      tools.slice(i, i + 500).map(({ upstream, tool }) => ({ upstream, tool })),
      signal,
    )
    for (const item of items) targets.set(item.target, item)
  }
  return Array.from(targets.values())
}

export function useMetadataRequirements(tools: ToolSelection[]) {
  // Aliases, descriptions and ordering do not affect a tool's dependencies.
  const key = JSON.stringify(
    tools
      .map(({ upstream, tool }) => ({ upstream, tool }))
      .sort((a, b) => a.upstream.localeCompare(b.upstream) || a.tool.localeCompare(b.tool)),
  )
  const [attempt, setAttempt] = useState(0)
  const [result, setResult] = useState<{
    key: string
    items: MetadataRequirement[]
    failed: boolean
  }>()
  useEffect(() => {
    const controller = new AbortController()
    const timer = setTimeout(async () => {
      try {
        const items = await lookupRequirements(JSON.parse(key), controller.signal)
        if (!controller.signal.aborted) setResult({ key, items, failed: false })
      } catch {
        if (!controller.signal.aborted) setResult({ key, items: [], failed: true })
      }
    }, 150)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [key, attempt])
  return {
    discovery: result?.key === key ? result : undefined,
    retry: () => {
      setResult(undefined)
      setAttempt((n) => n + 1)
    },
  }
}
