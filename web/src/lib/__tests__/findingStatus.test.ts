import { describe, expect, it } from 'vitest'
import {
  canChangeResolution,
  defaultResolutionNote,
  isOpen,
  isResolved,
  matchesStatusFilter,
  STATUS_FILTER_OPTIONS,
} from '../findingStatus'
import { statusMeta } from '../status'

const pending = { status: 'pending' }
const confirmed = { status: 'confirmed' }
const remediated = { status: 'remediated', resolved_at: '2026-05-01T00:00:00Z' }
const accepted = { status: 'accepted_risk' }
const dismissed = { status: 'false_positive', dismissed: true }
const merged = { status: 'duplicate', merged_into: 3 }

describe('finding resolution helpers', () => {
  it('open means pending or confirmed only', () => {
    expect(isOpen(pending)).toBe(true)
    expect(isOpen(confirmed)).toBe(true)
    expect(isOpen({ status: '' })).toBe(true)
    for (const f of [remediated, accepted, dismissed, merged]) expect(isOpen(f)).toBe(false)
  })

  it('resolved is remediated or accepted_risk, never dismissed', () => {
    expect(isResolved(remediated)).toBe(true)
    expect(isResolved(accepted)).toBe(true)
    expect(isResolved({ status: 'REMEDIATED' })).toBe(true)
    for (const f of [pending, confirmed, dismissed, merged]) expect(isResolved(f)).toBe(false)
    expect(isResolved({ status: 'remediated', dismissed: true })).toBe(false)
  })

  it('filters by status, open and dismissed', () => {
    const all = [pending, confirmed, remediated, accepted, dismissed, merged]
    const pick = (filter: string) => all.filter(f => matchesStatusFilter(f, filter))
    expect(pick('')).toEqual(all)
    expect(pick('open')).toEqual([pending, confirmed])
    expect(pick('remediated')).toEqual([remediated])
    expect(pick('accepted_risk')).toEqual([accepted])
    expect(pick('dismissed')).toEqual([dismissed])
    expect(pick('confirmed')).toEqual([confirmed])
  })

  it('offers every status filter with a badge label', () => {
    const values = STATUS_FILTER_OPTIONS.map(o => o.value)
    expect(values).toEqual(expect.arrayContaining(['', 'open', 'remediated', 'accepted_risk', 'dismissed']))
    expect(statusMeta('finding', 'remediated').label).toBe('Remediated')
    expect(statusMeta('finding', 'accepted_risk').label).toBe('Accepted risk')
  })

  it('dismissed and merged findings cannot change resolution', () => {
    expect(canChangeResolution(confirmed)).toBe(true)
    expect(canChangeResolution(remediated)).toBe(true)
    expect(canChangeResolution(dismissed)).toBe(false)
    expect(canChangeResolution(merged)).toBe(false)
  })

  it('prefills the note with the date', () => {
    const now = new Date('2026-05-02T10:00:00Z')
    expect(defaultResolutionNote('remediated', now)).toBe('Verified fixed on 2026-05-02')
    expect(defaultResolutionNote('accepted_risk', now)).toContain('2026-05-02')
    expect(defaultResolutionNote('reopen', now)).toBe('')
  })
})
