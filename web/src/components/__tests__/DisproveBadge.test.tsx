import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { DisproveBadge, disproveVerdict } from '../findings/FindingWork'

describe('disprove verdicts', () => {
  it('reads the verdict from the first line of a disprove note', () => {
    expect(disproveVerdict('Verdict: survives\n\nclaim ...')).toBe('survives')
    expect(disproveVerdict('**Verdict:** refuted (the control answered the same)')).toBe('refuted')
    expect(disproveVerdict('verdict: **Open proof gap**')).toBe('open proof gap')
    expect(disproveVerdict('Retest result: still present')).toBeNull()
  })

  it('shows pending before a verdict, and nothing without either', () => {
    const { rerender, container } = render(<DisproveBadge />)
    expect(container.textContent).toBe('')
    rerender(<DisproveBadge verdict="refuted" pending />)
    expect(screen.getByText('disproving…')).toBeTruthy()
    rerender(<DisproveBadge verdict="refuted" />)
    expect(screen.getByText('refuted').getAttribute('title')).toMatch(/dismiss it or answer the rebuttal/)
  })
})
