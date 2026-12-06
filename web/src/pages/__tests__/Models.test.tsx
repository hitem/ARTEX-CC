import { describe, it, expect, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'

const startModelLogin = vi.fn(async () => ({
  state: 'waiting',
  url: 'https://auth.openai.com/oauth/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback',
  paste: 'address',
}))
const finishModelLogin = vi.fn(async () => ({ state: 'done' }))
const testModel = vi.fn(async () => ({ ok: true, at: '2026-12-06T12:00:00Z', message: 'answered: OK' }))

vi.mock('../../lib/api/models', () => ({
  getModels: vi.fn(async () => ({
    key_set: true,
    runtimes: { claude: '/usr/local/bin/claude', codex: '/usr/local/bin/codex' },
    engagements: {},
    kinds: [
      { id: 'claude-login', label: 'Claude Code (Claude subscription)', runtime: 'claude', login: 'code' },
      { id: 'codex-login', label: 'Codex CLI (ChatGPT sign-in)', runtime: 'codex', login: 'address' },
      { id: 'copilot-login', label: 'GitHub Copilot CLI', runtime: 'copilot', login: 'address', key: 'optional' },
      { id: 'openai-compatible', label: 'OpenAI-compatible / local model', runtime: 'codex', key: 'optional', base_url: true },
    ],
    profiles: [
      { id: 'm1', kind: 'codex-login', name: 'My Codex', created: '2026-12-06T10:00:00Z', updated: '2026-12-06T10:00:00Z',
        has_secret: false, default: true },
      { id: 'm2', kind: 'openai-compatible', name: 'Local llama', model: 'llama3.3:70b', base_url: 'http://10.1.2.3:11434/v1',
        exception: '10.1.2.3:11434', created: '2026-12-06T11:00:00Z', updated: '2026-12-06T11:00:00Z', has_secret: false },
      { id: 'm3', kind: 'copilot-login', name: 'Copilot', created: '2026-12-06T11:30:00Z', updated: '2026-12-06T11:30:00Z', has_secret: false },
    ],
  })),
  startModelLogin,
  finishModelLogin,
  testModel,
  createModel: vi.fn(),
  updateModel: vi.fn(),
  deleteModel: vi.fn(),
  cancelModelLogin: vi.fn(),
  setEngagementModel: vi.fn(),
}))
vi.mock('../../lib/engagement', () => ({
  useEngagements: () => ({ data: [{ id: 2, goal: 'example.com web test', description: '' }] }),
}))

const { default: Models } = await import('../Models')

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>
        <Models />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('Models', () => {
  it('signs in from the browser: link, then paste the final address', async () => {
    renderPage()
    expect((await screen.findAllByText('My Codex')).length).toBeGreaterThan(0)
    fireEvent.click(screen.getAllByRole('button', { name: /Sign in/ })[0])
    const link = await screen.findByRole('link', { name: /Open the sign-in page/ })
    expect(link.getAttribute('href')).toContain('https://auth.openai.com/oauth/authorize')
    expect(link.getAttribute('rel')).toContain('noopener')
    expect(screen.getByText(/cannot load/)).toBeTruthy()
    fireEvent.change(screen.getByPlaceholderText(/localhost/), {
      target: { value: 'http://localhost:1455/auth/callback?code=abc&state=xyz' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Finish' }))
    await waitFor(() => expect(finishModelLogin).toHaveBeenCalledWith('m1', 'http://localhost:1455/auth/callback?code=abc&state=xyz'))
  })

  it('shows the local model exception, missing CLIs, tests, and per-engagement choice', async () => {
    renderPage()
    expect(await screen.findByText('10.1.2.3:11434')).toBeTruthy()
    expect(screen.getAllByText('CLI not installed yet').length).toBe(1) // copilot only
    fireEvent.click(screen.getAllByRole('button', { name: 'Test' })[0])
    expect(await screen.findByText(/answered: OK/)).toBeTruthy()
    expect(screen.getByLabelText('Model for engagement 2')).toBeTruthy()
  })
})
