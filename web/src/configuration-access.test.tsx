import { afterEach, expect, test, vi } from 'vitest'
import { api, resetConfigurationIdentity, setToken } from './api'
import { configurationPatch } from './configuration-access'
afterEach(() => {
  resetConfigurationIdentity()
  vi.unstubAllGlobals()
})
test('denied configuration reads never download the target data', async () => {
  resetConfigurationIdentity()
  const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ allowed: [false] })))
  vi.stubGlobal('fetch', fetch)
  await expect(api.listAgentKeys()).rejects.toMatchObject({ code: 'configuration_access_denied' })
  expect(fetch).toHaveBeenCalledTimes(1)
  expect(fetch.mock.calls[0][0]).toBe('/api/v1/configuration-access')
  expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({
    checks: [{ method: 'GET', path: '/agent-keys?limit=200' }],
  })
})
test('a newly denied field edit never sends a PATCH', async () => {
  resetConfigurationIdentity()
  const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ allowed: [false] })))
  vi.stubGlobal('fetch', fetch)
  await expect(
    api.patchUpstream('private', { url: 'https://example.com' }, 4),
  ).rejects.toMatchObject({ status: 403 })
  expect(fetch.mock.calls.map((call) => call[1].method)).toEqual(['POST'])
})
test('allowed reads retain authentication, no-store and cancellation on preflight', async () => {
  resetConfigurationIdentity()
  setToken('reader')
  const controller = new AbortController()
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(new Response(JSON.stringify({ allowed: [true] })))
    .mockResolvedValueOnce(new Response(JSON.stringify({ items: [] })))
  vi.stubGlobal('fetch', fetch)
  expect(await api.listUpstreams(controller.signal)).toEqual([])
  expect(fetch.mock.calls[0][1]).toMatchObject({
    signal: controller.signal,
    cache: 'no-store',
    headers: { Authorization: 'Bearer reader', 'X-VMCP-CSRF': '1' },
  })
  expect(fetch.mock.calls[1][0]).toBe('/api/v1/upstreams?limit=200')
})
test('missing positive decisions fail closed', async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ allowed: [] })))
  vi.stubGlobal('fetch', fetch)
  await expect(api.deleteVirtualServer('demo', 7)).rejects.toMatchObject({ status: 403 })
  expect(fetch).toHaveBeenCalledTimes(1)
})
test('restricted unchanged fields are omitted; TLS patch excludes unchanged client identity', () => {
  const baseline = {
    name: 'Old',
    enabled: true,
    ownerTeam: 'payments',
    tls: { caPem: 'old-ca', clientCertPem: 'saved-cert' },
    auth: { type: 'none' },
  }
  expect(
    configurationPatch(
      { ...baseline, name: 'New', tls: { ...baseline.tls, caPem: 'new-ca' } },
      baseline,
    ),
  ).toEqual({ name: 'New', tls: { caPem: 'new-ca' } })
})

test('omitting unchanged client credentials does not produce an empty protected TLS patch', () => {
  expect(
    configurationPatch(
      { name: 'New', tls: { caPem: '', serverName: '' } },
      { name: 'Old', tls: { caPem: '', serverName: '', clientCertPem: '' } },
    ),
  ).toEqual({ name: 'New' })
})

test('identity changes during preflight never send the approved operation', async () => {
  resetConfigurationIdentity()
  setToken('old-identity')
  let complete!: (value: Response) => void
  const fetch = vi.fn().mockImplementation(
    () =>
      new Promise<Response>((resolve) => {
        complete = resolve
      }),
  )
  vi.stubGlobal('fetch', fetch)
  const operation = api.deleteVirtualServer('demo', 7)
  setToken('new-identity')
  complete(new Response(JSON.stringify({ allowed: [true] })))
  await expect(operation).rejects.toMatchObject({ code: 'configuration_identity_changed' })
  expect(fetch).toHaveBeenCalledTimes(1)
})

test.each([
  ['runtime_access_denied', true, 0],
  ['forbidden', true, 1],
  ['runtime_access_denied', false, 1],
] as const)(
  '403 %s on Omni=%s preserves only the independent runtime boundary',
  async (code, omni, expected) => {
    const denied = vi.fn()
    window.addEventListener('vmcp:configuration-denied', denied)
    try {
      const fetch = vi
        .fn()
        .mockResolvedValueOnce(new Response(JSON.stringify({ allowed: [true] })))
        .mockResolvedValueOnce(
          new Response(JSON.stringify({ code, detail: 'Denied' }), { status: 403 }),
        )
      vi.stubGlobal('fetch', fetch)
      await expect(
        omni ? api.omniPreview('runtime-key', 'query') : api.getUpstream('private'),
      ).rejects.toMatchObject({ status: 403, code })
      expect(fetch).toHaveBeenCalledTimes(2)
      expect(denied).toHaveBeenCalledTimes(expected)
    } finally {
      window.removeEventListener('vmcp:configuration-denied', denied)
    }
  },
)
test('editor catalog reads batch at 64 and never reuse a previous decision', async () => {
  const sizes: number[] = []
  vi.stubGlobal('fetch', async (url: string, options: RequestInit) => {
    if (url.endsWith('/configuration-access')) {
      const { checks } = JSON.parse(String(options.body))
      sizes.push(checks.length)
      return Response.json({ allowed: checks.map(() => true) })
    }
    return Response.json({ items: [] })
  })
  const signal = new AbortController().signal
  await Promise.all(Array.from({ length: 200 }, (_, i) => api.listTools(String(i), signal)))
  await api.listTools('0', signal)
  expect(sizes.sort((a, b) => a - b)).toEqual([1, 8, 64, 64, 64])
})
test('batched reads keep decisions separate and coalesce identical checks', async () => {
  const paths: string[] = []
  const data: string[] = []
  vi.stubGlobal('fetch', async (url: string, options: RequestInit) => {
    if (url.endsWith('/configuration-access')) {
      const { checks } = JSON.parse(String(options.body))
      paths.push(...checks.map((c: { path: string }) => c.path))
      return Response.json({ allowed: [false, true] })
    }
    data.push(url)
    return Response.json({ items: [] })
  })
  const results = await Promise.allSettled(['a', 'b', 'a'].map((slug) => api.listTools(slug)))
  expect(paths).toHaveLength(2)
  expect(results.map((r) => r.status)).toEqual(['rejected', 'fulfilled', 'rejected'])
  expect(data).toEqual(['/api/v1/upstreams/b/tools?limit=200'])
})
test('queued reads cannot cross identity changes', async () => {
  const fetch = vi.fn()
  vi.stubGlobal('fetch', fetch)
  const pending = api.listTools('alpha')
  resetConfigurationIdentity()
  await expect(pending).rejects.toMatchObject({ code: 'configuration_identity_changed' })
  expect(fetch).not.toHaveBeenCalled()
})

test('session discovery shares general and target hints but submits writes to the live server', async () => {
  resetConfigurationIdentity(true)
  const calls: string[] = []
  vi.stubGlobal('fetch', async (url: string, options: RequestInit) => {
    calls.push(url)
    if (url.endsWith('/me/permissions'))
      return Response.json({
        authorizationRevision: 1,
        readable: { upstreams: true },
        permissions: { upstreams: ['create'] },
      })
    if (url.endsWith('/resolve')) {
      expect(JSON.parse(String(options.body))).toEqual({
        resource: 'upstreams',
        targets: ['crm'],
        actions: ['update', 'delete'],
      })
      return Response.json({
        authorizationRevision: 1,
        permissions: { crm: ['update'] },
        readable: {},
      })
    }
    return Response.json({ code: 'forbidden', detail: 'Access changed' }, { status: 403 })
  })
  const checks = [
    { method: 'GET', path: '/upstreams' },
    { method: 'GET', path: '/upstreams', permission: 'upstreams.create' },
    ...['update', 'delete'].map((action) => ({
      method: 'GET',
      path: '/upstreams/crm',
      permission: 'upstreams.' + action,
    })),
  ]
  expect(await api.inspectPermissions(checks)).toEqual([true, true, true, false])
  expect(await api.inspectPermissions(checks)).toEqual([true, true, true, false])
  await expect(api.patchUpstream('crm', { name: 'Changed' }, 1)).rejects.toMatchObject({
    status: 403,
  })
  expect(calls).toEqual([
    '/api/v1/me/permissions',
    '/api/v1/me/permissions/resolve',
    '/api/v1/upstreams/crm',
  ])
  await api.inspectPermissions(checks)
  expect(calls).toHaveLength(5)
})
test('a session change discards delayed decisions before draft inspection', async () => {
  resetConfigurationIdentity(true)
  let finish!: (response: Response) => void
  const fetch = vi.fn(
    () =>
      new Promise<Response>((resolve) => {
        finish = resolve
      }),
  )
  vi.stubGlobal('fetch', fetch)
  const pending = api.inspectPermissions([
    { method: 'PATCH', path: '/upstreams/crm', body: { name: 'draft' } },
  ])
  resetConfigurationIdentity(true)
  finish(Response.json({ authorizationRevision: 1, readable: {}, permissions: {} }))
  await expect(pending).rejects.toMatchObject({ code: 'configuration_identity_changed' })
  expect(fetch).toHaveBeenCalledTimes(1)
})
test('target resolution bounds each batch and draft decisions stay fresh', async () => {
  resetConfigurationIdentity(true)
  const batches: number[] = []
  let drafts = 0
  vi.stubGlobal('fetch', async (url: string, options: RequestInit) => {
    if (url.endsWith('/me/permissions'))
      return Response.json({ authorizationRevision: 1, readable: {}, permissions: {} })
    if (url.endsWith('/resolve')) {
      const { targets, actions } = JSON.parse(String(options.body))
      batches.push(targets.length * actions.length)
      return Response.json({ authorizationRevision: 1, permissions: {} })
    }
    return Response.json({ authorizationRevision: 1, allowed: [++drafts === 1] })
  })
  const rows = Array.from({ length: 50 }, (_, i) =>
    ['delete', 'rotate', 'revoke'].map((action) => ({
      method: 'GET',
      path: '/agent-keys/k' + i,
      permission: 'agent_keys.' + action,
    })),
  ).flat()
  const checks = [...rows, { method: 'PATCH', path: '/agent-keys/k1', body: { name: 'draft' } }]
  expect(await api.inspectPermissions(checks)).toEqual([...rows.map(() => false), true])
  expect(await api.inspectPermissions(checks)).toEqual([...rows.map(() => false), false])
  expect(batches).toEqual([63, 63, 24])
})
