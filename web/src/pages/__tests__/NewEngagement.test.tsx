import { describe, it, expect, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'

const createEngagement = vi.fn(async () => ({ task_id: 12, exploration_id: 120, problems: [] }))
const startLaunch = vi.fn(async () => ({ id: 'abc', status: 'queued' }))

vi.mock('../../lib/api/launch', async () => {
  const real = await vi.importActual<typeof import('../../lib/api/launch')>('../../lib/api/launch')
  return { ...real, createEngagement, startLaunch }
})
vi.mock('../../lib/api/models', () => ({
  getModels: vi.fn(async () => ({
    key_set: true, runtimes: {}, engagements: {}, kinds: [],
    profiles: [{ id: 'm1', kind: 'codex-login', name: 'My Codex', has_secret: true, default: true, created: '', updated: '' }],
  })),
}))
vi.mock('../../lib/engagement', () => ({ setSelectedTask: vi.fn() }))

const { default: NewEngagement } = await import('../NewEngagement')
const { guessScope } = await import('../../lib/api/launch')

describe('guessScope', () => {
  it('keeps a host a host, and only a bare domain covers its subdomains', () => {
    expect(guessScope('example.com')).toEqual({ kind: 'root_domain', value: 'example.com' })
    expect(guessScope('https://app.example.com/login?x=1')).toEqual({ kind: 'subdomain', value: 'app.example.com' })
    expect(guessScope('example.co.uk')).toEqual({ kind: 'root_domain', value: 'example.co.uk' })
    expect(guessScope('shop.example.co.uk')).toEqual({ kind: 'subdomain', value: 'shop.example.co.uk' })
    expect(guessScope('203.0.113.10:8443')).toEqual({ kind: 'ip', value: '203.0.113.10' })
    expect(guessScope('203.0.113.0/24')).toEqual({ kind: 'cidr', value: '203.0.113.0/24' })
    expect(guessScope('# comment')).toBeNull()
  })
})

describe('NewEngagement', () => {
  it('needs only a name and a scope: the rest is a prefilled full pentest', async () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <NewEngagement />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    fireEvent.change(screen.getByLabelText('Name / goal'), { target: { value: 'Portal test' } })
    fireEvent.change(screen.getByLabelText(/^Scope/), { target: { value: 'app.example.com\nexample.org' } })
    fireEvent.click(screen.getByRole('button', { name: /Add/ }))
    fireEvent.change(screen.getByLabelText('Domain or URL'), { target: { value: 'app.example.com' } })
    fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'tester@example.com' } })
    fireEvent.change(screen.getByLabelText('Secret'), { target: { value: 'pw' } })
    const go = await screen.findByRole('button', { name: /Create and start/ })
    await waitFor(() => expect((go as HTMLButtonElement).disabled).toBe(false))
    fireEvent.click(go)
    await waitFor(() => expect(startLaunch).toHaveBeenCalled())
    expect(createEngagement).toHaveBeenCalledWith(expect.objectContaining({
      goal: 'Portal test',
      description: expect.stringContaining('Run a full penetration test'),
      goals: ['Find exploitable vulnerabilities in the approved scope', 'Prove each finding with evidence and record it in artex'],
      scope: [{ kind: 'subdomain', value: 'app.example.com' }, { kind: 'root_domain', value: 'example.org' }],
      credentials: [{ type: 'login', domain: 'app.example.com', username: 'tester@example.com', secret: 'pw' }],
      constraints: [expect.objectContaining({ type: 'deny' })],
    }))
    expect(startLaunch).toHaveBeenCalledWith(expect.objectContaining({ task_id: 12, instructions: expect.stringContaining('full penetration test'), minutes: 60 }))
  })

  it('adds the flag goal, rule and prompt line only when the box is ticked', async () => {
    createEngagement.mockClear()
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <NewEngagement />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    fireEvent.change(screen.getByLabelText('Name / goal'), { target: { value: 'Lab' } })
    fireEvent.change(screen.getByLabelText(/^Scope/), { target: { value: 'example.org' } })
    fireEvent.click(screen.getByLabelText(/Plant a flag/))
    fireEvent.click(screen.getByLabelText(/Start the agent right away/))
    const go = await screen.findByRole('button', { name: /Create engagement/ })
    fireEvent.click(go)
    await waitFor(() => expect(createEngagement).toHaveBeenCalled())
    expect(createEngagement).toHaveBeenCalledWith(expect.objectContaining({
      description: expect.stringContaining('Flag mode'),
      goals: expect.arrayContaining([expect.stringContaining('Prove access with a flag')]),
      constraints: expect.arrayContaining([expect.objectContaining({ type: 'allow', text: expect.stringContaining('proof-of-access marker') })]),
    }))
  })
})
