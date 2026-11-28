import type { ResolutionAction } from '../../lib/findingStatus'
import { useResolution } from './useResolution'

const ACTIONS: { action: ResolutionAction; label: string }[] = [
  { action: 'remediated', label: 'Mark remediated' },
  { action: 'accepted_risk', label: 'Accept risk' },
  { action: 'reopen', label: 'Reopen' },
]

/**
 * BulkResolveBar adds Mark remediated / Accept risk / Reopen for the selected
 * findings to the selection bar. One note applies to all; the selection is
 * cleared after a successful change.
 */
export function BulkResolveBar({ ids, onDone }: { ids: number[]; onDone: () => void }) {
  const { request, dialog, busy } = useResolution(onDone)
  const sorted = [...ids].sort((a, b) => a - b)
  return (
    <>
      {ACTIONS.map(({ action, label }) => (
        <button
          key={action}
          type="button"
          disabled={busy || ids.length === 0}
          onClick={() => request(sorted, action)}
          className="text-xs text-muted-foreground hover:text-foreground font-medium disabled:opacity-50"
        >
          {label}
        </button>
      ))}
      {dialog}
    </>
  )
}
