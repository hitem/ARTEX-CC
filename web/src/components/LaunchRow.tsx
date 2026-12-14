// One browser-started run as a row (fork addition): live indicator, status, time, model, live
// stats, pause / resume, stop and rerun. Stop and rerun ask "are you sure" first. Used by the
// engagement's Agent runs card (LaunchPanel) and a finding's work panel (findings/FindingWork).
import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2, Pause, Play, RotateCcw, Square } from 'lucide-react'
import {
  AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from './ui/alert-dialog'
import { Badge, type BadgeVariant } from './ui/badge'
import { Button } from './ui/button'
import { pauseLaunch, resumeLaunch, stopLaunch, type LaunchRequest } from '../lib/api/launch'
import { getRunDetail } from '../lib/api/overview'
import { cn } from '../lib/utils'

export const statusVariant: Record<LaunchRequest['status'], BadgeVariant> = {
  queued: 'info',
  starting: 'medium',
  running: 'get',
  paused: 'medium',
  stopping: 'medium',
  done: 'secondary',
  failed: 'critical',
  cancelled: 'secondary',
}

export const LIVE = ['queued', 'starting', 'running', 'paused', 'stopping']

export function useNow(active: boolean) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [active])
  return now
}

export function elapsed(fromIso: string, now: number) {
  const s = Math.max(0, Math.round((now - new Date(fromIso).getTime()) / 1000))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  return h ? `${h}h ${m}m` : `${m}m ${String(s % 60).padStart(2, '0')}s`
}

/** The live indicator: what the run is doing right now. */
export function Indicator({ status }: { status: LaunchRequest['status'] }) {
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

export function RunStats({ run, live }: { run: string; live: boolean }) {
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

/** A yes/no question before something that cannot be undone. */
export function Confirm({ open, onOpenChange, title, body, yes, pending, error, onYes }: {
  open: boolean
  onOpenChange: (o: boolean) => void
  title: string
  body: string
  yes: string
  pending?: boolean
  error?: unknown
  onYes: () => void
}) {
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent onClick={e => e.stopPropagation()}>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{body}</AlertDialogDescription>
        </AlertDialogHeader>
        {error ? <p className="text-sm text-destructive">{(error as Error).message}</p> : null}
        <AlertDialogFooter>
          <AlertDialogCancel>No</AlertDialogCancel>
          <Button disabled={pending} onClick={onYes}>{pending ? 'Working…' : yes}</Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

const PURPOSE: Record<string, string> = { retest: 'retest', ask: 'question', disprove: 'disprove' }

export function LaunchRow({ r, now, onRerun, rerunText }: {
  r: LaunchRequest
  now: number
  /** Start the same run again; the row asks first. Left out: no rerun button. */
  onRerun?: () => Promise<unknown>
  rerunText?: string
}) {
  const qc = useQueryClient()
  const [ask, setAsk] = useState<'stop' | 'rerun' | null>(null)
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['launches'] })
    qc.invalidateQueries({ queryKey: ['finding-notes'] })
  }
  const act = useMutation({
    mutationFn: (what: 'pause' | 'resume' | 'stop') => (what === 'pause' ? pauseLaunch(r.id) : what === 'resume' ? resumeLaunch(r.id) : stopLaunch(r.id)),
    onSuccess: () => {
      setAsk(null)
      refresh()
    },
  })
  const rerun = useMutation({
    mutationFn: () => onRerun!(),
    onSuccess: () => {
      setAsk(null)
      refresh()
    },
  })
  const isLive = LIVE.includes(r.status)
  const busy = act.isPending || !!r.want
  const findings = r.finding_ids ?? []
  return (
    <div className={cn('flex flex-wrap items-center gap-2 border-b border-border pb-2 text-sm last:border-0', isLive && 'rounded-md bg-muted/30 p-2')}>
      <Indicator status={r.status} />
      <Badge variant={statusVariant[r.status]}>{r.want ? `${r.want === 'pause' ? 'pausing' : 'resuming'}` : r.status}</Badge>
      {r.purpose && (
        <Badge variant="outline">
          {PURPOSE[r.purpose] ?? r.purpose}
          {findings.length > 0 && ` #${findings.join(', #')}`}
        </Badge>
      )}
      {r.auto_disprove && (
        <Badge variant="outline" title="When this run is done, a Disprove run is queued for its findings">
          then disprove
        </Badge>
      )}
      <span className="text-muted-foreground">
        {isLive ? elapsed(r.created, now) : new Date(r.created).toLocaleString()}
        {isLive && ` of ${r.minutes}m`}
      </span>
      {r.profile_name && <Badge variant="outline">{r.profile_name}</Badge>}
      {r.run && <code className="text-xs">{r.run}</code>}
      <span className="ml-auto flex gap-1">
        {r.status === 'running' && (
          <Button size="icon-xs" variant="outline" title="Pause" aria-label="Pause" disabled={busy} onClick={() => act.mutate('pause')}>
            <Pause />
          </Button>
        )}
        {r.status === 'paused' && (
          <Button size="icon-xs" variant="outline" title="Resume" aria-label="Resume" disabled={busy} onClick={() => act.mutate('resume')}>
            <Play />
          </Button>
        )}
        {['queued', 'starting', 'running', 'paused'].includes(r.status) && (
          <Button size="icon-xs" variant="destructive" title="Stop" aria-label="Stop" disabled={act.isPending} onClick={() => setAsk('stop')}>
            <Square />
          </Button>
        )}
        {onRerun && !isLive && (
          <Button size="icon-xs" variant="outline" title="Run again" aria-label="Run again" onClick={() => setAsk('rerun')}>
            <RotateCcw />
          </Button>
        )}
      </span>
      {r.run && (isLive || r.status === 'done') && <RunStats run={r.run} live={isLive} />}
      {r.message && <span className="w-full text-xs text-muted-foreground">{r.message}</span>}
      {act.error && !ask && <span className="w-full text-xs text-destructive">{(act.error as Error).message}</span>}
      <Confirm
        open={ask === 'stop'}
        onOpenChange={o => { if (!o) { setAsk(null); act.reset() } }}
        title="Stop this run?"
        body={`The agent is stopped and the run box is collected and deleted. Work it has not posted yet is lost.${r.run ? ` Run ${r.run}.` : ''}`}
        yes="Yes, stop it"
        pending={act.isPending}
        error={act.error}
        onYes={() => act.mutate('stop')}
      />
      {onRerun && (
        <Confirm
          open={ask === 'rerun'}
          onOpenChange={o => { if (!o) { setAsk(null); rerun.reset() } }}
          title="Run this again?"
          body={rerunText ?? `Same settings as before: ${r.profile_name || 'the same model'}, ${r.minutes} minutes. It sends new traffic to the targets.`}
          yes="Yes, run again"
          pending={rerun.isPending}
          error={rerun.error}
          onYes={() => rerun.mutate()}
        />
      )}
    </div>
  )
}
