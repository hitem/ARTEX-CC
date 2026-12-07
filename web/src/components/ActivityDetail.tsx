// Activity numbers and the lists behind them (fork addition), shared by the Overview and each
// engagement's dashboard. Data: /api/overview, /api/overview/items and /api/overview/run
// (api/runs.go).
import { useEffect, useRef, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Globe } from 'lucide-react'
import { Badge } from './ui/badge'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table'
import { getOverviewItems, getRunDetail, type DetailKind, type OverviewEngagement, type OverviewRun, type ToolCount } from '../lib/api/overview'
import { cn } from '../lib/utils'

export const KIND_LABEL: Record<string, string> = {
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

export function n(v: number | undefined) {
  return (v ?? 0).toLocaleString()
}

export function when(iso?: string) {
  if (!iso) return ''
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString()
}

export function duration(start: string, stop?: string) {
  const a = new Date(start).getTime()
  const b = stop ? new Date(stop).getTime() : Date.now()
  if (Number.isNaN(a) || Number.isNaN(b)) return ''
  const m = Math.max(0, Math.round((b - a) / 60000))
  return m >= 60 ? `${Math.floor(m / 60)}h ${m % 60}m` : `${m}m`
}

export function Stat({ icon: Icon, title, value, hint, onClick, active }: {
  icon: typeof Globe; title: string; value: string; hint?: string; onClick?: () => void; active?: boolean
}) {
  return (
    <Card
      className={cn(onClick && 'cursor-pointer transition-colors hover:bg-muted/50', active && 'ring-2 ring-primary/60')}
      onClick={onClick}
      role={onClick ? 'button' : undefined}
      aria-label={onClick ? `Show ${title.toLowerCase()}` : undefined}
    >
      <CardHeader>
        <div className="flex items-center gap-2">
          <Icon className="h-4 w-4 text-muted-foreground" />
          <CardTitle>{title}</CardTitle>
        </div>
      </CardHeader>
      <CardContent>
        <div className="text-2xl font-bold text-foreground">{value}</div>
        {hint && <div className="mt-1 text-xs text-muted-foreground">{hint}</div>}
      </CardContent>
    </Card>
  )
}

export function ToolList({ title, items, onPick, limit = 12 }: { title: string; items: ToolCount[]; onPick?: (t: ToolCount) => void; limit?: number }) {
  if (items.length === 0) return null
  const max = Math.max(...items.map(t => t.count))
  return (
    <div>
      <div className="mb-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">{title}</div>
      <div className="space-y-1">
        {items.slice(0, limit).map(t => (
          <div
            key={`${t.kind}:${t.tool}`}
            className={cn('flex items-center gap-2 text-sm', onPick && 'cursor-pointer rounded hover:bg-muted/50')}
            onClick={onPick ? () => onPick(t) : undefined}
            title={onPick ? `Show every ${t.tool} entry` : undefined}
          >
            <span className="w-40 truncate font-mono" title={t.tool}>{t.tool}</span>
            <div className="h-2 flex-1 rounded bg-muted">
              <div className="h-2 rounded bg-primary/60" style={{ width: `${(t.count / max) * 100}%` }} />
            </div>
            <span className="w-12 text-right tabular-nums text-muted-foreground">{t.count}</span>
          </div>
        ))}
      </div>
    </div>
  )
}

export function mergeTools(engs: OverviewEngagement[]) {
  const m = new Map<string, ToolCount>()
  for (const e of engs) {
    for (const t of e.tools ?? []) {
      const k = `${t.kind}:${t.tool}`
      const cur = m.get(k)
      m.set(k, cur ? { ...cur, count: cur.count + t.count } : { ...t })
    }
  }
  return [...m.values()].sort((a, b) => b.count - a.count)
}

export interface Detail {
  kind: DetailKind
  task?: number | null
  tool?: string
}

export const sameDetail = (a: Detail | null, b: Detail) => !!a && a.kind === b.kind && (a.task ?? null) === (b.task ?? null) && a.tool === b.tool

export const DETAIL_TITLE: Record<DetailKind, string> = {
  requests: 'Requests by host', command: 'Commands', mcp: 'artex tool calls', file_read: 'Files read',
  file_write: 'Files written', install: 'Installs',
}

export function NumCell({ value, onClick }: { value?: number; onClick: () => void }) {
  return (
    <TableCell className="text-right tabular-nums">
      {value ? (
        <button
          className="rounded px-1 underline-offset-2 hover:underline"
          onClick={e => {
            e.stopPropagation()
            onClick()
          }}
        >
          {n(value)}
        </button>
      ) : (
        n(value)
      )}
    </TableCell>
  )
}

/** The entries behind one number, with a text filter. One engagement hides the engagement column
 *  and links hosts to its Traffic page. */
// Inside EngagementActivity's fixed-height pane the pane scrolls, not the list: no own height cap
// (one scrollbar), the table container must not clip, and the header sticks to the pane's top.
export const PANE_LIST = 'rounded border [&_[data-slot=table-container]]:overflow-visible'
export const PANE_HEAD = 'sticky top-0 z-10 bg-background'

export function DetailList({ detail, inPane = false }: { detail: Detail; inPane?: boolean }) {
  const q = useQuery({
    queryKey: ['overview-items', detail.kind, detail.task ?? 0, detail.tool ?? ''],
    queryFn: () => getOverviewItems(detail.kind, detail.task, detail.tool),
    refetchInterval: 20_000,
    placeholderData: keepPreviousData,
  })
  const [open, setOpen] = useState<number | null>(null)
  const [filter, setFilter] = useState('')
  const one = !!detail.task
  const f = filter.trim().toLowerCase()
  const items = (q.data?.items ?? []).filter(a => !f || `${a.tool} ${a.summary} ${a.detail} ${a.worker}`.toLowerCase().includes(f))
  const hosts = (q.data?.hosts ?? []).filter(h => !f || h.host.toLowerCase().includes(f))
  const total = detail.kind === 'requests' ? q.data?.hosts?.length ?? 0 : q.data?.items?.length ?? 0
  return (
    <div className="space-y-2">
      {total > 8 && (
        <input
          className="w-full max-w-sm rounded border bg-background px-2 py-1 text-sm"
          placeholder="Filter…"
          aria-label="Filter the list"
          value={filter}
          onChange={e => setFilter(e.target.value)}
        />
      )}
      {q.isLoading && <div className="text-sm text-muted-foreground">Loading…</div>}
      {q.isError && <div className="text-sm text-destructive">{String(q.error)}</div>}
      {detail.kind === 'requests' ? (
        hosts.length === 0 ? (
          !q.isLoading && <div className="text-sm text-muted-foreground">No recorded requests.</div>
        ) : (
          <div className={inPane ? PANE_LIST : 'max-h-[32rem] overflow-auto rounded border'}>
            <Table>
              <TableHeader className={inPane ? PANE_HEAD : undefined}>
                <TableRow>
                  <TableHead>Host</TableHead>{!one && <TableHead>Engagement</TableHead>}
                  <TableHead className="text-right">Requests</TableHead><TableHead className="text-right">Errors</TableHead>
                  {one && <TableHead className="text-right">Error rate</TableHead>}
                </TableRow>
              </TableHeader>
              <TableBody>
                {hosts.map(h => (
                  <TableRow key={`${h.task_id}:${h.host}`}>
                    <TableCell className="font-mono text-xs">
                      <Link className="underline-offset-2 hover:underline" to={`/traffic?host=${encodeURIComponent(h.host)}&task=${h.task_id}`} title="Open these requests on the Traffic page">
                        {h.host}
                      </Link>
                    </TableCell>
                    {!one && <TableCell className="max-w-[16rem] truncate text-xs">#{h.task_id} {h.engagement}</TableCell>}
                    <TableCell className="text-right tabular-nums">{n(h.requests)}</TableCell>
                    <TableCell className={cn('text-right tabular-nums', h.errors > 0 && 'text-amber-500')}>{n(h.errors)}</TableCell>
                    {one && <TableCell className="text-right tabular-nums text-xs text-muted-foreground">{h.requests ? `${Math.round((h.errors / h.requests) * 100)}%` : ''}</TableCell>}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )
      ) : items.length === 0 ? (
        !q.isLoading && <div className="text-sm text-muted-foreground">Nothing recorded.</div>
      ) : (
        <div className={inPane ? PANE_LIST : 'max-h-[32rem] overflow-auto rounded border'}>
          <Table>
            <TableHeader className={inPane ? PANE_HEAD : undefined}>
              <TableRow>
                <TableHead className="w-44">Time</TableHead>{!one && <TableHead className="w-48">Engagement</TableHead>}
                <TableHead className="w-40">Run / agent</TableHead><TableHead className="w-28">Tool</TableHead><TableHead>What</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map(a => (
                <TableRow key={a.id} className={cn('cursor-pointer align-top', a.is_error && 'text-destructive')} onClick={() => setOpen(open === a.id ? null : a.id)}>
                  <TableCell className="text-xs text-muted-foreground">{when(a.created_at)}</TableCell>
                  {!one && <TableCell className="max-w-[12rem] truncate text-xs">#{a.task_id} {a.engagement}</TableCell>}
                  <TableCell className="max-w-[10rem] truncate font-mono text-xs" title={a.worker}>{a.worker}</TableCell>
                  <TableCell className="font-mono text-xs">{a.tool}</TableCell>
                  <TableCell className="font-mono text-xs">
                    <div className={cn(open !== a.id && 'max-w-xl truncate')} title={open === a.id ? undefined : a.summary}>{a.summary}</div>
                    {open === a.id && a.detail && <pre className={cn('mt-2 overflow-auto whitespace-pre-wrap rounded bg-muted p-2 text-[11px]', !inPane && 'max-h-64')}>{a.detail}</pre>}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      {(q.data?.items?.length ?? 0) >= 300 && <div className="text-xs text-muted-foreground">Showing the newest 300.</div>}
    </div>
  )
}

/** DetailList in a card with a title and Close. Scrolls itself into view when it opens. */
export function DetailPanel({ detail, scopeName, onClose }: { detail: Detail; scopeName: string; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    ref.current?.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' })
  }, [detail.kind, detail.task, detail.tool])
  return (
    <div ref={ref}>
      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <CardTitle>
            {DETAIL_TITLE[detail.kind]}
            {detail.tool && <span className="ml-2 font-mono text-sm">{detail.tool}</span>}
            <span className="ml-2 text-sm font-normal text-muted-foreground">{scopeName}</span>
          </CardTitle>
          <button className="rounded border px-3 py-1 text-sm hover:bg-muted" onClick={onClose}>Close</button>
        </CardHeader>
        <CardContent>
          <DetailList detail={detail} />
        </CardContent>
      </Card>
    </div>
  )
}

/** One run: its hosts, files and full timeline. */
export function RunPanel({ run, engagementName, inPane = false }: { run: OverviewRun; engagementName: string; inPane?: boolean }) {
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
            {run.ip && <> · source IP <span className="font-mono">{run.ip}</span></>}
          </span>
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-6">
        {detail.isError && <div className="text-sm text-destructive">{String(detail.error)}</div>}
        {run.note && <div className="text-sm text-muted-foreground">{run.note}</div>}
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
          <div className={inPane ? PANE_LIST : 'max-h-96 overflow-auto rounded border'}>
            <Table>
              <TableHeader className={inPane ? PANE_HEAD : undefined}>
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
