import type { UpstreamMetadata } from '../api'
export type MetadataRow = { target: string; name: string; value: string }

export function metadataRows(saved: UpstreamMetadata = {}): MetadataRow[] {
  return Object.entries(saved).flatMap(([target, fields]) =>
    Object.entries(fields).map(([name, value]) => ({ target, name, value })),
  )
}

export function metadataError(rows: MetadataRow[]) {
  const keys = new Set<string>()
  for (const { target, name } of rows) {
    if (!target || !/^[A-Za-z0-9_-]{1,128}$/.test(name))
      return 'Enter a REST upstream slug and a valid field name for each metadata value.'
    const key = JSON.stringify([target, name])
    if (keys.has(key)) return 'Use each field name only once per REST upstream.'
    keys.add(key)
  }
}

export function metadataValues(rows: MetadataRow[]): UpstreamMetadata {
  const groups = new Map<string, Map<string, string>>()
  for (const { target, name, value } of rows) {
    const group = groups.get(target) ?? new Map<string, string>()
    group.set(name, value)
    groups.set(target, group)
  }
  return Object.fromEntries(
    Array.from(groups, ([target, group]) => [target, Object.fromEntries(group)]),
  )
}
