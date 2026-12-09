// PoCs (fork addition, api/pocs.go): the proof-of-concept scripts and their output that agents
// made, for one engagement or all. "Saved" PoCs are evidence in artex linked to a finding and
// can be opened, copied and downloaded here. "Written" PoCs are files an agent wrote whose name
// says PoC; only their path is known, and one that was never saved is flagged.
import { Fragment, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Copy, Download, TriangleAlert } from 'lucide-react'
import { Badge, severityVariant } from './ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table'
import { PANE_HEAD, PANE_LIST, when } from './ActivityDetail'
import { getPoCContent, getPoCs, type PoCItem } from '../lib/api/overview'
import { cn } from '../lib/utils'

const KIND: Record<string, string> = {
  poc: 'script',
  poc_output: 'output',
  request_response: 'request',
  file_write: 'written',
  file_edit: 'edited',
}

function size(b?: number) {
  if (!b) return ''
  return b < 1024 ? `${b} B` : b < 1 << 20 ? `${(b / 1024).toFixed(1)} KB` : `${(b / (1 << 20)).toFixed(1)} MB`
}

export function PoCList({ taskId, inPane = false }: { taskId?: number | null; inPane?: boolean }) {
  const q = useQuery({
    queryKey: ['pocs', taskId ?? 0],
    queryFn: () => getPoCs(taskId),
    refetchInterval: 20_000,
    placeholderData: keepPreviousData,
  })
  const [open, setOpen] = useState<string | null>(null)
  const [onlyGaps, setOnlyGaps] = useState(false)
  const all = q.data?.items ?? []
  const gaps = all.filter(p => p.source === 'written' && !p.saved)
  const rows = onlyGaps ? gaps : all
  const one = !!taskId
  const key = (p: PoCItem) => (p.source === 'saved' ? p.id ?? '' : `${p.task_id}:${p.name}`)

  if (q.isLoading) return <div className="text-sm text-muted-foreground">Loading…</div>
  if (q.isError) return <div className="text-sm text-destructive">{String(q.error)}</div>

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
        <span>
          {all.filter(p => p.source === 'saved').length} saved to findings · {gaps.length} written but not saved
        </span>
        {gaps.length > 0 && (
          <label className="flex items-center gap-1">
            <input type="checkbox" checked={onlyGaps} onChange={e => setOnlyGaps(e.target.checked)} /> only the unsaved
          </label>
        )}
      </div>
      {rows.length === 0 ? (
        <div className="text-sm text-muted-foreground">
          No PoCs yet. Agents save a PoC with <span className="font-mono">save_evidence</span> (kind <span className="font-mono">poc</span> for
          the script, <span className="font-mono">poc_output</span> for what it printed), linked to its finding.
        </div>
      ) : (
        <div className={cn(inPane && PANE_LIST)}>
          <Table>
            <TableHeader className={cn(inPane && PANE_HEAD)}>
              <TableRow>
                <TableHead className="w-40">When</TableHead>
                {!one && <TableHead>Engagement</TableHead>}
                <TableHead>Finding</TableHead>
                <TableHead>PoC</TableHead>
                <TableHead className="w-24">Type</TableHead>
                <TableHead className="w-20 text-right">Size</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map(p => (
                <Fragment key={key(p)}>
                  <TableRow
                    className={cn(p.source === 'saved' && 'cursor-pointer', open === key(p) && 'bg-muted')}
                    onClick={() => p.source === 'saved' && setOpen(open === key(p) ? null : key(p))}
                  >
                    <TableCell className="text-xs text-muted-foreground">{when(p.when)}</TableCell>
                    {!one && <TableCell className="max-w-[12rem] truncate text-xs">#{p.task_id} {p.engagement}</TableCell>}
                    <TableCell className="max-w-md">
                      {p.finding_id ? (
                        <Link
                          className="flex items-center gap-2 underline-offset-2 hover:underline"
                          to={`/findings?task=${p.task_id}&finding=${p.finding_id}`}
                          onClick={e => e.stopPropagation()}
                        >
                          {p.severity && <Badge variant={severityVariant(p.severity)}>{p.severity}</Badge>}
                          <span className="truncate">#{p.finding_id} {p.finding_name}</span>
                        </Link>
                      ) : p.saved ? (
                        <span className="text-xs text-muted-foreground">saved (see the saved row)</span>
                      ) : (
                        <span className="flex items-center gap-1 text-xs text-amber-600 dark:text-amber-400" title="Written by the agent but not saved to any finding with save_evidence">
                          <TriangleAlert className="size-3.5" /> not saved to a finding
                        </span>
                      )}
                    </TableCell>
                    <TableCell className="max-w-md truncate font-mono text-xs" title={p.name}>
                      {p.name}
                      {p.worker && <span className="ml-2 text-muted-foreground">{p.worker}</span>}
                    </TableCell>
                    <TableCell>
                      <Badge variant={p.source === 'saved' ? 'info' : 'outline'}>{KIND[p.kind ?? ''] ?? p.kind}</Badge>
                    </TableCell>
                    <TableCell className="text-right text-xs tabular-nums">{size(p.size)}</TableCell>
                  </TableRow>
                  {open === key(p) && p.id && (
                    <TableRow>
                      <TableCell colSpan={one ? 5 : 6} className="bg-muted/40">
                        <PoCContent id={p.id} name={p.name} />
                      </TableCell>
                    </TableRow>
                  )}
                </Fragment>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  )
}

function PoCContent({ id, name }: { id: string; name: string }) {
  const q = useQuery({ queryKey: ['poc-content', id], queryFn: () => getPoCContent(id) })
  const [copied, setCopied] = useState(false)
  if (q.isLoading) return <div className="text-sm text-muted-foreground">Loading…</div>
  if (q.isError) return <div className="text-sm text-destructive">{String(q.error)}</div>
  const c = q.data
  if (!c) return null
  if (c.binary) return <div className="text-sm text-muted-foreground">Binary file ({size(c.size)}): download it from the finding's evidence.</div>
  const text = c.text ?? ''
  const download = () => {
    const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }))
    const a = document.createElement('a')
    a.href = url
    a.download = name.replace(/[^A-Za-z0-9._-]/g, '_') || 'poc.txt'
    a.click()
    URL.revokeObjectURL(url)
  }
  return (
    <div className="space-y-2">
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <button
          className="flex items-center gap-1 rounded border px-2 py-0.5 hover:bg-background"
          onClick={() => {
            void navigator.clipboard?.writeText(text).then(() => setCopied(true))
          }}
        >
          <Copy className="size-3.5" /> {copied ? 'Copied' : 'Copy'}
        </button>
        <button className="flex items-center gap-1 rounded border px-2 py-0.5 hover:bg-background" onClick={download}>
          <Download className="size-3.5" /> Download
        </button>
        <span>Secrets are masked. Read it before you run it; run it only in a run box.</span>
        {c.truncated && <span className="text-amber-600">Shown up to 256 KB.</span>}
      </div>
      <pre className="max-h-[28rem] overflow-auto whitespace-pre-wrap break-all rounded border bg-background p-3 font-mono text-xs">{text}</pre>
    </div>
  )
}
