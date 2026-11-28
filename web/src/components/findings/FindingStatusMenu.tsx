import { ChevronDown } from 'lucide-react'
import type { ReactNode } from 'react'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '../ui/dropdown-menu'
import { canChangeResolution, isResolved, type ResolvableFinding } from '../../lib/findingStatus'
import { useResolution } from './useResolution'

/**
 * FindingStatusMenu turns a finding's status badge (children) into a menu:
 * Open (reopen), Remediated, Accepted risk. Dismissed and merged findings get
 * the plain badge.
 */
export function FindingStatusMenu({
  finding,
  children,
}: {
  finding: ResolvableFinding & { id: number }
  children: ReactNode
}) {
  const { request, dialog, busy } = useResolution()
  if (!canChangeResolution(finding)) return <>{children}</>
  const status = (finding.status || '').toLowerCase()
  const resolved = isResolved(finding)

  return (
    <span onClick={e => e.stopPropagation()}>
      {/* Non-modal so the note dialog opened from an item gets focus and pointer events. */}
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger asChild disabled={busy}>
          <button
            type="button"
            className="inline-flex items-center gap-0.5 rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
            title="Change status"
            aria-label={`Change status of finding #${finding.id}`}
          >
            {children}
            <ChevronDown className="h-3 w-3 text-muted-foreground" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="w-44">
          <DropdownMenuLabel className="text-xs text-muted-foreground">Set status</DropdownMenuLabel>
          <DropdownMenuSeparator />
          <DropdownMenuItem disabled={!resolved} onSelect={() => request([finding.id], 'reopen', { skipDialog: true })}>
            Open (pending/confirmed)
          </DropdownMenuItem>
          <DropdownMenuItem disabled={status === 'remediated'} onSelect={() => request([finding.id], 'remediated')}>
            Remediated
          </DropdownMenuItem>
          <DropdownMenuItem disabled={status === 'accepted_risk'} onSelect={() => request([finding.id], 'accepted_risk')}>
            Accepted risk
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {dialog}
    </span>
  )
}
