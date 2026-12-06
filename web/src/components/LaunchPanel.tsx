// Runs of one engagement started from the browser (fork addition, api/launch.go): start one with
// the engagement's model, follow its status, stop it. The launcher container does the work.
import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Play, Square } from 'lucide-react'
import { Badge, type BadgeVariant } from './ui/badge'
import { Button } from './ui/button'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'
import { Input } from './ui/input'
import { Textarea } from './ui/textarea'
import { listLaunches, startLaunch, stopLaunch, type LaunchRequest } from '../lib/api/launch'

const statusVariant: Record<LaunchRequest['status'], BadgeVariant> = {
  queued: 'info',
  starting: 'medium',
  running: 'get',
  stopping: 'medium',
  done: 'secondary',
  failed: 'critical',
  cancelled: 'secondary',
}

export function LaunchPanel({ taskId }: { taskId: number }) {
  const qc = useQueryClient()
  const { data } = useQuery({ queryKey: ['launches', taskId], queryFn: () => listLaunches(taskId), refetchInterval: 4000 })
  const [open, setOpen] = useState(false)
  const [instructions, setInstructions] = useState('')
  const [minutes, setMinutes] = useState(60)
  const refresh = () => qc.invalidateQueries({ queryKey: ['launches', taskId] })
  const start = useMutation({
    mutationFn: () => startLaunch({ task_id: taskId, instructions: instructions.trim() || undefined, minutes }),
    onSuccess: () => {
      setOpen(false)
      setInstructions('')
      refresh()
    },
  })
  const stop = useMutation({ mutationFn: stopLaunch, onSuccess: refresh })
  const reqs = data?.requests ?? []
  const live = reqs.some(r => ['queued', 'starting', 'running', 'stopping'].includes(r.status))

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
        <CardTitle className="text-base">Agent runs</CardTitle>
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          {data && (
            <span className={data.launcher_online ? 'text-emerald-500' : 'text-amber-500'}>
              launcher {data.launcher_online ? 'online' : data.launcher_configured ? 'offline' : 'not set up'}
            </span>
          )}
          <Button size="sm" variant="outline" disabled={live} onClick={() => setOpen(o => !o)}>
            <Play /> Start a run
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {open && (
          <div className="space-y-2 rounded-md border border-border p-3">
            <Textarea
              rows={3}
              aria-label="Instructions for this run"
              placeholder="What should the agent do this time? Empty: test the engagement's goals and scope."
              value={instructions}
              onChange={e => setInstructions(e.target.value)}
            />
            <div className="flex items-center gap-2 text-sm">
              <span>Time limit</span>
              <Input className="w-24" type="number" min={5} max={480} value={minutes} onChange={e => setMinutes(Number(e.target.value))} />
              <span>minutes</span>
              <Button size="sm" disabled={start.isPending} onClick={() => start.mutate()}>
                {start.isPending ? 'Queuing…' : 'Start'}
              </Button>
            </div>
            {start.error && <p className="text-sm text-destructive">{(start.error as Error).message}</p>}
          </div>
        )}
        {reqs.length === 0 ? (
          <p className="text-sm text-muted-foreground">No runs yet.</p>
        ) : (
          reqs.slice(0, 8).map(r => (
            <div key={r.id} className="flex flex-wrap items-center gap-2 border-b border-border pb-2 text-sm last:border-0">
              <Badge variant={statusVariant[r.status]}>{r.status}</Badge>
              <span className="text-muted-foreground">{new Date(r.created).toLocaleString()}</span>
              {r.profile_name && <Badge variant="outline">{r.profile_name}</Badge>}
              {r.run && <code className="text-xs">{r.run}</code>}
              {['queued', 'starting', 'running'].includes(r.status) && (
                <Button size="xs" variant="destructive" disabled={stop.isPending} onClick={() => stop.mutate(r.id)}>
                  <Square /> Stop
                </Button>
              )}
              {r.message && <span className="w-full text-xs text-muted-foreground">{r.message}</span>}
            </div>
          ))
        )}
      </CardContent>
    </Card>
  )
}
