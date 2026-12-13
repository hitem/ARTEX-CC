import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { OctagonX, Play } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from './ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog'
import { Textarea } from './ui/textarea'
import { estopKey, getEmergencyStop, setEmergencyStop } from '../lib/api/estop'
import { timeAgo } from '../lib/format'

function useEmergencyStop() {
  return useQuery({ queryKey: estopKey, queryFn: getEmergencyStop, refetchInterval: 5_000 })
}

function useSetEmergencyStop(onDone?: () => void) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ active, reason }: { active: boolean; reason?: string }) => setEmergencyStop(active, reason),
    onSuccess: (s) => {
      qc.setQueryData(estopKey, s)
      qc.invalidateQueries({ queryKey: ['launch'] })
      toast[s.active ? 'error' : 'success'](
        s.active ? 'Emergency stop is ON: all target traffic halted' : 'Emergency stop lifted. Paused runs stay paused until you resume them.',
      )
      onDone?.()
    },
    onError: (err: Error) => toast.error(`Emergency stop failed: ${err.message}`),
  })
}

// Header button: asks for confirmation (and an optional reason) before stopping everything.
export function EmergencyStopButton() {
  const stop = useEmergencyStop()
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  const change = useSetEmergencyStop(() => {
    setOpen(false)
    setReason('')
  })
  if (stop.data?.active) return null

  return (
    <>
      <Button
        size="sm"
        variant="outline"
        className="gap-1.5 border-rose-500/50 text-rose-600 hover:bg-rose-500/10 dark:text-rose-400"
        onClick={() => setOpen(true)}
        aria-label="Emergency stop"
      >
        <OctagonX className="size-4" />
        <span className="hidden md:inline">Stop all</span>
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              change.mutate({ active: true, reason: reason.trim() })
            }}
          >
            <DialogHeader>
              <DialogTitle>Emergency stop</DialogTitle>
              <DialogDescription>
                Halts all target-facing work at once: the recording proxy refuses every request, agents can no longer start
                intents or probes (they can still save their notes), no new runs start, and the launcher pauses every run box
                and the shared runner. Tools that bypass the proxy (nmap, dig) stop when their box is paused.
              </DialogDescription>
            </DialogHeader>
            <Textarea
              placeholder="Why (optional; shown to agents)"
              value={reason}
              maxLength={300}
              onChange={(e) => setReason(e.target.value)}
            />
            <DialogFooter>
              <Button type="button" variant="ghost" onClick={() => setOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" variant="destructive" disabled={change.isPending}>
                <OctagonX />
                Stop everything
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  )
}

// Banner on every page while the stop is on, with the way to lift it.
export function EmergencyStopBanner() {
  const stop = useEmergencyStop()
  const change = useSetEmergencyStop()
  const s = stop.data
  if (!s?.active) return null
  return (
    <div
      role="alert"
      className="no-print flex flex-wrap items-center justify-center gap-3 border-b border-rose-500/40 bg-rose-600 px-4 py-2 text-sm font-medium text-white"
    >
      <OctagonX className="h-4 w-4" />
      <span>
        EMERGENCY STOP is on{s.reason ? `: ${s.reason}` : ''}. All target traffic is refused.
      </span>
      {s.since && (
        <span className="text-xs opacity-80" title={s.since}>
          since {timeAgo(s.since)}
          {s.by ? ` (${s.by})` : ''}
        </span>
      )}
      <Button
        size="xs"
        variant="outline"
        className="border-white/60 bg-transparent text-white hover:bg-white/15"
        disabled={change.isPending}
        onClick={() => {
          if (window.confirm('Lift the emergency stop? Paused runs stay paused until you resume them one by one.')) {
            change.mutate({ active: false })
          }
        }}
      >
        <Play />
        Lift stop
      </Button>
    </div>
  )
}
