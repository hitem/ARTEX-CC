// Runs of one engagement started from the browser (fork addition, api/launch.go): start one, see
// that it is going (live indicator, time, requests, commands, latest step), pause, resume, stop.
// The launcher container does the work.
import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Play } from 'lucide-react'
import { Button } from './ui/button'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'
import { Input } from './ui/input'
import { Textarea } from './ui/textarea'
import { AUTO_DISPROVE_HINT, AUTO_DISPROVE_LABEL, listLaunches, startLaunch } from '../lib/api/launch'
import { Indicator, LaunchRow, LIVE, useNow } from './LaunchRow'
import { RerunButton } from './RerunButton'
import { cn } from '../lib/utils'

export function LaunchPanel({ taskId }: { taskId: number }) {
  const qc = useQueryClient()
  const { data } = useQuery({ queryKey: ['launches', taskId], queryFn: () => listLaunches(taskId), refetchInterval: 3000 })
  const [open, setOpen] = useState(false)
  const [instructions, setInstructions] = useState('')
  const [minutes, setMinutes] = useState(60)
  const [autoDisprove, setAutoDisprove] = useState(true)
  const refresh = () => qc.invalidateQueries({ queryKey: ['launches', taskId] })
  const start = useMutation({
    mutationFn: () => startLaunch({ task_id: taskId, instructions: instructions.trim() || undefined, minutes, auto_disprove: autoDisprove }),
    onSuccess: () => {
      setOpen(false)
      setInstructions('')
      refresh()
    },
  })
  const reqs = data?.requests ?? []
  const live = reqs.some(r => LIVE.includes(r.status))
  const now = useNow(live)

  return (
    <Card className={cn(live && 'border-emerald-500/40')}>
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
        <CardTitle className="flex items-center gap-2 text-base">
          Agent runs
          {live && <Indicator status={reqs.find(r => LIVE.includes(r.status))!.status} />}
        </CardTitle>
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          {data && (
            <span className={data.launcher_online ? 'text-emerald-500' : 'text-amber-500'}>
              launcher {data.launcher_online ? 'online' : data.launcher_configured ? 'offline' : 'not set up'}
            </span>
          )}
          {reqs.length > 0 && <RerunButton taskId={taskId} last={reqs[0]} disabled={live} />}
          <Button size="sm" variant="outline" disabled={live} onClick={() => setOpen(o => !o)} aria-label="Start a run">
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
              placeholder="What should the agent do this time? Empty: a full pentest of the engagement's goals and scope."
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
            <label className="flex items-start gap-2 text-sm" title={AUTO_DISPROVE_HINT}>
              <input type="checkbox" className="mt-0.5" checked={autoDisprove} onChange={e => setAutoDisprove(e.target.checked)} />
              <span>
                {AUTO_DISPROVE_LABEL}
                <span className="block text-xs text-muted-foreground">Adds up to 10 min + 5 min per finding; usually less.</span>
              </span>
            </label>
            {start.error && <p className="text-sm text-destructive">{(start.error as Error).message}</p>}
          </div>
        )}
        {reqs.length === 0 ? (
          <p className="text-sm text-muted-foreground">No runs yet.</p>
        ) : (
          reqs.slice(0, 8).map(r => <LaunchRow key={r.id} r={r} now={now} />)
        )}
      </CardContent>
    </Card>
  )
}
