import { afterEach, expect, test, vi } from 'vitest'
import { api, setToken } from './api'
function stubConfigurationFetch(fetch: (...args: any[]) => any) {
  vi.stubGlobal('fetch', (url: string, options: RequestInit) =>
    url === '/api/v1/configuration-access'
      ? Promise.resolve(new Response(JSON.stringify({ authorizationRevision: 1, allowed: [true] })))
      : fetch(url, options),
  )
}
afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})
test('management pagination traverses beyond 200 and preserves cursor', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          items: Array.from({ length: 200 }, (_, i) => ({ slug: `u${i}` })),
          nextCursor: 'next cursor',
        }),
      ),
    )
    .mockResolvedValueOnce(
      new Response(JSON.stringify({ items: [{ slug: 'last' }], nextCursor: null })),
    )
  stubConfigurationFetch(fetch)
  expect(await api.listUpstreams()).toHaveLength(201)
  expect(fetch.mock.calls[1][0]).toContain('cursor=next+cursor')
})
test('repeated pagination cursors fail instead of looping', async () => {
  stubConfigurationFetch(
    vi
      .fn()
      .mockImplementation(() =>
        Promise.resolve(new Response(JSON.stringify({ items: [], nextCursor: 'same' }))),
      ),
  )
  await expect(api.listAgentKeys()).rejects.toThrow('repeated')
})
test('writes carry original version and cookie CSRF header; stale edits fail', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValue(new Response(JSON.stringify({ detail: 'conflict' }), { status: 412 }))
  stubConfigurationFetch(fetch)
  await expect(api.patchUpstream('u', { name: 'changed' }, 7)).rejects.toThrow('another session')
  expect(fetch.mock.calls[0][1].headers).toMatchObject({ 'If-Match': '"7"', 'X-VMCP-CSRF': '1' })
})
test('token authentication is explicit and stored credential test never submits credentials', async () => {
  const fetch = vi.fn().mockResolvedValue(new Response('{"ok":true}'))
  stubConfigurationFetch(fetch)
  setToken('admin-token')
  await api.testStoredConnection('upstream')
  expect(fetch.mock.calls[0][1].headers.Authorization).toBe('Bearer admin-token')
  expect(fetch.mock.calls[0][1].body).toBeUndefined()
})
test('expired sessions clear memory credentials and notify the application without retry', async () => {
  const { clearToken, getToken } = await import('./api')
  clearToken()
  setToken('secret')
  expect(localStorage.getItem('vmcp.adminToken')).toBeNull()
  const expired = vi.fn()
  window.addEventListener('vmcp:session-expired', expired)
  const fetch = vi.fn().mockResolvedValue(new Response('{}', { status: 401 }))
  stubConfigurationFetch(fetch)
  try {
    await expect(api.me()).rejects.toMatchObject({ status: 401 })
    expect(expired).toHaveBeenCalledTimes(1)
    expect(getToken()).toBe('')
    expect(fetch).toHaveBeenCalledTimes(1)
  } finally {
    window.removeEventListener('vmcp:session-expired', expired)
  }
})
test('audit requests propagate abort signals', async () => {
  const controller = new AbortController()
  const fetch = vi.fn().mockResolvedValue(new Response('{"items":[]}'))
  stubConfigurationFetch(fetch)
  await api.listAudit({ tool: 'test' }, controller.signal)
  expect(fetch.mock.calls[0][1].signal).toBe(controller.signal)
})
test('OpenAPI downloads preserve raw YAML and carry bearer credentials', async () => {
  const fetch = vi
    .fn()
    .mockResolvedValue(
      new Response('openapi: 3.1.0\n', { headers: { 'Content-Type': 'application/yaml' } }),
    )
  stubConfigurationFetch(fetch)
  setToken('spec-token')
  const blob = await api.downloadOpenAPI('yaml')
  expect(await blob.text()).toBe('openapi: 3.1.0\n')
  expect(fetch.mock.calls[0][0]).toBe('/api/v1/openapi.yaml')
  expect(fetch.mock.calls[0][1].headers.Authorization).toBe('Bearer spec-token')
})

test('local draft validation and rendering authenticate directly against the transient endpoint', async () => {
  const calls = vi.fn().mockImplementation(() => Promise.resolve(new Response('{"text":"Guide"}')))
  vi.stubGlobal('fetch', calls)
  const tool = { name: 'guide', description: 'UI guide', parameters: [], response: 'Guide' }
  try {
    setToken('local-test')
    await api.previewLocalTool(tool)
    await api.previewLocalTool(tool, {})
    expect(calls.mock.calls.map(([path]) => path)).toEqual([
      '/api/v1/local-tool-preview',
      '/api/v1/local-tool-preview',
    ])
    for (const [, options] of calls.mock.calls)
      expect(options.headers).toMatchObject({
        Authorization: 'Bearer local-test',
        'X-VMCP-CSRF': '1',
      })
  } finally {
    setToken('')
  }
})

test('plugin uploads preserve binary multipart data, authentication and browser boundaries', async () => {
  setToken('admin')
  const send = vi.fn().mockResolvedValue(new Response('{}', { status: 201 }))
  stubConfigurationFetch(send)
  const file = new File([new Uint8Array([0, 97, 115, 109])], 'tools.vmcp')
  const metadata = {
    repository: 'https://git.example/team/tools',
    scope: 'tenant' as const,
    settings: {
      pool: { retainMiB: 0, idleSeconds: 60, lifetimeSeconds: 1800, uses: 10000 },
      memoryMiB: 32,
      calls: 4,
      parallel: 2,
      timeoutMs: 1000,
      bytes: 4096,
    },
  }
  await api.uploadPlugin(file, metadata)
  const [url, init] = send.mock.calls[0]
  expect(url).toBe('/api/v1/plugins')
  expect(init.headers).toMatchObject({ Authorization: 'Bearer admin', 'X-VMCP-CSRF': '1' })
  expect(init.headers['Content-Type']).toBeUndefined()
  expect(init.body.get('metadata')).toBe(JSON.stringify(metadata))
  expect(init.body.get('package')).toBe(file)
})

test.each(['{"slug":', '{}', 'null', '{"slug":"other","version":3}', '{"slug":"alpha"}', null])(
  'a PATCH without the updated record never announces a saved server (%s)',
  async (body) => {
    const saved = vi.fn()
    window.addEventListener('vmcp:server-saved', saved)
    try {
      const fetch = vi
        .fn()
        .mockResolvedValue(new Response(body, { status: body === null ? 204 : 200 }))
      stubConfigurationFetch(fetch)
      await expect(api.patchUpstream('alpha', { name: 'Updated' }, 2)).rejects.toThrow(/confirm/i)
      expect(saved).not.toHaveBeenCalled()
      expect(fetch).toHaveBeenCalledTimes(1)
    } finally {
      window.removeEventListener('vmcp:server-saved', saved)
    }
  },
)

test('a delayed response body cannot complete a save in another session', async () => {
  const response = new Response('{}')
  const json = vi.spyOn(response, 'json').mockImplementation(async () => {
    setToken('other')
    return { slug: 'alpha', version: 3 }
  })
  stubConfigurationFetch(async () => response)
  try {
    await expect(api.patchUpstream('alpha', { name: 'Updated' }, 2)).rejects.toMatchObject({
      code: 'configuration_identity_changed',
    })
    expect(json).toHaveBeenCalledOnce()
  } finally {
    setToken('')
  }
})

test('virtual server PATCH has a deadline and does not replay an uncertain write', async () => {
  const controller = new AbortController()
  const timeout = vi.spyOn(AbortSignal, 'timeout').mockReturnValue(controller.signal)
  const fetch = vi.fn(async (_url: string, options: RequestInit) => {
    expect(options.signal).toBe(controller.signal)
    controller.abort(new DOMException('Timed out', 'TimeoutError'))
    throw controller.signal.reason
  })
  stubConfigurationFetch(fetch)
  try {
    await expect(api.patchVirtualServer('demo', { name: 'Updated' }, 7)).rejects.toThrow(/confirm/i)
    expect(timeout).toHaveBeenCalledWith(60_000)
    expect(fetch).toHaveBeenCalledTimes(1)
  } finally {
    timeout.mockRestore()
  }
})
