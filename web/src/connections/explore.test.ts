import { expect, test } from 'vitest'
import { server, upstream, key, binding } from './fixtures'
import { relationships } from './model'
import { choices, narrow, pathBlocks } from './explore'
import { nodeId } from './flow'

const second = {
  ...server,
  slug: 'other',
  tools: [{ ...server.tools[0], upstream: 'beta' }],
  catalog: [],
}
const servers = [server, second]
const upstreams = [upstream, { ...upstream, slug: 'beta' }]
const data = { servers, upstreams, keys: [key], bindings: [binding] }
const edges = relationships(servers, upstreams, [key], [binding])

test('tool names and aliases are scoped to their parent', () => {
  const tools = choices(data, edges).filter((o) => o.group === 'Tool')
  expect(tools).toHaveLength(2)
  const scoped = narrow(data, edges, { upstream: 'alpha', tool: 'lookup' })
  expect(scoped.servers).toEqual([server])
  const blocks = pathBlocks(scoped.edges)
  expect(blocks).toHaveLength(1)
  expect(blocks[0].access).toHaveLength(2)
  expect(
    narrow(data, edges, { server: 'other', alias: 'lookup', source: nodeId('agent-key', key.slug) })
      .edges,
  ).toEqual([])
})

test('paths without a visible identity stay distinct from anonymous paths', () => {
  const orphan = narrow(data, edges, { server: 'other', alias: 'lookup' })
  expect(pathBlocks(orphan.edges)[0].access).toEqual([])
  const open = relationships([{ ...second, authRequired: false }], upstreams, [], [])
  expect(pathBlocks(open)[0].access.map((e) => e.kind)).toEqual(['anonymous'])
})

test('partial inventories do not report inaccessible configuration as deleted', () => {
  const partial = relationships(
    [{ ...server, enabled: false }],
    [],
    [{ ...key, virtualServers: ['other'] }],
    [],
    undefined,
    true,
  )
  expect(partial.map((e) => e.state)).toEqual([
    'virtual server unavailable',
    'upstream unavailable',
  ])
  expect(pathBlocks(partial)[0].route.serverDisabled).toBe(true)
})
