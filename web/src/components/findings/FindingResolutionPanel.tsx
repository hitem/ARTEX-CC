import { CheckCircle2, RotateCcw, ShieldAlert } from 'lucide-react'
import { Button } from '../ui/button'
import { canChangeResolution, isResolved, type ResolvableFinding } from '../../lib/findingStatus'
import { useResolution } from './useResolution'

/**
 * FindingResolutionPanel is the resolution block of the finding detail: the
 * resolved date and note, and Mark remediated / Accept risk / Reopen buttons.
 */
export function FindingResolutionPanel({ finding }: { finding: ResolvableFinding & { id: number } }) {
  const { request, dialog, busy } = useResolution()
  if (!canChangeResolution(finding)) return null
  const resolved = isResolved(finding)
  const status = (finding.status || '').toLowerCase()

  return (
    <div className="flex flex-col gap-2">
      {resolved && finding.resolved_at && (
        <div>
          <h3 className="mb-1 text-xs font-medium uppercase tracking-wider text-muted-foreground">Resolved</h3>
          <span className="text-sm text-foreground">{new Date(finding.resolved_at).toLocaleString()}</span>
        </div>
      )}
      {finding.resolution_note && (
        <div>
          <h3 className="mb-1 text-xs font-medium uppercase tracking-wider text-muted-foreground">
            {resolved ? 'Resolution note' : 'Resolution history'}
          </h3>
          <p className="whitespace-pre-wrap text-sm text-muted-foreground">{finding.resolution_note}</p>
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        {status !== 'remediated' && (
          <Button size="sm" variant="outline" disabled={busy} onClick={() => request([finding.id], 'remediated')}>
            <CheckCircle2 /> Mark remediated
          </Button>
        )}
        {status !== 'accepted_risk' && (
          <Button size="sm" variant="outline" disabled={busy} onClick={() => request([finding.id], 'accepted_risk')}>
            <ShieldAlert /> Accept risk
          </Button>
        )}
        {resolved && (
          <Button size="sm" variant="outline" disabled={busy} onClick={() => request([finding.id], 'reopen')}>
            <RotateCcw /> Reopen
          </Button>
        )}
      </div>
      {dialog}
    </div>
  )
}
