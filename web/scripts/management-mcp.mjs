import assert from 'node:assert/strict'
import { Client, StreamableHTTPClientTransport } from '@modelcontextprotocol/client'
const client = new Client(
  { name: 'management-interop', version: '1' },
  { versionNegotiation: { mode: { pin: '2026-07-28' } } },
)
const transport = new StreamableHTTPClientTransport(new URL(process.argv[2]), {
  requestInit: { headers: { Authorization: `Bearer ${process.env.VMCP_INTEROP_KEY}` } },
})
try {
  await client.connect(transport)
  const list = await client.listTools()
  assert.deepEqual(
    list.tools.map((t) => t.name),
    ['search', 'inspect', 'diagnose'],
  )
  const result = await client.callTool({ name: 'search', arguments: { kind: 'upstream' } })
  assert.equal(result.isError, false)
  assert.ok(Array.isArray(result.structuredContent.items))
  const resources = await client.listResources()
  assert.equal(resources.resources[0].uri, 'vmcp://me/capabilities')
  const read = await client.readResource({ uri: resources.resources[0].uri })
  assert.equal(JSON.parse(read.contents[0].text).readOnly, true)
  assert.equal((await client.listPrompts()).prompts.length, 3)
} finally {
  await client.close()
}
