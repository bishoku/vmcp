import assert from 'node:assert/strict'
import { performance } from 'node:perf_hooks'
import { Client, StreamableHTTPClientTransport } from '@modelcontextprotocol/client'
import { Client as Legacy } from '@modelcontextprotocol/sdk/client/index.js'
import { StreamableHTTPClientTransport as LegacyHTTP } from '@modelcontextprotocol/sdk/client/streamableHttp.js'

const [url, revision, endpoint] = process.argv.slice(2)
const modern = revision === 'modern'
const C = modern ? Client : Legacy
const T = modern ? StreamableHTTPClientTransport : LegacyHTTP
const transport = new T(new URL(url), {
  requestInit: { headers: { Authorization: 'Bearer runtime-key' } },
})
const client = new C(
  { name: 'matrix', version: '1' },
  modern ? { versionNegotiation: { mode: { pin: '2026-07-28' } } } : {},
)
try {
  await client.connect(transport)
  const list = await client.listTools()
  const omni = endpoint === 'omni'
  assert.ok(list.tools.some((t) => t.name === (omni ? 'invoke_tool' : 'tables')))
  if (omni) {
    const discovery = await client.callTool({
      name: 'discover_tools',
      arguments: { query: 'tables' },
    })
    assert.ok(discovery.structuredContent.tools.some((t) => t.tool_ref === 'support/tables'))
    const schema = await client.callTool({
      name: 'get_tool_schema',
      arguments: { tool_ref: 'support/tables' },
    })
    assert.ok(schema.structuredContent.schema_version)
  }
  const times = []
  for (let i = 0; i < 21; i++) {
    const start = performance.now()
    const result = await client.callTool(
      omni
        ? { name: 'invoke_tool', arguments: { tool_ref: 'support/tables', arguments: {} } }
        : { name: 'tables', arguments: {} },
    )
    times.push(performance.now() - start)
    assert.equal(result.content[0].text, 'list_tables')
  }
  const burst = await Promise.all(
    Array.from({ length: 4 }, () =>
      client.callTool(
        omni
          ? {
              name: 'invoke_tool',
              arguments: { tool_ref: 'support/tables', arguments: { burst: true } },
            }
          : { name: 'tables', arguments: { burst: true } },
      ),
    ),
  )
  assert.ok(burst.every((r) => r.content[0].text === 'list_tables'))
  const mixed = await client.callTool(
    omni
      ? {
          name: 'invoke_tool',
          arguments: { tool_ref: 'support/github__create_issue', arguments: {} },
        }
      : { name: 'github__create_issue', arguments: {} },
  )
  assert.equal(mixed.content[0].text, 'gh:create_issue')
  if (!omni) {
    const localURI = 'vmcp://guidance/resource/guide'
    const remoteURI = 'vmcp://postgres/alias/guide'
    const { resources } = await client.listResources()
    assert.deepEqual(resources.map((r) => r.uri).sort(), [localURI, remoteURI])
    assert.equal((await client.readResource({ uri: localURI })).contents[0].text, 'local guide')
    const remote = await client.readResource({ uri: remoteURI })
    assert.equal(remote.contents[0].uri, remoteURI)
    assert.equal(remote.contents[0].text, 'remote guide')
    const { prompts } = await client.listPrompts()
    assert.deepEqual(prompts.map((p) => p.name).sort(), ['review', 'vmcp_local__hello'])
    const greeting = await client.getPrompt({
      name: 'vmcp_local__hello',
      arguments: { who: 'Ada' },
    })
    assert.equal(greeting.messages[0].content.text, 'Hello Ada')
    const review = await client.getPrompt({ name: 'review' })
    assert.equal(review.messages[0].content.text, 'remote review')
  }
  const [cold, ...warm] = times
  warm.sort((a, b) => a - b)
  console.log(JSON.stringify({ firstMs: cold, warmP95Ms: warm[18], samples: warm.length }))
} finally {
  await client.close()
}
