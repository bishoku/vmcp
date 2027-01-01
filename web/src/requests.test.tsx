import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { source, useSources } from './requests'
afterEach(cleanup)
test('independent source failure retains successful data and reports the failing panel', async () => {
  const accept = vi.fn()
  const { result } = renderHook(() =>
    useSources(() => [
      source('Available', async () => ['data'], accept),
      source(
        'Offline',
        async () => {
          throw new Error('unavailable')
        },
        () => {},
      ),
    ]),
  )
  await act(() => result.current.load())
  expect(accept).toHaveBeenCalledWith(['data'])
  expect(result.current.readError).toBe('Offline: unavailable')
  expect(result.current.loading).toBe(false)
})
test('new reads and unmount cancel obsolete requests even if a source ignores cancellation', async () => {
  let finish!: (value: string) => void
  const read = vi
    .fn<(signal: AbortSignal) => Promise<string>>()
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve
        }),
    )
    .mockResolvedValue('current')
  const accept = vi.fn()
  const { result, unmount } = renderHook(() => useSources(() => [source('Items', read, accept)]))
  let old!: Promise<void>
  act(() => {
    old = result.current.load()
  })
  const firstSignal = read.mock.calls[0][0]
  await act(() => result.current.load())
  expect(firstSignal.aborted).toBe(true)
  await act(async () => {
    finish('obsolete')
    await old
  })
  expect(accept.mock.calls).toEqual([['current']])
  unmount()
  await waitFor(() => expect(read.mock.calls[1][0].aborted).toBe(true))
})

test('a hung read releases loading, preserves other panels and cannot overwrite a retry', async () => {
  vi.useFakeTimers()
  try {
    let finish!: (value: string) => void
    const read = vi
      .fn<(signal: AbortSignal) => Promise<string>>()
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            finish = resolve
          }),
      )
      .mockResolvedValue('fresh')
    const accept = vi.fn(),
      other = vi.fn()
    const { result } = renderHook(() =>
      useSources(() => [source('Slow', read, accept), source('Other', async () => 'ready', other)]),
    )
    let first!: Promise<void>
    act(() => {
      first = result.current.load()
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    expect(result.current.loading).toBe(false)
    expect(result.current.readError).toMatch(/timed out/i)
    expect(other).toHaveBeenCalledWith('ready')
    expect(read.mock.calls[0][0].aborted).toBe(true)
    await first
    await act(() => result.current.load())
    finish('obsolete')
    await Promise.resolve()
    expect(accept.mock.calls).toEqual([['fresh']])
    expect(result.current.readError).toBe('')
  } finally {
    vi.useRealTimers()
  }
})
