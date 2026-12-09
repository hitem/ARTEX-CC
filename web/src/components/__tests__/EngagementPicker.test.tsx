import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { getSelectedTask, setSelectedTask, useEngagementSync } from '../../lib/engagement'
import { EngagementPicker } from '../EngagementPicker'

vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify([
  { id: 2, goal: 'example.com web test', status: 'open', finding_count: 3, asset_count: 1, default: false },
  { id: 1, goal: 'Pentest engagement', status: 'open', finding_count: 0, asset_count: 0, default: true },
]), { status: 200, headers: { 'Content-Type': 'application/json' } })))

function Where() {
  const l = useLocation()
  return <div data-testid="where">{l.pathname + l.search}</div>
}

function Shell() {
  useEngagementSync()
  return <><EngagementPicker /><Where /></>
}

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[path]}><Shell /></MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('EngagementPicker', () => {
  afterEach(() => setSelectedTask(null))

  it('closes the engagement with the x: nothing chosen, the Overview, and it stays closed', async () => {
    act(() => setSelectedTask(2))
    renderAt('/findings?task=2')
    expect(await screen.findByText(/#2 example\.com web test/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Close this engagement' }))
    await waitFor(() => expect(screen.getByTestId('where').textContent).toBe('/overview'))
    expect(getSelectedTask()).toBeNull()
    expect(screen.getByText('Choose engagement')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Close this engagement' })).toBeNull()
  })

  it('still lets a link choose the engagement', async () => {
    act(() => setSelectedTask(null))
    renderAt('/findings?task=2')
    await waitFor(() => expect(getSelectedTask()).toBe(2))
  })
})
