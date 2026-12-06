// One engagement's activity (fork addition), as folder tabs: network, commands, files read and
// written, installs, artex tool calls, runs and tools. Each tab shows its count and the full
// list. On the engagement's dashboard (under the gauges) and under its row in the Overview.
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Box, Cpu, FileText, Globe, PackagePlus, PenLine, Shield, Terminal, Wrench, X } from 'lucide-react'
import { Badge } from './ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table'
import { DetailList, duration, n, RunPanel, ToolList, when } from './ActivityDetail'
import { getOverview, type DetailKind } from '../lib/api/overview'
import { cn } from '../lib/utils'

export type ActivityTab = DetailKind | 'runs' | 'tools'
type Tab = ActivityTab

export function EngagementActivity({ taskId, compact = false, initialTab = 'requests' }: { taskId: number; compact?: boolean; initialTab?: ActivityTab }) {
  const q = useQuery({ queryKey: ['overview'], queryFn: getOverview, refetchInterval: 15_000 })
  const [tab, setTab] = useState<Tab>(initialTab)
  const [tool, setTool] = useState<string | undefined>()
  const [runId, setRunId] = useState<string | null>(null)
  const e = q.data?.engagements?.find(x => x.task_id === taskId)
  if (!e) return null
  const act = e.activity ?? {}
  const tools = [...(e.tools ?? [])].sort((a, b) => b.count - a.count)
  const runs = (q.data?.runs ?? []).filter(r => r.task_id === taskId)
  const selectedRun = runs.find(r => r.run === runId)
  const pick = (t: Tab, toolName?: string) => {
    setTab(t)
    setTool(toolName)
  }

  const tabs: { id: Tab; label: string; icon: typeof Globe; count: number; hint?: string }[] = [
    { id: 'requests', label: 'Network', icon: Globe, count: e.requests, hint: `${n(e.hosts)} hosts, ${n(e.errors)} errors` },
    { id: 'command', label: 'Commands', icon: Terminal, count: act.command ?? 0 },
    { id: 'file_read', label: 'Files read', icon: FileText, count: act.file_read ?? 0 },
    { id: 'file_write', label: 'Files written', icon: PenLine, count: (act.file_write ?? 0) + (act.file_edit ?? 0) },
    { id: 'install', label: 'Installs', icon: PackagePlus, count: act.install ?? 0 },
    { id: 'mcp', label: 'artex calls', icon: Cpu, count: act.mcp ?? 0 },
    { id: 'runs', label: 'Runs', icon: Box, count: runs.length, hint: runs.some(r => !r.stopped) ? 'one running' : undefined },
    { id: 'tools', label: 'Tools', icon: Wrench, count: tools.length },
  ]
  const current = tabs.find(t => t.id === tab)

  return (
    <div className={cn(!compact && 'space-y-2')}>
      {!compact && (
        <div className="flex items-center justify-between">
          <h2 className="text-base font-semibold text-foreground">Activity</h2>
          <Link to={`/findings?task=${taskId}`} className="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
            <Shield className="size-3.5" /> {n(e.findings)} findings
          </Link>
        </div>
      )}
      <div className="flex flex-wrap items-end gap-1 border-b border-border" role="tablist" aria-label="Activity">
        {tabs.map(t => (
          <button
            key={t.id}
            role="tab"
            aria-selected={tab === t.id}
            onClick={() => pick(t.id)}
            className={cn(
              '-mb-px flex items-center gap-1.5 rounded-t-md border px-3 py-1.5 text-sm transition-colors',
              tab === t.id
                ? 'border-border border-b-background bg-background font-medium text-foreground'
                : 'border-transparent text-muted-foreground hover:bg-muted/50 hover:text-foreground',
            )}
          >
            <t.icon className="size-3.5" />
            {t.label}
            <span className={cn('rounded px-1.5 text-xs tabular-nums', tab === t.id ? 'bg-primary/15 text-primary' : 'bg-muted')}>{n(t.count)}</span>
          </button>
        ))}
      </div>
      <div className="rounded-b-md border border-t-0 border-border bg-background p-3">
        {(current?.hint || tool) && (
          <div className="mb-2 flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
            {current?.hint && <span>{current.hint}</span>}
            {tool && (
              <Badge variant="outline" className="gap-1 font-mono">
                {tool}
                <button aria-label="Show every tool again" onClick={() => setTool(undefined)}><X className="size-3" /></button>
              </Badge>
            )}
          </div>
        )}
        {tab === 'runs' ? (
          runs.length === 0 ? (
            <div className="text-sm text-muted-foreground">No runs for this engagement yet.</div>
          ) : (
            <div className="space-y-4">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Run</TableHead><TableHead>Started</TableHead><TableHead>Length</TableHead>
                    <TableHead className="text-right">Requests</TableHead><TableHead className="text-right">Hosts</TableHead>
                    <TableHead className="text-right">Errors</TableHead><TableHead className="text-right">Installs</TableHead>
                    <TableHead className="text-right">Files</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {runs.map(r => (
                    <TableRow key={r.run} className={cn('cursor-pointer', runId === r.run && 'bg-muted')} onClick={() => setRunId(runId === r.run ? null : r.run)}>
                      <TableCell className="font-mono text-xs">
                        {r.run}
                        {!r.stopped && <Badge variant="get" className="ml-2">running</Badge>}
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">{when(r.started)}</TableCell>
                      <TableCell className="text-xs">{duration(r.started, r.stopped)}</TableCell>
                      <TableCell className="text-right tabular-nums">{n(r.requests)}</TableCell>
                      <TableCell className="text-right tabular-nums">{n(r.hosts)}</TableCell>
                      <TableCell className="text-right tabular-nums">{n(r.errors)}</TableCell>
                      <TableCell className="text-right tabular-nums">{n(r.installs)}</TableCell>
                      <TableCell className="text-right tabular-nums">{n(r.files)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              {selectedRun ? (
                <RunPanel run={selectedRun} engagementName={`#${taskId} ${e.name}`} />
              ) : (
                <div className="text-xs text-muted-foreground">Click a run for its hosts, files and full timeline.</div>
              )}
            </div>
          )
        ) : tab === 'tools' ? (
          tools.length === 0 ? (
            <div className="text-sm text-muted-foreground">No tool activity recorded yet.</div>
          ) : (
            <div className="grid gap-5 lg:grid-cols-3">
              <ToolList title="Commands" limit={50} items={tools.filter(t => t.kind === 'command')} onPick={t => pick('command', t.tool)} />
              <ToolList title="Installed" limit={50} items={tools.filter(t => t.kind === 'install')} onPick={t => pick('install', t.tool)} />
              <ToolList title="artex tools" limit={50} items={tools.filter(t => t.kind === 'mcp')} onPick={t => pick('mcp', t.tool)} />
            </div>
          )
        ) : (
          <DetailList detail={{ kind: tab, task: taskId, tool }} />
        )}
      </div>
    </div>
  )
}
