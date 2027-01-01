import { test as base, expect, type Page } from '@playwright/test'

export { expect, type Page }

// These POSTs query configuration and validate drafts without changing saved data.
const queries = new Set([
  '/api/v1/configuration-access',
  '/api/v1/me/permissions/resolve',
  '/api/v1/rest-schema-checks',
  '/api/v1/tool-catalog/metadata-requirements',
])

type NetworkFailure = 'net::ERR_CONNECTION_RESET' | 'net::ERR_TIMED_OUT'
type Guard = {
  expectNetworkFailure: (method: string, path: string, code: NetworkFailure) => void
  allowAbort: (path: string) => void
  expectHttpError: (path: string, status: number) => void
  expectRequest: (method: 'POST' | 'PUT' | 'PATCH' | 'DELETE', path: string) => void
}

export function monitorPage(page: Page) {
  const aborts = new Set<string>()
  const network: {
    method: string
    path: string
    code: NetworkFailure
    seen: boolean
    logged: boolean
  }[] = []
  const failures: string[] = []
  const expected: string[] = []
  const errors: { path: string; status: number; seen: boolean; logged: boolean }[] = []
  // Never include console text, URLs, headers or payloads in failure summaries.
  page.on('pageerror', () => failures.push('uncaught exception'))
  page.on('console', (message) => {
    if (message.type() !== 'error') return
    const url = message.location().url
    const failure = network.find(
      (e) =>
        !e.logged &&
        URL.canParse(url) &&
        new URL(url).pathname === e.path &&
        message.text() === 'Failed to load resource: ' + e.code,
    )
    if (failure) {
      failure.logged = true
      return
    }
    const error = errors.find(
      (e) =>
        !e.logged &&
        URL.canParse(url) &&
        new URL(url).pathname === e.path &&
        message
          .text()
          .startsWith(
            'Failed to load resource: the server responded with a status of ' + e.status + ' ',
          ),
    )
    if (error) error.logged = true
    else failures.push('console error')
  })
  page.on('requestfailed', (request) => {
    if (
      request.failure()?.errorText === 'net::ERR_ABORTED' &&
      aborts.has(new URL(request.url()).pathname)
    )
      return
    const failure = network.find(
      (e) =>
        !e.seen &&
        request.method() === e.method &&
        new URL(request.url()).pathname === e.path &&
        request.failure()?.errorText === e.code,
    )
    if (failure) failure.seen = true
    else failures.push('network failure: ' + request.resourceType())
  })
  page.on('response', (response) => {
    if (response.status() < 400) return
    const error = errors.find(
      (e) =>
        !e.seen && e.status === response.status() && new URL(response.url()).pathname === e.path,
    )
    if (error) error.seen = true
    else failures.push('HTTP ' + response.status())
  })
  page.on('request', (request) => {
    const method = request.method()
    const path = new URL(request.url()).pathname
    if (
      (!path.startsWith('/api/v1/') && path !== '/auth/logout') ||
      ['GET', 'HEAD', 'OPTIONS'].includes(method)
    )
      return
    if (method === 'POST' && queries.has(path)) return
    if (expected[0] === method + ' ' + path) expected.shift()
    else failures.push('unexpected API ' + method)
  })
  const guard: Guard = {
    expectNetworkFailure: (method, path, code) =>
      network.push({ method, path, code, seen: false, logged: false }),
    allowAbort: (path) => aborts.add(path),
    expectHttpError: (path, status) => errors.push({ path, status, seen: false, logged: false }),
    expectRequest: (method, path) => expected.push(method + ' ' + path),
  }
  function report() {
    const result = [...failures]
    if (network.some((e) => !e.seen)) result.push('missing expected network failure')
    if (errors.some((e) => !e.seen)) result.push('missing expected HTTP error')
    if (expected.length) result.push('missing API requests: ' + expected.length)
    return result
  }
  return { guard, report }
}
export const test = base.extend<{ guard: Guard }>({
  guard: [
    async ({ page }, use) => {
      const { guard, report } = monitorPage(page)
      await use(guard)
      expect(report(), 'Unexpected browser activity').toEqual([])
    },
    { auto: true },
  ],
})
