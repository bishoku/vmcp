import { readFile } from 'node:fs/promises'
import { expect, type Locator } from '@playwright/test'

export async function chooseFile(
  trigger: Locator,
  file: { name: string; mimeType: string; buffer: Buffer } | null,
) {
  const [chooser] = await Promise.all([
    trigger.page().waitForEvent('filechooser', { timeout: 5000 }),
    trigger.click(),
  ])
  // Empty selection exercises the no-file branch, not the OS Cancel button.
  await chooser.setFiles(file ?? [])
}

export async function downloadJson(trigger: Locator, filename: string) {
  const [download] = await Promise.all([
    trigger.page().waitForEvent('download', { timeout: 5000 }),
    trigger.click(),
  ])
  expect(download.suggestedFilename()).toBe(filename)
  return JSON.parse(await readFile(await download.path(), 'utf8'))
}
