// Runs of one engagement started from the browser (fork addition, api/launch.go): start one, see
// that it is going (live indicator, time, requests, commands, latest step), pause, resume, stop.
// The launcher container does the work.
import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2, Pause, Play, Square } from 'lucide-react'
import { Badge, type BadgeVariant } from './ui/badge'
import { Button } from './ui/button'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'
import { Input } from './ui/input'
import { Textarea } from './ui/textarea'
import { listLaunches, pauseLaunch, resumeLaunch, startLaunch, stopLaunch, type LaunchRequest } from '../lib/api/launch'
import { RerunButton } from './RerunButton'
import { getRunDetail } from '../lib/api/overview'
import { cn } from '../lib/utils'

const statusVariant: Record<LaunchRequest['status'], BadgeVariant> = {
  queued: 'info',
  starting: 'medium',
  running: 'get',
  paused: 'medium',
  stopping: 'medium',
  done: 'secondary',
  failed: 'critical',
  cancelled: 'secondary',
}

const LIVE = ['queued', 'starting', 'running', 'paused', 'stopping']

function useNow(active: boolean) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [active])
  return now
}

function elapsed(fromIso: string, now: number) {
  const s = Math.max(0, Math.round((now - new Date(fromIso).getTime()) / 1000))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  return h ? `${h}h ${m}m` : `${m}m ${String(s % 60).padStart(2, '0')}s`
}

/** The live indicator: what the run is doing right now. */
function Indicator({ status }: { status: LaunchRequest['status'] }) {
  if (status === 'running')
    return (
      <span className="relative flex size-2.5" aria-label="running">
        <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-75" />
        <span className="relative inline-flex size-2.5 rounded-full bg-emerald-500" />
      </span>
    )
  if (status === 'paused') return <Pause className="size-3.5 text-amber-500" aria-label="paused" />
  if (status === 'queued' || status === 'starting' || status === 'stopping')
    return <Loader2 className="size-3.5 animate-spin text-muted-foreground" aria-label={status} />
  return null
}

function RunStats({ run, live }: { run: string; live: boolean }) {
  const { data } = useQuery({ queryKey: ['launch-run', run], queryFn: () => getRunDetail(run), refetchInterval: live ? 5000 : false })
  if (!data) return null
  const acts = data.activity ?? []
  const requests = (data.hosts ?? []).reduce((s, h) => s + h.requests, 0)
  const commands = acts.filter(a => a.kind === 'command').length
  const findings = acts.filter(a => a.tool === 'report_finding' || a.summary?.startsWith('report_finding')).length
  const latest = acts.find(a => a.kind !== 'agent')
  return (
    <div className="flex w-full flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
      <span>{requests} requests</span>
      <span>{commands} commands</span>
      <span>{(data.hosts ?? []).length} hosts</span>
      {findings > 0 && <span className="text-rose-500">{findings} findings reported</span>}
      {latest && (
        <span className="min-w-0 flex-1 truncate font-mono" title={latest.summary}>
          latest: {latest.tool} {latest.summary}
        </span>
      )}
    </div>
  )
}

export function LaunchPanel({ taskId }: { taskId: number }) {
  const qc = useQueryClient()
  const { data } = useQuery({ queryKey: ['launches', taskId], queryFn: () => listLaunches(taskId), refetchInterval: 3000 })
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
  const act = useMutation({
    mutationFn: ({ id, what }: { id: string; what: 'pause' | 'resume' | 'stop' }) =>
      what === 'pause' ? pauseLaunch(id) : what === 'resume' ? resumeLaunch(id) : stopLaunch(id),
    onSuccess: refresh,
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
            {start.error && <p className="text-sm text-destructive">{(start.error as Error).message}</p>}
          </div>
        )}
        {act.error && <p className="text-sm text-destructive">{(act.error as Error).message}</p>}
        {reqs.length === 0 ? (
          <p className="text-sm text-muted-foreground">No runs yet.</p>
        ) : (
          reqs.slice(0, 8).map(r => {
            const isLive = LIVE.includes(r.status)
            const busy = act.isPending || !!r.want
            return (
              <div key={r.id} className={cn('flex flex-wrap items-center gap-2 border-b border-border pb-2 text-sm last:border-0', isLive && 'rounded-md bg-muted/30 p-2')}>
                <Indicator status={r.status} />
                <Badge variant={statusVariant[r.status]}>{r.want ? `${r.want === 'pause' ? 'pausing' : 'resuming'}` : r.status}</Badge>
                <span className="text-muted-foreground">
                  {isLive ? elapsed(r.created, now) : new Date(r.created).toLocaleString()}
                  {isLive && ` of ${r.minutes}m`}
                </span>
                {r.profile_name && <Badge variant="outline">{r.profile_name}</Badge>}
                {r.run && <code className="text-xs">{r.run}</code>}
                <span className="ml-auto flex gap-1">
                  {r.status === 'running' && (
                    <Button size="icon-xs" variant="outline" title="Pause" aria-label="Pause" disabled={busy} onClick={() => act.mutate({ id: r.id, what: 'pause' })}>
                      <Pause />
                    </Button>
                  )}
                  {r.status === 'paused' && (
                    <Button size="icon-xs" variant="outline" title="Resume" aria-label="Resume" disabled={busy} onClick={() => act.mutate({ id: r.id, what: 'resume' })}>
                      <Play />
                    </Button>
                  )}
                  {['queued', 'starting', 'running', 'paused'].includes(r.status) && (
                    <Button size="icon-xs" variant="destructive" title="Stop" aria-label="Stop" disabled={act.isPending} onClick={() => act.mutate({ id: r.id, what: 'stop' })}>
                      <Square />
                    </Button>
                  )}
                </span>
                {r.run && (isLive || r.status === 'done') && <RunStats run={r.run} live={isLive} />}
                {r.message && <span className="w-full text-xs text-muted-foreground">{r.message}</span>}
              </div>
            )
          })
        )}
      </CardContent>
    </Card>
  )
}
