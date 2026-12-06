// One engagement's activity (fork addition): requests, commands, files, installs, findings and
// tools, each opening the list behind it. On the engagement's dashboard and under its row in the
// Overview.
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { FileText, Globe, PackagePlus, PenLine, Shield, Terminal } from 'lucide-react'
import { Link } from 'react-router-dom'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'
import { DetailPanel, n, sameDetail, Stat, ToolList, type Detail } from './ActivityDetail'
import { getOverview } from '../lib/api/overview'

export function EngagementActivity({ taskId, title = 'Activity', compact = false }: { taskId: number; title?: string; compact?: boolean }) {
  const q = useQuery({ queryKey: ['overview'], queryFn: getOverview, refetchInterval: 15_000 })
  const [detail, setDetail] = useState<Detail | null>(null)
  const e = q.data?.engagements?.find(x => x.task_id === taskId)
  if (!e) return null
  const show = (d: Detail) => setDetail(cur => (sameDetail(cur, d) ? null : d))
  const act = e.activity ?? {}
  const tools = [...(e.tools ?? [])].sort((a, b) => b.count - a.count)
  return (
    <div className="space-y-4">
      {!compact && <h2 className="text-base font-semibold text-foreground">{title}</h2>}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        <Stat icon={Globe} title="Requests" value={n(e.requests)} hint={`${n(e.hosts)} hosts`}
          onClick={() => show({ kind: 'requests', task: taskId })} active={detail?.kind === 'requests'} />
        <Stat icon={Terminal} title="Commands" value={n(act.command)} hint={`${n(act.mcp)} artex tool calls`}
          onClick={() => show({ kind: 'command', task: taskId })} active={detail?.kind === 'command' && !detail.tool} />
        <Stat icon={FileText} title="Files read" value={n(act.file_read)}
          onClick={() => show({ kind: 'file_read', task: taskId })} active={detail?.kind === 'file_read'} />
        <Stat icon={PenLine} title="Files written" value={n((act.file_write ?? 0) + (act.file_edit ?? 0))}
          onClick={() => show({ kind: 'file_write', task: taskId })} active={detail?.kind === 'file_write'} />
        <Stat icon={PackagePlus} title="Installs" value={n(act.install)}
          onClick={() => show({ kind: 'install', task: taskId })} active={detail?.kind === 'install' && !detail.tool} />
        <Link to={`/findings?task=${taskId}`} aria-label="Open the findings">
          <Stat icon={Shield} title="Findings" value={n(e.findings)} hint="open the findings" />
        </Link>
      </div>
      {detail && <DetailPanel detail={detail} scopeName={`#${taskId} ${e.name}`} onClose={() => setDetail(null)} />}
      {tools.length > 0 && (
        <Card>
          <CardHeader><CardTitle className="text-sm">Tools used</CardTitle></CardHeader>
          <CardContent className="grid gap-5 lg:grid-cols-3">
            <ToolList title="Commands" items={tools.filter(t => t.kind === 'command')} onPick={t => show({ kind: 'command', task: taskId, tool: t.tool })} />
            <ToolList title="Installed" items={tools.filter(t => t.kind === 'install')} onPick={t => show({ kind: 'install', task: taskId, tool: t.tool })} />
            <ToolList title="artex tools" items={tools.filter(t => t.kind === 'mcp')} onPick={t => show({ kind: 'mcp', task: taskId, tool: t.tool })} />
          </CardContent>
        </Card>
      )}
    </div>
  )
}
