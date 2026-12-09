import { afterEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { setSelectedTask } from '../../lib/engagement'
import { RequireEngagement } from '../RequireEngagement'

vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify([
  { id: 2, goal: 'example.com web test', status: 'open', finding_count: 3 },
  { id: 1, goal: 'Pentest engagement', status: 'open', finding_count: 0 },
]), { status: 200, headers: { 'Content-Type': 'application/json' } })))

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/" element={<RequireEngagement home><div>dashboard</div></RequireEngagement>} />
          <Route path="/findings" element={<RequireEngagement><div>findings page</div></RequireEngagement>} />
          <Route path="/overview" element={<div>overview page</div>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('RequireEngagement', () => {
  afterEach(() => setSelectedTask(null))

  it('sends home to the Overview when no engagement is chosen', () => {
    setSelectedTask(null)
    renderAt('/')
    expect(screen.getByText('overview page')).toBeTruthy()
  })

  it('asks which engagement to show, then shows the page', async () => {
    setSelectedTask(null)
    renderAt('/findings')
    expect(screen.getByText('Choose an engagement')).toBeTruthy()
    fireEvent.click(await screen.findByText('example.com web test'))
    expect(await screen.findByText('findings page')).toBeTruthy()
  })

  it('shows the page when an engagement is chosen', () => {
    setSelectedTask(2)
    renderAt('/findings')
    expect(screen.getByText('findings page')).toBeTruthy()
  })
})
