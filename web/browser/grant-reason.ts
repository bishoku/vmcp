import { expect, type Locator, type Request } from '@playwright/test'

export async function typeGrantReason(field: Locator, submit: Locator, reason: string) {
  await expect(submit).toBeEnabled()
  const page = field.page()
  let checks = 0
  const count = (request: Request) => {
    if (!request.url().endsWith('/configuration-access')) return
    if (
      request
        .postDataJSON()
        .checks.some(
          (c: { method: string; path: string }) => c.method === 'POST' && c.path === '/tool-grants',
        )
    )
      checks++
  }
  page.on('request', count)
  try {
    await field.pressSequentially(reason)
    await expect(field).toBeFocused()
    await expect(submit).toBeEnabled()
    expect(checks).toBe(0)
  } finally {
    page.off('request', count)
  }
}
