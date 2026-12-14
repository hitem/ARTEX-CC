// Run an engagement again with the settings of its last run (fork addition), after a yes/no.
import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { RotateCcw } from 'lucide-react'
import {
  AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from './ui/alert-dialog'
import { Button } from './ui/button'
import { startLaunch, type LaunchRequest } from '../lib/api/launch'
import { cn } from '../lib/utils'

export function RerunButton({ taskId, name, last, disabled, compact = false }: {
  taskId: number; name?: string; last?: LaunchRequest; disabled?: boolean; compact?: boolean
}) {
  const qc = useQueryClient()
  const [open, setOpen] = useState(false)
  const run = useMutation({
    mutationFn: () => startLaunch(last
      ? { task_id: taskId, profile_id: last.profile_id, instructions: last.instructions, minutes: last.minutes, max_commands: last.max_commands, max_turns: last.max_turns, auto_disprove: last.auto_disprove }
      : { task_id: taskId }),
    onSuccess: () => {
      setOpen(false)
      qc.invalidateQueries({ queryKey: ['launches'] })
      qc.invalidateQueries({ queryKey: ['overview'] })
    },
  })
  const label = `Run engagement ${taskId} again`
  return (
    <>
      {compact ? (
        <button
          className={cn('rounded p-0.5 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-30')}
          title={disabled ? 'A run is going' : 'Run again'}
          aria-label={label}
          disabled={disabled}
          onClick={e => {
            e.stopPropagation()
            setOpen(true)
          }}
        >
          <RotateCcw className="size-3.5" />
        </button>
      ) : (
        <Button size="sm" variant="outline" disabled={disabled} onClick={() => setOpen(true)} aria-label={label} title={disabled ? 'A run is going' : undefined}>
          <RotateCcw /> Rerun
        </Button>
      )}
      <AlertDialog open={open} onOpenChange={o => { setOpen(o); if (!o) run.reset() }}>
        <AlertDialogContent onClick={e => e.stopPropagation()}>
          <AlertDialogHeader>
            <AlertDialogTitle>Run #{taskId}{name ? ` ${name}` : ''} again?</AlertDialogTitle>
            <AlertDialogDescription>
              {last
                ? `Same settings as the last run: ${last.profile_name || 'its model'}, ${last.minutes} minutes, up to ${last.max_commands} commands. It tests the approved scope again and sends new traffic to the targets.`
                : 'A full pentest of the approved scope with the engagement’s model. It sends traffic to the targets.'}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {run.error && <p className="text-sm text-destructive">{(run.error as Error).message}</p>}
          <AlertDialogFooter>
            <AlertDialogCancel>No</AlertDialogCancel>
            <Button disabled={run.isPending} onClick={() => run.mutate()}>{run.isPending ? 'Queuing…' : 'Yes, run again'}</Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
