import { test, expect, monitorPage } from './guarded-test'

test('guard detects runtime and request failures without echoing sensitive data', async ({
  context,
}) => {
  // Isolate deliberate failures from the automatically guarded application page.
  const probe = await context.newPage()
  const { guard, report } = monitorPage(probe)
  await probe.route('**/*', (route) => {
    const path = new URL(route.request().url()).pathname
    if (path === '/offline') return route.abort('failed')
    if (path === '/broken') return route.fulfill({ status: 503, body: 'private detail' })
    return route.fulfill({
      contentType: 'text/html',
      body: '<button onclick="throw Error(\'private detail\')">Throw</button>',
    })
  })
  await probe.goto('/probe')
  guard.expectRequest('PATCH', '/api/v1/record')
  guard.expectRequest('PUT', '/api/v1/missing')
  guard.expectHttpError('/expected', 409)
  guard.expectNetworkFailure('GET', '/offline', 'net::ERR_CONNECTION_RESET')
  guard.allowAbort('/offline')
  await probe.getByRole('button').click()
  await probe.evaluate(async () => {
    console.error('private detail')
    for (let i = 0; i < 2; i++) await fetch('/api/v1/record?private', { method: 'PATCH' })
    await fetch('/broken')
    await fetch('/offline').catch(() => {})
  })
  const failures = report()
  expect(failures).toEqual(
    expect.arrayContaining([
      'console error',
      'uncaught exception',
      'unexpected API PATCH',
      'network failure: fetch',
      'HTTP 503',
      'missing API requests: 1',
      'missing expected HTTP error',
      'missing expected network failure',
    ]),
  )
  expect(failures.join(' ')).not.toContain('private')
  await probe.close()
})
