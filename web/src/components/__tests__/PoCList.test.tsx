import { describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'

const base = { task_id: 2, engagement: 'example.com', outputs: [], notes: [], writeups: [] }
vi.mock('../../lib/poc', () => ({
  getPoCs: vi.fn(async () => ({
    findings: [
      { ...base, finding_id: 1, name: 'IDOR on /api/orders', severity: 'high', requests: 0, check: 'verified',
        pocs: [{ id: 'ev0000000000000001', name: 'poc-1-idor.sh', kind: 'poc', size: 120, when: '2026-12-09T10:00:00Z' }] },
      { ...base, finding_id: 2, name: 'Debug log readable', severity: 'medium', requests: 3, pocs: [], check: 'not verified' },
      { ...base, finding_id: 4, name: 'Package files served', severity: 'low', requests: 0, pocs: [],
        writeups: [{ id: 9, kind: 'poc', when: '2026-12-07T21:31:28Z', body: '**Main curl command (PoC):**\n\n```bash\ncurl -s https://example.com/package.json\n```\n\n**Expected if fixed:** a 404.' }] },
      { ...base, finding_id: 3, name: 'SSRF in DNS checker', severity: 'high', requests: 0, pocs: [],
        notes: [{ id: 'ev0000000000000003', name: 'F1_ssrf_poc.md', kind: 'poc_output', size: 900, when: '' }] },
    ],
    unsaved: [{ task_id: 2, engagement: 'example.com', path: '/work/exploit-x.py', when: '2026-12-09T11:00:00Z' }],
  })),
  getPoCContent: vi.fn(async () => ({ id: 'x', name: 'poc-1-idor.sh', kind: 'poc', size: 10, truncated: false, text: 'curl https://example.com/api/orders/2' })),
  pocFromRequests: vi.fn(),
  savePoC: vi.fn(),
  download: vi.fn(),
}))

import { PoCList } from '../PoCList'

function renderList() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <PoCList taskId={2} />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('PoCList', () => {
  it('counts only runnable PoCs and labels notes as notes', async () => {
    renderList()
    expect(await screen.findByText(/3 of 4 open findings have a runnable PoC/)).toBeTruthy()
    expect(screen.getByText('script')).toBeTruthy()
    expect(screen.getByText('write-up')).toBeTruthy()
    expect(screen.getByText('from 3 requests')).toBeTruthy()
    expect(screen.getByText('notes/output only')).toBeTruthy()
    expect(screen.getByText('/work/exploit-x.py')).toBeTruthy()
  })

  it('stamps findings whose PoC script was run as attack and control', async () => {
    renderList()
    expect(await screen.findByText('run-verified')).toBeTruthy()
    expect(screen.getByText('check failed')).toBeTruthy()
    // A stamp, not a gate: the failed check still counts as a runnable PoC.
    expect(screen.getByText(/3 of 4 open findings have a runnable PoC/)).toBeTruthy()
  })

  it('shows a saved PoC as code when its finding is opened', async () => {
    renderList()
    fireEvent.click(await screen.findByText('script'))
    expect((await screen.findAllByText((_, el) => ['CODE', 'PRE'].includes(el?.tagName ?? '') && /api\/orders\/2/.test(el?.textContent ?? ''))).length).toBeGreaterThan(0)
  })

  it('shows the agent write-up formatted, with its code block', async () => {
    renderList()
    fireEvent.click(await screen.findByText('write-up'))
    expect(await screen.findByText('Main curl command (PoC):')).toBeTruthy()
    expect(screen.getAllByText((_, el) => ['CODE', 'PRE'].includes(el?.tagName ?? '') && /package\.json/.test(el?.textContent ?? '')).length).toBeGreaterThan(0)
  })

  it('filters to the findings without a runnable PoC', async () => {
    renderList()
    fireEvent.click(await screen.findByLabelText(/only those without/))
    expect(screen.queryByText('#1 IDOR on /api/orders')).toBeNull()
    expect(screen.getByText('#3 SSRF in DNS checker')).toBeTruthy()
  })
})
