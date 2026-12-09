import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'

vi.mock('../../lib/api', () => ({
  getEngagement: vi.fn(async () => ({ task_id: 2, goal: 'example.com web test', findings_total: 0, finding_list: [] })),
}))

import { Sidebar } from '../Sidebar'
import { setSelectedTask } from '../../lib/engagement'

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[path]}>
        <Sidebar />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

// jsdom applies no CSS: a page is shown when its section is open, and a closed section must carry
// the class that hides it on a normal-width screen.
const visible = (name: string) => {
  const section = screen.getByRole('link', { name: new RegExp(`^${name}$`) }).closest('[data-slot=collapsible-content]')
  if (section?.getAttribute('data-state') !== 'closed') return true
  expect(section.className).toContain('data-[state=closed]:hidden')
  return false
}

describe('Sidebar', () => {
  beforeEach(() => {
    localStorage.clear()
    setSelectedTask(null)
    window.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia
  })

  it('closes and opens the section of the current page with its arrow', () => {
    setSelectedTask(2)
    renderAt('/findings')
    expect(visible('Findings')).toBe(true)
    const trigger = screen.getByRole('button', { name: /^Engagement/ })
    fireEvent.click(trigger)
    expect(visible('Findings')).toBe(false)
    fireEvent.click(trigger)
    expect(visible('Findings')).toBe(true)
  })

  it('keeps web chat closed by default and remembers an opened section', () => {
    const { unmount } = renderAt('/overview')
    expect(visible('Chat')).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: /^Web chat/ }))
    expect(visible('Chat')).toBe(true)
    unmount()
    renderAt('/overview')
    expect(visible('Chat')).toBe(true)
  })

  it('opens a closed section when you go to one of its pages', () => {
    renderAt('/chat')
    expect(visible('Chat')).toBe(true)
  })

  it('hides engagement pages until an engagement is chosen', () => {
    setSelectedTask(null)
    renderAt('/overview')
    expect(screen.queryByRole('link', { name: /^Findings$/ })).toBeNull()
    expect(screen.getAllByText('Open an engagement at the top to see these.').length).toBe(2)
    expect(screen.getByRole('link', { name: /^Engagements$/ })).toBeTruthy()
  })

  it('collapses and expands the whole sidebar', () => {
    renderAt('/overview')
    fireEvent.click(screen.getByRole('button', { name: 'Collapse sidebar' }))
    expect(screen.getByRole('button', { name: 'Expand sidebar' })).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Expand sidebar' }))
    expect(screen.getByRole('button', { name: 'Collapse sidebar' })).toBeTruthy()
  })
})
