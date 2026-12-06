import { describe, it, expect, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'

vi.mock('../../components/LaunchPanel', () => ({ LaunchPanel: () => <div>run controls</div> }))

const startLaunch = vi.fn(async () => ({ id: 'x' }))
vi.mock('../../lib/api/launch', () => ({
  listLaunches: vi.fn(async () => ({ launcher_online: true, launcher_configured: true, requests: [
    { id: 'a1', task_id: 3, profile_id: 'p1', profile_name: 'Claude', instructions: 'full test', minutes: 60, max_commands: 500, max_turns: 200, status: 'done', created: '2026-12-06T12:00:00Z', updated: '' },
  ] })),
  startLaunch: (...a: unknown[]) => startLaunch(...(a as [])),
}))

vi.mock('../../lib/api/overview', () => ({
  getOverview: vi.fn(async () => ({
    totals: { requests: 120, command: 9, runs: 1 },
    untagged_requests: 20,
    active_task_id: 2,
    engagements: [
      { task_id: 2, name: 'example.com web test', status: 'active', requests: 100, hosts: 3, errors: 4,
        activity: { command: 9, file_read: 5, file_write: 2, install: 1, mcp: 7 },
        tools: [{ tool: 'nuclei', kind: 'command', count: 6 }, { tool: 'httpx', kind: 'install', count: 1 }], runs: 1 },
      { task_id: 3, name: 'example.org recon', status: 'done', requests: 0, hosts: 0, errors: 0, activity: {}, tools: [], runs: 0 },
    ],
    runs: [{ run: '20261206-120000-site', task_id: 2, started: '2026-12-06T12:00:00Z', stopped: '2026-12-06T12:30:00Z',
      installs: 1, files: 4, requests: 100, hosts: 3, errors: 4 }],
  })),
  getTaskFindings: vi.fn(async () => []),
  getOverviewItems: vi.fn(async (kind: string) => kind === 'requests'
    ? { kind, hosts: [{ host: 'www.example.com', requests: 80, errors: 2, task_id: 2, engagement: 'example.com web test' }] }
    : { kind, items: [{ id: 9, exploration_id: 20, kind: 'install', tool: 'katana', worker: '20261206-120000-site',
        summary: 'installed projectdiscovery/katana v1.2.3 (github)', detail: 'sha256 abc', task_id: 2, engagement: 'example.com web test' }] }),
  getRunDetail: vi.fn(async () => ({
    run: { run: '20261206-120000-site', task_id: 2, started: '2026-12-06T12:00:00Z' },
    hosts: [{ host: 'www.example.com', requests: 80, errors: 2 }],
    activity: [
      { id: 1, exploration_id: 20, kind: 'file_write', tool: 'Write', summary: '/work/report.md' },
      { id: 2, exploration_id: 20, kind: 'command', tool: 'nuclei', summary: 'nuclei -l targets.txt' },
    ],
  })),
}))

const setSelectedTask = vi.fn()
vi.mock('../../lib/engagement', async () => {
  const real = await vi.importActual<typeof import('../../lib/engagement')>('../../lib/engagement')
  return { ...real, setSelectedTask }
})

const { default: Overview } = await import('../Overview')

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>
        <Overview />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('Overview', () => {
  it('shows totals, engagements, tools and a run timeline', async () => {
    renderPage()
    expect(await screen.findByText('#2 example.com web test')).toBeInTheDocument()
    expect(screen.getByText('20 from before tagging')).toBeInTheDocument()
    expect(screen.getByText('nuclei')).toBeInTheDocument()
    fireEvent.click(screen.getByText('20261206-120000-site'))
    expect(await screen.findByText('www.example.com')).toBeInTheDocument()
    expect(screen.getAllByText('/work/report.md').length).toBeGreaterThan(0)
  })

  it('narrows to one engagement when its row is clicked and shows its details below', async () => {
    renderPage()
    fireEvent.click(await screen.findByText('#2 example.com web test'))
    expect(screen.getByText('All engagements', { selector: 'button' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Open dashboard/ })).toBeInTheDocument()
    expect(screen.getByText('run controls')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: /Findings/ })).toHaveAttribute('aria-selected', 'true')
    fireEvent.click(screen.getAllByText('#3 example.org recon')[0])
    fireEvent.click(screen.getByRole('tab', { name: /Runs/ }))
    expect(screen.getByText('No runs for this engagement yet.')).toBeInTheDocument()
  })

  it('opens the details on the tab of the number clicked in a row', async () => {
    renderPage()
    await screen.findByText('#2 example.com web test')
    fireEvent.click(screen.getByRole('button', { name: '9' }))
    expect(screen.getByRole('tab', { name: /Commands/ })).toHaveAttribute('aria-selected', 'true')
  })

  it('opens the engagement dashboard with the button next to its name', async () => {
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Open the dashboard of engagement 3' }))
    expect(setSelectedTask).toHaveBeenCalledWith(3)
  })

  it('opens the list behind a number', async () => {
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Show installs' }))
    expect(await screen.findByText('installed projectdiscovery/katana v1.2.3 (github)')).toBeTruthy()
    fireEvent.click(screen.getByText('installed projectdiscovery/katana v1.2.3 (github)'))
    expect(await screen.findByText('sha256 abc')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Show requests' }))
    expect(await screen.findByText('Requests by host')).toBeTruthy()
  })

  it('reruns an engagement with its last settings after a yes', async () => {
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Run engagement 3 again' }))
    expect(await screen.findByText(/Same settings as the last run: Claude, 60 minutes/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Yes, run again' }))
    await vi.waitFor(() => expect(startLaunch).toHaveBeenCalledWith({ task_id: 3, profile_id: 'p1', instructions: 'full test', minutes: 60, max_commands: 500, max_turns: 200 }))
  })
})
