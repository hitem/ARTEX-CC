// Finding resolution: remediated (fixed, verified by retest) and accepted_risk
// (the owner accepts it). Both close a real finding; neither is a false
// positive, unlike a dismissed finding.

export type ResolutionStatus = 'remediated' | 'accepted_risk'
export type ResolutionAction = ResolutionStatus | 'reopen'

export const RESOLUTION_STATUSES: readonly ResolutionStatus[] = ['remediated', 'accepted_risk']

/** The fields of a finding the resolution helpers read. */
export interface ResolvableFinding {
  status: string
  dismissed?: boolean
  merged_into?: number
  resolved_at?: string
  resolution_note?: string
}

export function isResolved(f: ResolvableFinding): boolean {
  return !f.dismissed && RESOLUTION_STATUSES.includes(f.status?.toLowerCase() as ResolutionStatus)
}

/** Open means pending or confirmed: not resolved, dismissed or merged. */
export function isOpen(f: ResolvableFinding): boolean {
  if (f.dismissed || (f.merged_into ?? 0) > 0) return false
  const s = (f.status || 'pending').toLowerCase()
  return s === 'pending' || s === 'confirmed'
}

/** Dismissed and merged findings cannot be resolved or reopened. */
export function canChangeResolution(f: ResolvableFinding): boolean {
  return !f.dismissed && !((f.merged_into ?? 0) > 0)
}

export const STATUS_FILTER_OPTIONS: readonly { value: string; label: string }[] = [
  { value: '', label: 'All statuses' },
  { value: 'open', label: 'Open' },
  { value: 'confirmed', label: 'Confirmed' },
  { value: 'pending', label: 'Pending' },
  { value: 'remediated', label: 'Remediated' },
  { value: 'accepted_risk', label: 'Accepted risk' },
  { value: 'dismissed', label: 'Dismissed' },
]

export function matchesStatusFilter(f: ResolvableFinding, filter: string): boolean {
  const s = filter.toLowerCase()
  if (!s) return true
  if (s === 'dismissed') return !!f.dismissed
  if (s === 'open') return isOpen(f)
  return (f.status || '').toLowerCase() === s
}

export const ACTION_LABEL: Record<ResolutionAction, string> = {
  remediated: 'Mark remediated',
  accepted_risk: 'Accept risk',
  reopen: 'Reopen',
}

function isoDay(now: Date): string {
  return now.toISOString().slice(0, 10)
}

/** The note a resolution dialog starts with. */
export function defaultResolutionNote(action: ResolutionAction, now: Date = new Date()): string {
  switch (action) {
    case 'remediated':
      return `Verified fixed on ${isoDay(now)}`
    case 'accepted_risk':
      return `Risk accepted by the owner on ${isoDay(now)}`
    default:
      return ''
  }
}
