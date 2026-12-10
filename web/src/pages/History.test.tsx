import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { MemoryRouter, Routes, Route } from 'react-router-dom'
import { api } from '../api'
import History, { RecentChanges } from './History'
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})
const change = {
  id: '13',
  changedAt: '2026-12-09T10:00:00Z',
  actorKey: 'bootstrap-token:bootstrap',
  actor: { name: 'Bootstrap' },
  resourceType: 'upstream',
  resourceName: 'demo',
  resourceId: 'abc',
  action: 'update',
  operationId: 'op',
}
const page = { items: [change], total: 51, through: '13' }
test('numbered pages keep the result boundary and request only one page', async () => {
  const read = vi.spyOn(api, 'history').mockResolvedValue(page)
  render(
    <MemoryRouter>
      <History />
    </MemoryRouter>,
  )
  await screen.findByText('Bootstrap')
  fireEvent.click(screen.getByText('Next'))
  await waitFor(() => expect(read.mock.calls.at(-1)?.[0]).toContain('offset=50&through=13'))
  fireEvent.change(screen.getByLabelText(/OIDC subject/), { target: { value: 'alice' } })
  fireEvent.click(screen.getByText('Search'))
  await waitFor(() => expect(read.mock.calls.at(-1)?.[0]).toBe('?actor=alice'))
})
test('recent changes link to the scoped history and individual details', async () => {
  const read = vi.spyOn(api, 'history').mockResolvedValue(page)
  render(
    <MemoryRouter initialEntries={['/upstreams/demo']}>
      <Routes>
        <Route path="/upstreams/:slug" element={<RecentChanges type="upstream" />} />
      </Routes>
    </MemoryRouter>,
  )
  expect((await screen.findByRole('link', { name: /Bootstrap/ })).getAttribute('href')).toBe(
    '/changes?type=upstream&slug=demo&detail=13',
  )
  expect(read.mock.calls[0][0]).toBe('?type=upstream&slug=demo&limit=5')
})
