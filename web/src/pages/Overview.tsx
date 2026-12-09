// Overview (fork addition): every engagement at a glance, then one engagement, then one run.
// Data: /api/overview and /api/overview/run (api/runs.go). Requests come from the recording
// proxy's tags (traffic/tags.go); commands, files and installs from the activity log, which the
// agents' hooks and tooling/run/run.sh fill.
import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useLocation, useNavigate } from 'react-router-dom'
import { Box, ChevronLeft, ChevronRight, FileText, FlaskConical, Globe, LayoutDashboard, Layers, PackagePlus, PenLine, Terminal, Wrench } from 'lucide-react'
import { Badge } from '../components/ui/badge'
import { DetailPanel, duration, mergeTools, n, NumCell, RunPanel, sameDetail, Stat, ToolList, when, type Detail } from '../components/ActivityDetail'
import { EngagementActivity, type ActivityTab } from '../components/EngagementActivity'
import { LaunchPanel } from '../components/LaunchPanel'
import { PoCList } from '../components/PoCList'
import { RerunButton } from '../components/RerunButton'
import { SeverityCounts } from '../components/SeverityCounts'
import { listLaunches, type LaunchRequest } from '../lib/api/launch'
import { Card, CardContent, CardHeader, CardTitle } from '../components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../components/ui/table'
import { getOverview } from '../lib/api/overview'
import { setSelectedTask, withTask } from '../lib/engagement'
import { cn } from '../lib/utils'

const PAGE = 15
const RUN_PAGE = 25

export default function Overview() {
  const navigate = useNavigate()
  const location = useLocation()
  const q = useQuery({ queryKey: ['overview'], queryFn: getOverview, refetchInterval: 15_000 })
  const [eng, setEng] = useState<number | null>(null)
  const [engTab, setEngTab] = useState<ActivityTab>('findings')
  const [page, setPage] = useState(0)
  const selRef = useRef<HTMLDivElement>(null)
  const [runId, setRunId] = useState<string | null>(null)
  const [runPage, setRunPage] = useState(0)
  const [showTestRuns, setShowTestRuns] = useState(false)
  const [detail, setDetail] = useState<Detail | null>(null)
  const [pocsOpen, setPocsOpen] = useState(false)
  const show = (d: Detail) => {
    setPocsOpen(false)
    setDetail(cur => (sameDetail(cur, d) ? null : d))
  }

  const engagements = useMemo(() => q.data?.engagements ?? [], [q.data])
  const runs = useMemo(() => q.data?.runs ?? [], [q.data])
  const names = useMemo(() => new Map(engagements.map(e => [e.task_id, e.name])), [engagements])
  const shown = eng === null ? engagements : engagements.filter(e => e.task_id === eng)
  const shownRuns = eng === null ? runs : runs.filter(r => r.task_id === eng)
  const tools = mergeTools(shown)
  const sum = (k: string) => shown.reduce((s, e) => s + (e.activity?.[k] ?? 0), 0)
  const pocs = shown.reduce((s, e) => s + (e.pocs ?? 0), 0)
  const pocsMissing = shown.reduce((s, e) => s + (e.pocs_missing ?? 0), 0)
  const requests = eng === null ? q.data?.totals.requests ?? 0 : shown.reduce((s, e) => s + e.requests, 0)
  const selectedRun = shownRuns.find(r => r.run === runId)
  // Test runs: on the startup engagement (setup and self-tests), or finished without doing anything.
  const isTestRun = (r: (typeof runs)[number]) =>
    r.task_id === q.data?.startup_task_id || (!!r.stopped && !r.requests && !r.files && !r.installs)
  const testRuns = shownRuns.filter(isTestRun).length
  const listedRuns = showTestRuns ? shownRuns : shownRuns.filter(r => !isTestRun(r))
  const runPages = Math.max(1, Math.ceil(listedRuns.length / RUN_PAGE))
  const pageRuns = listedRuns.slice(Math.min(runPage, runPages - 1) * RUN_PAGE, Math.min(runPage, runPages - 1) * RUN_PAGE + RUN_PAGE)

  const launches = useQuery({ queryKey: ['launches', 'all'], queryFn: () => listLaunches(), refetchInterval: 10_000 })
  const lastLaunch = useMemo(() => {
    const m = new Map<number, LaunchRequest>()
    for (const r of launches.data?.requests ?? []) if (!m.has(r.task_id)) m.set(r.task_id, r)
    return m
  }, [launches.data])
  const liveTasks = useMemo(
    () => new Set((launches.data?.requests ?? []).filter(r => ['queued', 'starting', 'running', 'paused', 'stopping'].includes(r.status)).map(r => r.task_id)),
    [launches.data],
  )
  const pages = Math.max(1, Math.ceil(engagements.length / PAGE))
  const pageEngs = engagements.slice(page * PAGE, page * PAGE + PAGE)
  const selected = eng === null ? undefined : engagements.find(e => e.task_id === eng)
  const select = (id: number | null, tab: ActivityTab = 'findings') => {
    setEng(id)
    setEngTab(tab)
    setRunId(null)
    setDetail(null)
    setPocsOpen(false)
  }
  useEffect(() => {
    if (eng !== null) selRef.current?.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' })
  }, [eng, engTab])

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
            <button className="rounded border px-3 py-1 text-sm hover:bg-muted" onClick={() => select(null)}>All engagements</button>
            <button className="rounded border px-3 py-1 text-sm hover:bg-muted" onClick={() => openDashboard(eng)}>Open its dashboard</button>
          </div>
        )}
      </div>

      <div className="grid grid-cols-2 gap-4 md:grid-cols-4 xl:grid-cols-8">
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
        <Stat icon={FlaskConical} title="PoCs" value={n(pocs)} hint={pocsMissing ? `${n(pocsMissing)} finding(s) without one` : 'every open finding has one'}
          onClick={() => {
            setDetail(null)
            setPocsOpen(o => !o)
          }} active={pocsOpen} />
      </div>

      {pocsOpen && (
        <Card>
          <CardHeader className="flex flex-row items-center justify-between">
            <CardTitle>
              PoCs
              <span className="ml-2 text-sm font-normal text-muted-foreground">{eng === null ? 'all engagements' : `#${eng} ${names.get(eng) ?? ''}`}</span>
            </CardTitle>
            <button className="rounded border px-3 py-1 text-sm hover:bg-muted" onClick={() => setPocsOpen(false)}>Close</button>
          </CardHeader>
          <CardContent>
            <PoCList taskId={eng} />
          </CardContent>
        </Card>
      )}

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
                <TableHead>Engagement</TableHead><TableHead>Status</TableHead><TableHead className="text-right">Findings</TableHead><TableHead className="text-right">PoCs</TableHead>
                <TableHead className="text-right">Requests</TableHead><TableHead className="text-right">Errors</TableHead>
                <TableHead className="text-right">Commands</TableHead><TableHead className="text-right">Reads</TableHead>
                <TableHead className="text-right">Writes</TableHead><TableHead className="text-right">Installs</TableHead>
                <TableHead className="text-right">Runs</TableHead><TableHead>Last activity</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {pageEngs.map(e => (
                <TableRow
                  key={e.task_id}
                  className={cn('cursor-pointer', eng === e.task_id && 'bg-muted')}
                  onClick={() => select(eng === e.task_id ? null : e.task_id)}
                  title={eng === e.task_id ? 'Show all engagements again' : 'Show this engagement below'}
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
                    <span className="mr-1 inline-block align-middle">
                      <RerunButton compact taskId={e.task_id} name={e.name} last={lastLaunch.get(e.task_id)} disabled={liveTasks.has(e.task_id)} />
                    </span>
                    #{e.task_id} {e.name}
                    {q.data?.active_task_id === e.task_id && <Badge variant="get" className="ml-2">active</Badge>}
                  </TableCell>
                  <TableCell><Badge variant="outline">{e.status || '—'}</Badge></TableCell>
                  <TableCell className="text-right tabular-nums">
                    {e.findings ? (
                      <button
                        className="rounded px-1 underline-offset-2 hover:underline"
                        title="Open this engagement's findings"
                        onClick={ev => {
                          ev.stopPropagation()
                          setSelectedTask(e.task_id)
                          navigate(withTask('/findings', location.search, e.task_id))
                        }}
                      >
                        <SeverityCounts counts={e.severity} />
                      </button>
                    ) : (
                      <SeverityCounts counts={e.severity} />
                    )}
                  </TableCell>
                  <NumCell value={e.pocs} onClick={() => select(e.task_id, 'pocs')} />
                  <NumCell value={e.requests} onClick={() => select(e.task_id, 'requests')} />
                  <TableCell className="text-right tabular-nums">{n(e.errors)}</TableCell>
                  <NumCell value={e.activity?.command} onClick={() => select(e.task_id, 'command')} />
                  <NumCell value={e.activity?.file_read} onClick={() => select(e.task_id, 'file_read')} />
                  <NumCell value={(e.activity?.file_write ?? 0) + (e.activity?.file_edit ?? 0)} onClick={() => select(e.task_id, 'file_write')} />
                  <NumCell value={e.activity?.install} onClick={() => select(e.task_id, 'install')} />
                  <TableCell className="text-right tabular-nums">{n(e.runs)}</TableCell>
                  <TableCell className="text-xs text-muted-foreground">{when(e.last)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          {pages > 1 && (
            <nav className="mt-3 flex items-center justify-end gap-1 text-sm" aria-label="Engagement pages">
              <button className="rounded border p-1 hover:bg-muted disabled:opacity-40" disabled={page === 0} onClick={() => setPage(page - 1)} aria-label="Previous page">
                <ChevronLeft className="size-4" />
              </button>
              {Array.from({ length: pages }, (_, i) => (
                <button
                  key={i}
                  className={cn('min-w-8 rounded border px-2 py-0.5 hover:bg-muted', i === page && 'bg-primary/15 font-medium text-primary')}
                  aria-current={i === page ? 'page' : undefined}
                  onClick={() => setPage(i)}
                >
                  {i + 1}
                </button>
              ))}
              <button className="rounded border p-1 hover:bg-muted disabled:opacity-40" disabled={page >= pages - 1} onClick={() => setPage(page + 1)} aria-label="Next page">
                <ChevronRight className="size-4" />
              </button>
            </nav>
          )}
        </CardContent>
      </Card>

      {selected && (
        <div ref={selRef}>
          <Card>
            <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
              <CardTitle className="flex flex-wrap items-center gap-2">
                #{selected.task_id} {selected.name}
                <Badge variant="outline">{selected.status || '—'}</Badge>
                {q.data?.active_task_id === selected.task_id && <Badge variant="get">active</Badge>}
                <button
                  className="text-sm font-normal text-muted-foreground underline-offset-2 hover:underline"
                  onClick={() => {
                    setSelectedTask(selected.task_id)
                    navigate(withTask('/findings', location.search, selected.task_id))
                  }}
                >
                  <SeverityCounts counts={selected.severity} />
                </button>
              </CardTitle>
              <div className="flex gap-2">
                <RerunButton taskId={selected.task_id} name={selected.name} last={lastLaunch.get(selected.task_id)} disabled={liveTasks.has(selected.task_id)} />
                <button className="flex items-center gap-1 rounded border px-3 py-1 text-sm hover:bg-muted" onClick={() => openDashboard(selected.task_id)}>
                  <LayoutDashboard className="size-4" /> Open dashboard
                </button>
                <button className="rounded border px-3 py-1 text-sm hover:bg-muted" onClick={() => select(null)}>Close</button>
              </div>
            </CardHeader>
            <CardContent className="space-y-4">
              <LaunchPanel taskId={selected.task_id} />
              <EngagementActivity key={`${selected.task_id}:${engTab}`} taskId={selected.task_id} initialTab={engTab} compact />
            </CardContent>
          </Card>
        </div>
      )}

      {eng === null && (
      <div className="grid gap-6 lg:grid-cols-3">
        <Card className="lg:col-span-2">
          <CardHeader><CardTitle>Runs</CardTitle></CardHeader>
          <CardContent>
            {testRuns > 0 && (
              <label className="mb-2 flex items-center gap-1 text-xs text-muted-foreground">
                <input type="checkbox" checked={showTestRuns} onChange={e => { setShowTestRuns(e.target.checked); setRunPage(0) }} />
                show {testRuns} test and empty run{testRuns > 1 ? 's' : ''} (startup engagement, or nothing recorded)
              </label>
            )}
            {listedRuns.length === 0 ? (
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
                  {pageRuns.map(r => (
                    <TableRow key={r.run} className={cn('cursor-pointer', runId === r.run && 'bg-muted', isTestRun(r) && 'opacity-60')} onClick={() => setRunId(runId === r.run ? null : r.run)}>
                      <TableCell className="font-mono text-xs">
                        {r.run}
                        {!r.stopped && <Badge variant="get" className="ml-2">running</Badge>}
                      </TableCell>
                      <TableCell className="max-w-[12rem] truncate text-xs">{names.get(r.task_id) ?? ''} <span className="text-muted-foreground">#{r.task_id}</span></TableCell>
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
            {runPages > 1 && (
              <nav className="mt-3 flex items-center justify-end gap-1 text-sm" aria-label="Run pages">
                <span className="mr-2 text-xs text-muted-foreground">{listedRuns.length} runs</span>
                <button className="rounded border p-1 hover:bg-muted disabled:opacity-40" disabled={runPage === 0} onClick={() => setRunPage(runPage - 1)} aria-label="Previous runs">
                  <ChevronLeft className="size-4" />
                </button>
                <span className="px-2 text-xs tabular-nums">{Math.min(runPage, runPages - 1) + 1} / {runPages}</span>
                <button className="rounded border p-1 hover:bg-muted disabled:opacity-40" disabled={runPage >= runPages - 1} onClick={() => setRunPage(runPage + 1)} aria-label="Next runs">
                  <ChevronRight className="size-4" />
                </button>
              </nav>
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
      )}

      {eng === null && selectedRun && <RunPanel run={selectedRun} engagementName={names.get(selectedRun.task_id) ?? `#${selectedRun.task_id}`} />}
    </div>
  )
}
