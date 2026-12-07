import { describe, it, expect, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

const pauseLaunch = vi.fn(async () => ({}))
const resumeLaunch = vi.fn(async () => ({}))
const stopLaunch = vi.fn(async () => ({}))
let status = 'running'

vi.mock('../../lib/api/launch', () => ({
  listLaunches: vi.fn(async () => ({
    launcher_online: true,
    launcher_configured: true,
    requests: [
      {
        id: 'r1', task_id: 3, profile_id: 'm1', profile_name: 'My Codex', instructions: 'x', minutes: 15,
        max_commands: 500, max_turns: 200, status, run: '20261206-150000-e3-codex',
        created: new Date(Date.now() - 65_000).toISOString(), updated: '',
      },
    ],
  })),
  startLaunch: vi.fn(),
  pauseLaunch,
  resumeLaunch,
  stopLaunch,
}))
vi.mock('../../lib/api/overview', () => ({
  getRunDetail: vi.fn(async () => ({
    run: { run: '20261206-150000-e3-codex', task_id: 3, started: '' },
    hosts: [{ host: 'www.example.com', requests: 42, errors: 0 }],
    activity: [{ id: 1, exploration_id: 30, kind: 'command', tool: 'nuclei', summary: 'nuclei -l targets.txt' }],
  })),
}))

const { LaunchPanel } = await import('../LaunchPanel')

function renderPanel() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <LaunchPanel taskId={3} />
    </QueryClientProvider>,
  )
}

describe('LaunchPanel', () => {
  it('shows a running run with live numbers, and pauses and stops it', async () => {
    status = 'running'
    renderPanel()
    expect(await screen.findByText('42 requests')).toBeTruthy()
    expect(screen.getByText(/latest: nuclei/)).toBeTruthy()
    expect(screen.getAllByLabelText('running').length).toBeGreaterThan(0)
    expect(screen.queryByRole('button', { name: 'Resume' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }))
    await waitFor(() => expect(pauseLaunch).toHaveBeenCalledWith('r1'))
    // Stop asks first: No leaves the run alone, Yes stops it
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    expect(await screen.findByText('Stop this run?')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'No' }))
    await waitFor(() => expect(screen.queryByText('Stop this run?')).toBeNull())
    expect(stopLaunch).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Yes, stop it' }))
    await waitFor(() => expect(stopLaunch).toHaveBeenCalledWith('r1'))
  })

  it('offers Resume for a paused run', async () => {
    status = 'paused'
    renderPanel()
    fireEvent.click(await screen.findByRole('button', { name: 'Resume' }))
    await waitFor(() => expect(resumeLaunch).toHaveBeenCalledWith('r1'))
    expect(screen.queryByRole('button', { name: 'Pause' })).toBeNull()
  })
})
