// Activity numbers and the lists behind them (fork addition), shared by the Overview and each
// engagement's dashboard. Data: /api/overview and /api/overview/items (api/runs.go).
import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Globe } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table'
import { getOverviewItems, type DetailKind, type OverviewEngagement, type ToolCount } from '../lib/api/overview'
import { cn } from '../lib/utils'

export function n(v: number | undefined) {
  return (v ?? 0).toLocaleString()
}

export function when(iso?: string) {
  if (!iso) return ''
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString()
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

export function ToolList({ title, items, onPick }: { title: string; items: ToolCount[]; onPick?: (t: ToolCount) => void }) {
  if (items.length === 0) return null
  const max = Math.max(...items.map(t => t.count))
  return (
    <div>
      <div className="mb-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">{title}</div>
      <div className="space-y-1">
        {items.slice(0, 12).map(t => (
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

const DETAIL_TITLE: Record<DetailKind, string> = {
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

/** The entries behind one number. Scrolls itself into view when it opens. */
export function DetailPanel({ detail, scopeName, onClose }: { detail: Detail; scopeName: string; onClose: () => void }) {
  const q = useQuery({
    queryKey: ['overview-items', detail.kind, detail.task ?? 0, detail.tool ?? ''],
    queryFn: () => getOverviewItems(detail.kind, detail.task, detail.tool),
  })
  const [open, setOpen] = useState<number | null>(null)
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    ref.current?.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' })
  }, [detail.kind, detail.task, detail.tool])
  const items = q.data?.items ?? []
  const hosts = q.data?.hosts ?? []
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
          {q.isLoading && <div className="text-sm text-muted-foreground">Loading…</div>}
          {q.isError && <div className="text-sm text-destructive">{String(q.error)}</div>}
          {detail.kind === 'requests' ? (
            hosts.length === 0 ? (
              !q.isLoading && <div className="text-sm text-muted-foreground">No recorded requests.</div>
            ) : (
              <div className="max-h-[32rem] overflow-auto rounded border">
                <Table>
                  <TableHeader>
                    <TableRow><TableHead>Host</TableHead><TableHead>Engagement</TableHead><TableHead className="text-right">Requests</TableHead><TableHead className="text-right">Errors</TableHead></TableRow>
                  </TableHeader>
                  <TableBody>
                    {hosts.map(h => (
                      <TableRow key={`${h.task_id}:${h.host}`}>
                        <TableCell className="font-mono text-xs">{h.host}</TableCell>
                        <TableCell className="max-w-[16rem] truncate text-xs">#{h.task_id} {h.engagement}</TableCell>
                        <TableCell className="text-right tabular-nums">{n(h.requests)}</TableCell>
                        <TableCell className="text-right tabular-nums">{n(h.errors)}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )
          ) : items.length === 0 ? (
            !q.isLoading && <div className="text-sm text-muted-foreground">Nothing recorded.</div>
          ) : (
            <div className="max-h-[32rem] overflow-auto rounded border">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-44">Time</TableHead><TableHead className="w-48">Engagement</TableHead>
                    <TableHead className="w-40">Run / agent</TableHead><TableHead className="w-28">Tool</TableHead><TableHead>What</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map(a => (
                    <TableRow key={a.id} className={cn('cursor-pointer align-top', a.is_error && 'text-destructive')} onClick={() => setOpen(open === a.id ? null : a.id)}>
                      <TableCell className="text-xs text-muted-foreground">{when(a.created_at)}</TableCell>
                      <TableCell className="max-w-[12rem] truncate text-xs">#{a.task_id} {a.engagement}</TableCell>
                      <TableCell className="max-w-[10rem] truncate font-mono text-xs" title={a.worker}>{a.worker}</TableCell>
                      <TableCell className="font-mono text-xs">{a.tool}</TableCell>
                      <TableCell className="font-mono text-xs">
                        <div className={cn(open !== a.id && 'max-w-xl truncate')} title={open === a.id ? undefined : a.summary}>{a.summary}</div>
                        {open === a.id && a.detail && <pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap rounded bg-muted p-2 text-[11px]">{a.detail}</pre>}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
          {items.length >= 300 && <div className="mt-2 text-xs text-muted-foreground">Showing the newest 300.</div>}
        </CardContent>
      </Card>
    </div>
  )
}
