import type { Page } from '@playwright/test'

export async function virtualSection(
  page: Page,
  id: 'identity' | 'capabilities' | 'metadata' | 'protection' | 'guidance' | 'catalog' | 'all',
) {
  const labels = {
    identity: 'General',
    capabilities: /^Tools \(/,
    metadata: 'Metadata',
    protection: 'Security & access',
    guidance: 'Instructions',
    catalog: 'Resources & prompts',
    all: 'All sections',
  }
  if ((page.viewportSize()?.width ?? 1280) < 1024)
    await page.getByLabel('Virtual server editor section').selectOption(id)
  else await page.getByRole('tab', { name: labels[id], exact: true }).click()
}

export async function upstreamSection(
  page: Page,
  id: 'general' | 'security' | 'tools' | 'context' | 'all',
) {
  const labels = {
    general: 'General',
    security: 'Authentication & TLS',
    tools: /^(Operations \(|Discovery|Local tools)/,
    context: 'Metadata',
    all: 'All sections',
  }
  if ((page.viewportSize()?.width ?? 1280) < 1024)
    await page.getByLabel('Upstream editor section').selectOption(id)
  else await page.getByRole('tab', { name: labels[id], exact: true }).click()
}
