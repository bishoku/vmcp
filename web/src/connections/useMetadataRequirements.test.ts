import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { api, type MetadataRequirement } from '../api'
import { lookupRequirements, useMetadataRequirements } from './useMetadataRequirements'

afterEach(() => {
  vi.restoreAllMocks()
})
const ledger = { target: 'ledger', fields: [{ name: 'channel', required: true }] }
test('an old response cannot replace the current selection', async () => {
  type Response = { items: MetadataRequirement[] }
  let resolve!: (response: Response) => void
  const pending = new Promise<Response>((done) => {
    resolve = done
  })
  const request = vi
    .spyOn(api, 'metadataRequirements')
    .mockReturnValueOnce(pending)
    .mockResolvedValue({ items: [] })
  const { result, rerender, unmount } = renderHook(
    (tool: string) => useMetadataRequirements([{ upstream: 'alpha', tool }]).discovery,
    { initialProps: 'one' },
  )
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  rerender('two')
  await waitFor(() => expect(result.current?.items).toEqual([]))
  expect(request.mock.calls[0][1]?.aborted).toBe(true)
  await act(async () => {
    resolve({ items: [ledger] })
    await pending
  })
  expect(result.current?.items).toEqual([])
  unmount()
})
test('splits large selections and merges duplicate REST targets', async () => {
  const request = vi.spyOn(api, 'metadataRequirements').mockResolvedValue({ items: [ledger] })
  const tools = Array.from({ length: 501 }, (_, i) => ({
    upstream: 'alpha',
    tool: String(i),
    alias: 'local' + i,
  }))
  expect(await lookupRequirements(tools)).toEqual([ledger])
  expect(request.mock.calls[0][0]).toHaveLength(500)
  expect(request.mock.calls[1][0]).toEqual([{ upstream: 'alpha', tool: '500' }])
})
