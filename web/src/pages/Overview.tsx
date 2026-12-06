// Overview (fork addition): every engagement at a glance, then one engagement, then one run.
// Data: /api/overview and /api/overview/run (api/runs.go). Requests come from the recording
// proxy's tags (traffic/tags.go); commands, files and installs from the activity log, which the
// agents' hooks and tooling/run/run.sh fill.
import { Fragment, useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useLocation, useNavigate } from 'react-router-dom'
import { Box, FileText, Globe, LayoutDashboard, Layers, PackagePlus, PenLine, Terminal, Wrench } from 'lucide-react'
import { Badge } from '../components/ui/badge'
import { DetailPanel, mergeTools, n, NumCell, sameDetail, Stat, ToolList, when, type Detail } from '../components/ActivityDetail'
import { EngagementActivity } from '../components/EngagementActivity'
import { Card, CardContent, CardHeader, CardTitle } from '../components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../components/ui/table'
import { getOverview, getRunDetail, type OverviewRun } from '../lib/api/overview'
import { setSelectedTask, withTask } from '../lib/engagement'
import { cn } from '../lib/utils'

const KIND_LABEL: Record<string, string> = {
  command: 'command',
  file_read: 'read',
  file_write: 'write',
  file_edit: 'edit',
  mcp: 'artex',
  install: 'install',
  run: 'run',
  web: 'web',
  agent: 'agent',
}

function duration(start: string, stop?: string) {
  const a = new Date(start).getTime()
  const b = stop ? new Date(stop).getTime() : Date.now()
  if (Number.isNaN(a) || Number.isNaN(b)) return ''
  const m = Math.max(0, Math.round((b - a) / 60000))
  return m >= 60 ? `${Math.floor(m / 60)}h ${m % 60}m` : `${m}m`
}

function RunPanel({ run, engagementName }: { run: OverviewRun; engagementName: string }) {
  const detail = useQuery({ queryKey: ['overview-run', run.run], queryFn: () => getRunDetail(run.run), refetchInterval: run.stopped ? false : 10_000 })
  const acts = detail.data?.activity ?? []
  const hosts = detail.data?.hosts ?? []
  const files = acts.filter(a => a.kind?.startsWith('file_'))
  return (
    <Card>
      <CardHeader>
        <CardTitle>
          Run <span className="font-mono">{run.run}</span>
          <span className="ml-2 text-sm font-normal text-muted-foreground">
            {engagementName} · {when(run.started)} · {duration(run.started, run.stopped)} {run.stopped ? '' : '(running)'}
          </span>
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-6">
        {detail.isError && <div className="text-sm text-destructive">{String(detail.error)}</div>}
        <div className="grid gap-6 lg:grid-cols-2">
          <div>
            <div className="mb-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">Hosts ({hosts.length})</div>
            {hosts.length === 0 ? (
              <div className="text-sm text-muted-foreground">No recorded requests from this run.</div>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow><TableHead>Host</TableHead><TableHead className="text-right">Requests</TableHead><TableHead className="text-right">Errors</TableHead></TableRow>
                </TableHeader>
                <TableBody>
                  {hosts.map(h => (
                    <TableRow key={h.host}>
                      <TableCell className="font-mono text-xs">{h.host}</TableCell>
                      <TableCell className="text-right tabular-nums">{h.requests}</TableCell>
                      <TableCell className="text-right tabular-nums">{h.errors}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </div>
          <div>
            <div className="mb-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">Files read and written ({files.length})</div>
            {files.length === 0 ? (
              <div className="text-sm text-muted-foreground">No file access reported for this run.</div>
            ) : (
              <ul className="space-y-1 text-xs">
                {files.slice(0, 100).map(f => (
                  <li key={f.id} className="flex gap-2">
                    <Badge variant={f.kind === 'file_read' ? 'info' : 'medium'}>{KIND_LABEL[f.kind ?? ''] ?? f.kind}</Badge>
                    <span className="truncate font-mono" title={f.summary}>{f.summary}</span>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>
        <div>
          <div className="mb-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">Timeline ({acts.length})</div>
          <div className="max-h-96 overflow-auto rounded border">
            <Table>
              <TableHeader>
                <TableRow><TableHead className="w-44">Time</TableHead><TableHead className="w-20">Kind</TableHead><TableHead className="w-32">Tool</TableHead><TableHead>What</TableHead></TableRow>
              </TableHeader>
              <TableBody>
                {acts.map(a => (
                  <TableRow key={a.id} className={cn(a.is_error && 'text-destructive')}>
                    <TableCell className="text-xs text-muted-foreground">{when(a.created_at)}</TableCell>
                    <TableCell><Badge variant="outline">{KIND_LABEL[a.kind ?? ''] ?? a.kind}</Badge></TableCell>
                    <TableCell className="font-mono text-xs">{a.tool}</TableCell>
                    <TableCell className="max-w-xl truncate font-mono text-xs" title={a.detail || a.summary}>{a.summary}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </div>
      </CardContent>
    </Card>
  )
}

export default function Overview() {
  const navigate = useNavigate()
  const location = useLocation()
  const q = useQuery({ queryKey: ['overview'], queryFn: getOverview, refetchInterval: 15_000 })
  const [eng, setEng] = useState<number | null>(null)
  const [runId, setRunId] = useState<string | null>(null)
  const [detail, setDetail] = useState<Detail | null>(null)
  const show = (d: Detail) => setDetail(cur => (sameDetail(cur, d) ? null : d))

  const engagements = useMemo(() => q.data?.engagements ?? [], [q.data])
  const runs = useMemo(() => q.data?.runs ?? [], [q.data])
  const names = useMemo(() => new Map(engagements.map(e => [e.task_id, e.name])), [engagements])
  const shown = eng === null ? engagements : engagements.filter(e => e.task_id === eng)
  const shownRuns = eng === null ? runs : runs.filter(r => r.task_id === eng)
  const tools = mergeTools(shown)
  const sum = (k: string) => shown.reduce((s, e) => s + (e.activity?.[k] ?? 0), 0)
  const requests = eng === null ? q.data?.totals.requests ?? 0 : shown.reduce((s, e) => s + e.requests, 0)
  const selectedRun = shownRuns.find(r => r.run === runId)

  const openDashboard = (id: number) => {
    setSelectedTask(id)
    navigate(withTask('/', location.search, id))
  }

  if (q.isLoading) return <div className="p-6 text-sm text-muted-foreground">Loading overview…</div>
  if (q.isError) return <div className="p-6 text-sm text-destructive">Overview unavailable: {String(q.error)}</div>

  return (
    <div className="space-y-6 p-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="text-2xl font-semibold">Overview</h1>
          <p className="text-sm text-muted-foreground">
            {eng === null ? 'All engagements' : names.get(eng)} · runs, requests, tools, installs and file access
          </p>
        </div>
        {eng !== null && (
          <div className="flex gap-2">
            <button className="rounded border px-3 py-1 text-sm hover:bg-muted" onClick={() => { setEng(null); setRunId(null) }}>All engagements</button>
            <button className="rounded border px-3 py-1 text-sm hover:bg-muted" onClick={() => openDashboard(eng)}>Open its dashboard</button>
          </div>
        )}
      </div>

      <div className="grid grid-cols-2 gap-4 md:grid-cols-4 xl:grid-cols-7">
        <Stat icon={Layers} title="Engagements" value={n(shown.length)} />
        <Stat icon={Box} title="Runs" value={n(shownRuns.length)} hint={`${shownRuns.filter(r => !r.stopped).length} running`} />
        <Stat icon={Globe} title="Requests" value={n(requests)} hint={eng === null && q.data?.untagged_requests ? `${n(q.data.untagged_requests)} from before tagging` : undefined}
          onClick={() => show({ kind: 'requests', task: eng })} active={detail?.kind === 'requests' && !detail.tool} />
        <Stat icon={Terminal} title="Commands" value={n(sum('command'))} hint={`${n(sum('mcp'))} artex tool calls`}
          onClick={() => show({ kind: 'command', task: eng })} active={detail?.kind === 'command' && !detail.tool} />
        <Stat icon={FileText} title="Files read" value={n(sum('file_read'))}
          onClick={() => show({ kind: 'file_read', task: eng })} active={detail?.kind === 'file_read' && !detail.tool} />
        <Stat icon={PenLine} title="Files written" value={n(sum('file_write') + sum('file_edit'))}
          onClick={() => show({ kind: 'file_write', task: eng })} active={detail?.kind === 'file_write' && !detail.tool} />
        <Stat icon={PackagePlus} title="Installs" value={n(sum('install'))}
          onClick={() => show({ kind: 'install', task: eng })} active={detail?.kind === 'install' && !detail.tool} />
      </div>

      {detail && (
        <DetailPanel
          detail={detail}
          scopeName={detail.task ? `#${detail.task} ${names.get(detail.task) ?? ''}` : 'all engagements'}
          onClose={() => setDetail(null)}
        />
      )}

      <Card>
        <CardHeader><CardTitle>Engagements</CardTitle></CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Engagement</TableHead><TableHead>Status</TableHead><TableHead className="text-right">Findings</TableHead>
                <TableHead className="text-right">Requests</TableHead><TableHead className="text-right">Errors</TableHead>
                <TableHead className="text-right">Commands</TableHead><TableHead className="text-right">Reads</TableHead>
                <TableHead className="text-right">Writes</TableHead><TableHead className="text-right">Installs</TableHead>
                <TableHead className="text-right">Runs</TableHead><TableHead>Last activity</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {engagements.map(e => (
                <Fragment key={e.task_id}>
                <TableRow
                  className={cn('cursor-pointer', eng === e.task_id && 'bg-muted')}
                  onClick={() => { setEng(eng === e.task_id ? null : e.task_id); setRunId(null) }}
                  title={eng === e.task_id ? 'Show all engagements again' : 'Show this engagement here'}
                >
                  <TableCell className="max-w-xs truncate" title={e.name}>
                    <button
                      className="mr-1 rounded p-0.5 text-muted-foreground hover:bg-muted hover:text-foreground"
                      title="Open this engagement's dashboard"
                      aria-label={`Open the dashboard of engagement ${e.task_id}`}
                      onClick={ev => {
                        ev.stopPropagation()
                        openDashboard(e.task_id)
                      }}
                    >
                      <LayoutDashboard className="size-3.5" />
                    </button>
                    #{e.task_id} {e.name}
                    {q.data?.active_task_id === e.task_id && <Badge variant="get" className="ml-2">active</Badge>}
                  </TableCell>
                  <TableCell><Badge variant="outline">{e.status || '—'}</Badge></TableCell>
                  <TableCell className="text-right tabular-nums">
                    {e.findings ? (
                      <button
                        className="rounded px-1 font-semibold text-rose-500 underline-offset-2 hover:underline"
                        title="Open this engagement's findings"
                        onClick={ev => {
                          ev.stopPropagation()
                          setSelectedTask(e.task_id)
                          navigate(withTask('/findings', location.search, e.task_id))
                        }}
                      >
                        {n(e.findings)}
                      </button>
                    ) : (
                      n(e.findings)
                    )}
                  </TableCell>
                  <NumCell value={e.requests} onClick={() => show({ kind: 'requests', task: e.task_id })} />
                  <TableCell className="text-right tabular-nums">{n(e.errors)}</TableCell>
                  <NumCell value={e.activity?.command} onClick={() => show({ kind: 'command', task: e.task_id })} />
                  <NumCell value={e.activity?.file_read} onClick={() => show({ kind: 'file_read', task: e.task_id })} />
                  <NumCell value={(e.activity?.file_write ?? 0) + (e.activity?.file_edit ?? 0)} onClick={() => show({ kind: 'file_write', task: e.task_id })} />
                  <NumCell value={e.activity?.install} onClick={() => show({ kind: 'install', task: e.task_id })} />
                  <TableCell className="text-right tabular-nums">{n(e.runs)}</TableCell>
                  <TableCell className="text-xs text-muted-foreground">{when(e.last)}</TableCell>
                </TableRow>
                {eng === e.task_id && (
                  <TableRow className="hover:bg-transparent">
                    <TableCell colSpan={11} className="bg-muted/30 p-4 whitespace-normal">
                      <div className="mb-3 flex items-center justify-between gap-2">
                        <span className="text-sm text-muted-foreground">#{e.task_id} {e.name}: click a number for the list behind it</span>
                        <button className="flex items-center gap-1 rounded border px-3 py-1 text-sm hover:bg-muted" onClick={() => openDashboard(e.task_id)}>
                          <LayoutDashboard className="size-4" /> Open dashboard
                        </button>
                      </div>
                      <EngagementActivity taskId={e.task_id} compact />
                    </TableCell>
                  </TableRow>
                )}
                </Fragment>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      <div className="grid gap-6 lg:grid-cols-3">
        <Card className="lg:col-span-2">
          <CardHeader><CardTitle>Runs</CardTitle></CardHeader>
          <CardContent>
            {shownRuns.length === 0 ? (
              <div className="text-sm text-muted-foreground">No runs yet. Start one with New engagement (top bar) or from an engagement's dashboard.</div>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Run</TableHead><TableHead>Engagement</TableHead><TableHead>Started</TableHead><TableHead>Length</TableHead>
                    <TableHead className="text-right">Requests</TableHead><TableHead className="text-right">Hosts</TableHead>
                    <TableHead className="text-right">Installs</TableHead><TableHead className="text-right">Files</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {shownRuns.map(r => (
                    <TableRow key={r.run} className={cn('cursor-pointer', runId === r.run && 'bg-muted')} onClick={() => setRunId(runId === r.run ? null : r.run)}>
                      <TableCell className="font-mono text-xs">
                        {r.run}
                        {!r.stopped && <Badge variant="get" className="ml-2">running</Badge>}
                      </TableCell>
                      <TableCell className="max-w-[12rem] truncate text-xs">{names.get(r.task_id) ?? `#${r.task_id}`}</TableCell>
                      <TableCell className="text-xs text-muted-foreground">{when(r.started)}</TableCell>
                      <TableCell className="text-xs">{duration(r.started, r.stopped)}</TableCell>
                      <TableCell className="text-right tabular-nums">{n(r.requests)}</TableCell>
                      <TableCell className="text-right tabular-nums">{n(r.hosts)}</TableCell>
                      <TableCell className="text-right tabular-nums">{n(r.installs)}</TableCell>
                      <TableCell className="text-right tabular-nums">{n(r.files)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <div className="flex items-center gap-2"><Wrench className="h-4 w-4 text-muted-foreground" /><CardTitle>Tools used</CardTitle></div>
          </CardHeader>
          <CardContent className="space-y-5">
            {tools.length === 0 && <div className="text-sm text-muted-foreground">No tool activity recorded yet.</div>}
            <ToolList title="Commands" items={tools.filter(t => t.kind === 'command')} onPick={t => show({ kind: 'command', task: eng, tool: t.tool })} />
            <ToolList title="Installed" items={tools.filter(t => t.kind === 'install')} onPick={t => show({ kind: 'install', task: eng, tool: t.tool })} />
            <ToolList title="artex tools" items={tools.filter(t => t.kind === 'mcp')} onPick={t => show({ kind: 'mcp', task: eng, tool: t.tool })} />
          </CardContent>
        </Card>
      </div>

      {selectedRun && <RunPanel run={selectedRun} engagementName={names.get(selectedRun.task_id) ?? `#${selectedRun.task_id}`} />}
    </div>
  )
}
