import { describe, it, expect, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'

const getOverviewItems = vi.fn(async (kind: string, _task?: number | null, tool?: string) => kind === 'requests'
  ? { kind, hosts: [{ host: 'www.example.com', requests: 80, errors: 20, task_id: 2, engagement: 'example.com web test' }] }
  : { kind, items: [{ id: 9, exploration_id: 20, kind, tool: tool ?? 'nuclei', worker: '20261206-120000-site',
      summary: `${kind} entry ${tool ?? ''}`, detail: 'full output', task_id: 2, engagement: 'example.com web test' }] })

vi.mock('../../lib/api/overview', () => ({
  getOverview: vi.fn(async () => ({
    totals: {}, untagged_requests: 0, active_task_id: 2,
    engagements: [{ task_id: 2, name: 'example.com web test', status: 'active', requests: 100, hosts: 3, errors: 20, findings: 4, severity: { low: 1, high: 2 },
      activity: { command: 9, file_read: 5, file_write: 2, install: 1, mcp: 7 },
      tools: [{ tool: 'nuclei', kind: 'command', count: 6 }, { tool: 'katana', kind: 'install', count: 1 }], runs: 1 }],
    runs: [{ run: '20261206-120000-site', task_id: 2, started: '2026-12-06T12:00:00Z', installs: 1, files: 4, requests: 100, hosts: 3, errors: 20 }],
  })),
  getOverviewItems: (...a: [string, number?, string?]) => getOverviewItems(...a),
  getTaskFindings: vi.fn(async () => [
    { id: 30, name: 'Project notes file served', vulnclass: 'info-disclosure', severity: 'low', summary: 's', status: '', dismissed: false, merged_into: 0 },
    { id: 31, name: 'Exposed admin panel', vulnclass: 'exposure', severity: 'high', summary: 's', status: '', dismissed: false, merged_into: 0 },
    { id: 32, name: 'Dismissed one', vulnclass: 'x', severity: 'critical', summary: 's', status: '', dismissed: true, merged_into: 0 },
  ]),
  getRunDetail: vi.fn(async () => ({ run: { run: '20261206-120000-site', task_id: 2, started: '2026-12-06T12:00:00Z' },
    hosts: [], activity: [{ id: 1, exploration_id: 20, kind: 'command', tool: 'httpx', summary: 'httpx -l hosts' }] })),
}))

const { EngagementActivity } = await import('../EngagementActivity')

function renderIt() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter><EngagementActivity taskId={2} /></MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('EngagementActivity', () => {
  it('shows the open findings first, worst first, with severity counts', async () => {
    renderIt()
    const high = await screen.findByText('#31 Exposed admin panel')
    const low = screen.getByText('#30 Project notes file served')
    expect(high.compareDocumentPosition(low) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.queryByText(/Dismissed one/)).toBeNull()
    expect(screen.getByLabelText('Findings: 0 critical, 2 high, 0 medium, 1 low, 0 info')).toBeInTheDocument()
  })

  it('has a network tab with hosts linked to Traffic', async () => {
    renderIt()
    fireEvent.click(await screen.findByRole('tab', { name: /Network/ }))
    const host = await screen.findByText('www.example.com')
    expect(host.closest('a')?.getAttribute('href')).toBe('/traffic?host=www.example.com&task=2')
    expect(screen.getByText('25%')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: /Network/ })).toHaveAttribute('aria-selected', 'true')
  })

  it('switches tabs, filters by a tool and opens a run', async () => {
    renderIt()
    fireEvent.click(await screen.findByRole('tab', { name: /Installs/ }))
    expect(await screen.findByText('install entry')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('tab', { name: /Tools/ }))
    fireEvent.click(screen.getByText('nuclei'))
    expect(await screen.findByText('command entry nuclei')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Show every tool again' }))
    expect(await screen.findByText('command entry')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('tab', { name: /Runs/ }))
    fireEvent.click(screen.getByText('20261206-120000-site'))
    expect(await screen.findByText('httpx -l hosts')).toBeInTheDocument()
  })
  it('keeps one pane height for every tab, scrolls only the pane and never the window', async () => {
    renderIt()
    await screen.findByText('#31 Exposed admin panel')
    const pane = screen.getByTestId('activity-pane')
    expect(pane.className).toContain('h-[clamp(22rem,60vh,37rem)]')
    expect(pane.className).toContain('overflow-auto')
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    const into = vi.fn()
    Element.prototype.scrollIntoView = into
    for (const name of [/Commands/, /Installs/, /Tools/, /Network/]) {
      pane.scrollTop = 120
      fireEvent.click(screen.getByRole('tab', { name }))
      expect(screen.getByTestId('activity-pane')).toBe(pane)
      expect(pane.className).toContain('h-[clamp(22rem,60vh,37rem)]')
      expect(pane.scrollTop).toBe(0)
    }
    expect(scrollTo).not.toHaveBeenCalled()
    expect(into).not.toHaveBeenCalled()
    // lists inside the pane: no own height cap, header sticks to the pane
    const host = await screen.findByText('www.example.com')
    const box = host.closest('div.rounded.border') as HTMLElement
    expect(box.className).not.toContain('max-h-')
    expect(box.querySelector('thead')?.className).toContain('sticky')
    scrollTo.mockRestore()
  })
})
