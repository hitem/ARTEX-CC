import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

let runs: unknown[] = []
const listLaunches = vi.fn(async () => ({ launcher_online: true, launcher_configured: true, requests: runs }))
const stopLaunch = vi.fn(async (_id: string) => ({}))
vi.mock('../../lib/api/launch', () => ({
  listLaunches: (...a: unknown[]) => listLaunches(...(a as [])),
  pauseLaunch: vi.fn(async () => ({})),
  resumeLaunch: vi.fn(async () => ({})),
  stopLaunch: (id: string) => stopLaunch(id),
}))
vi.mock('../../lib/api/overview', () => ({
  getRunDetail: vi.fn(async () => ({ run: { run: 'r-run', task_id: 2, started: '' }, hosts: [], activity: [] })),
}))
const startFindingWork = vi.fn(async () => ({ launch: {}, note: {} }))
const addFindingNote = vi.fn(async () => ({}))
const retestFindings = vi.fn(async () => ({ launch: {} }))
let notes: unknown[] = []
vi.mock('../../lib/api/findingNotes', () => ({
  listFindingNotes: vi.fn(async () => ({ notes })),
  addFindingNote: (...a: unknown[]) => addFindingNote(...(a as [])),
  startFindingWork: (...a: unknown[]) => startFindingWork(...(a as [])),
  retestFindings: (...a: unknown[]) => retestFindings(...(a as [])),
}))

const { FindingWork, BulkRetestButton } = await import('../findings/FindingWork')

const wrap = (ui: React.ReactNode) => render(<QueryClientProvider client={new QueryClient()}>{ui}</QueryClientProvider>)

const run = (over: object) => ({
  id: 'L1', task_id: 2, profile_id: 'm1', profile_name: 'Claude', instructions: 'x', minutes: 15, max_commands: 150, max_turns: 80,
  status: 'done', run: 'r-run', created: new Date(Date.now() - 30_000).toISOString(), updated: '',
  finding_ids: [31], purpose: 'retest', ...over,
})

describe('FindingWork', () => {
  beforeEach(() => {
    runs = []
    notes = []
    vi.clearAllMocks()
  })

  it('retests only after a yes, and asks the agent with the typed request', async () => {
    wrap(<FindingWork findingId={31} />)
    fireEvent.click(await screen.findByRole('button', { name: /Retest/ }))
    expect(await screen.findByText('Retest finding #31?')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'No' }))
    expect(startFindingWork).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: /Retest/ }))
    fireEvent.click(await screen.findByRole('button', { name: 'Yes, retest' }))
    await waitFor(() => expect(startFindingWork).toHaveBeenCalledWith(31, expect.objectContaining({ purpose: 'retest', minutes: 15 })))

    const ask = screen.getByRole('button', { name: /Ask the agent/ })
    expect(ask).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Request for the agent'), { target: { value: 'write a PoC with curl' } })
    fireEvent.click(ask)
    await waitFor(() => expect(startFindingWork).toHaveBeenCalledWith(31, expect.objectContaining({ purpose: 'ask', text: 'write a PoC with curl' })))
  })

  it('shows a running run with stop behind a yes, blocks new runs, and shows the thread', async () => {
    runs = [run({ status: 'running' })]
    notes = [
      { id: 1, finding_id: 31, author: 'operator', kind: 'retest_request', body: 'Retest requested.', created_at: new Date().toISOString() },
      { id: 2, finding_id: 31, author: 'agent', kind: 'retest', body: '## Retest result\n\n**Still present:** 200 with the admin page.\n\n| URL | Result |\n|---|---|\n| /admin | 200 |\n\n<b>raw html</b>', created_at: new Date().toISOString() },
    ]
    wrap(<FindingWork findingId={31} />)
    // the agent's Markdown is shown formatted, never as raw HTML
    expect(await screen.findByRole('heading', { name: 'Retest result' })).toBeTruthy()
    expect(screen.getByText('Still present:').tagName).toBe('STRONG')
    expect(screen.getByRole('cell', { name: '/admin' })).toBeTruthy()
    expect(screen.queryByText('##', { exact: false })).toBeNull()
    expect(document.querySelector('[data-testid=finding-work] b')).toBeNull()
    expect(screen.getByText('retest result')).toBeTruthy()
    expect(screen.getByText('retest #31')).toBeTruthy()
    expect(screen.getByRole('button', { name: /Retest/ })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Yes, stop it' }))
    await waitFor(() => expect(stopLaunch).toHaveBeenCalledWith('L1'))
    expect(listLaunches).toHaveBeenCalledWith(undefined, 31)
  })

  it('reruns a finished question after a yes, with the same text', async () => {
    runs = [run({ purpose: 'ask', request: 'more detail on impact', minutes: 20 })]
    wrap(<FindingWork findingId={31} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Run again' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Yes, run again' }))
    await waitFor(() => expect(startFindingWork).toHaveBeenCalledWith(31, expect.objectContaining({ purpose: 'ask', text: 'more detail on impact', minutes: 20 })))
  })

  it('retests several findings in one run after a yes', async () => {
    wrap(<BulkRetestButton ids={[32, 31]} />)
    fireEvent.click(screen.getByRole('button', { name: 'Retest selected' }))
    expect(await screen.findByText('Retest 2 findings?')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Yes, retest' }))
    await waitFor(() => expect(retestFindings).toHaveBeenCalledWith([32, 31]))
  })
})
