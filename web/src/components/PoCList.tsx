// PoCs per finding (fork addition, api/pocs.go). A PoC is something you can run or copy to
// reproduce the finding: a saved script or request file, or a script built from the requests
// recorded for the finding (which can then be saved on it). Write-ups are shown formatted, with
// their code highlighted; outputs as plain text. Neither counts as the PoC itself.
import { Fragment, useState } from 'react'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Bot, ChevronDown, ChevronRight, Copy, Download, FileCode, Save, TriangleAlert } from 'lucide-react'
import { toast } from 'sonner'
import { Badge, severityVariant } from './ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from './ui/table'
import { CodeBlock } from './chat/CodeBlock'
import { MarkdownBody } from './chat/MarkdownBody'
import { PANE_HEAD, PANE_LIST, when } from './ActivityDetail'
import { download, getPoCContent, getPoCs, pocFromRequests, savePoC, type PoCFile, type PoCFinding, type PoCNote } from '../lib/poc'
import { cn } from '../lib/utils'

function size(b?: number) {
  if (!b) return ''
  return b < 1024 ? `${b} B` : b < 1 << 20 ? `${(b / 1024).toFixed(1)} KB` : `${(b / (1 << 20)).toFixed(1)} MB`
}

function status(f: PoCFinding) {
  if (f.writeups.length) return { label: f.pocs.length ? 'write-up + files' : 'write-up', variant: 'get' as const }
  if (f.pocs.length) return { label: f.pocs.length > 1 ? `${f.pocs.length} scripts` : 'script', variant: 'get' as const }
  if (f.requests) return { label: `from ${f.requests} request${f.requests > 1 ? 's' : ''}`, variant: 'info' as const }
  if (f.notes.length || f.outputs.length) return { label: 'notes/output only', variant: 'medium' as const }
  return { label: 'none', variant: 'outline' as const }
}

const runnable = (f: PoCFinding) => f.writeups.length > 0 || f.pocs.length > 0 || f.requests > 0

export function PoCList({ taskId, inPane = false }: { taskId?: number | null; inPane?: boolean }) {
  const q = useQuery({
    queryKey: ['pocs', taskId ?? 0],
    queryFn: () => getPoCs(taskId),
    refetchInterval: 30_000,
    placeholderData: keepPreviousData,
  })
  const [open, setOpen] = useState<number | null>(null)
  const [onlyMissing, setOnlyMissing] = useState(false)
  const all = q.data?.findings ?? []
  const unsaved = q.data?.unsaved ?? []
  const openOnes = all.filter(f => !f.resolved)
  const missing = openOnes.filter(f => !runnable(f))
  const rows = onlyMissing ? missing : all
  const one = !!taskId

  if (q.isLoading) return <div className="text-sm text-muted-foreground">Loading…</div>
  if (q.isError) return <div className="text-sm text-destructive">{String(q.error)}</div>

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
        <span>
          {openOnes.length - missing.length} of {openOnes.length} open findings have a runnable PoC
          {unsaved.length > 0 && ` · ${unsaved.length} PoC script(s) written but not saved`}
        </span>
        {missing.length > 0 && (
          <label className="flex items-center gap-1">
            <input type="checkbox" checked={onlyMissing} onChange={e => setOnlyMissing(e.target.checked)} /> only those without
          </label>
        )}
      </div>
      {rows.length === 0 ? (
        <div className="text-sm text-muted-foreground">{all.length === 0 ? 'No findings yet.' : 'Every open finding has a runnable PoC.'}</div>
      ) : (
        <div className={cn(inPane && PANE_LIST)}>
          <Table>
            <TableHeader className={cn(inPane && PANE_HEAD)}>
              <TableRow>
                <TableHead className="w-6" />
                <TableHead className="w-24">Severity</TableHead>
                <TableHead>Finding</TableHead>
                {!one && <TableHead>Engagement</TableHead>}
                <TableHead className="w-40">PoC</TableHead>
                <TableHead className="w-36">Also</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map(f => {
                const s = status(f)
                const isOpen = open === f.finding_id
                return (
                  <Fragment key={f.finding_id}>
                    <TableRow className={cn('cursor-pointer', isOpen && 'bg-muted', f.resolved && 'opacity-60')} onClick={() => setOpen(isOpen ? null : f.finding_id)}>
                      <TableCell>{isOpen ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}</TableCell>
                      <TableCell><Badge variant={severityVariant(f.severity || '')}>{f.severity || '?'}</Badge></TableCell>
                      <TableCell className="max-w-md">
                        <Link className="truncate underline-offset-2 hover:underline" to={`/findings?task=${f.task_id}&finding=${f.finding_id}`} onClick={e => e.stopPropagation()}>
                          #{f.finding_id} {f.name}
                        </Link>
                        {f.resolved && <span className="ml-2 text-xs text-muted-foreground">fixed</span>}
                      </TableCell>
                      {!one && <TableCell className="max-w-[12rem] truncate text-xs">#{f.task_id} {f.engagement}</TableCell>}
                      <TableCell>
                        <Badge variant={s.variant}>{s.label}</Badge>
                        {f.check && (
                          <Badge
                            className="ml-1"
                            variant={f.check === 'verified' ? 'get' : 'medium'}
                            title={f.check === 'verified'
                              ? 'poc_check ran the script: the attack showed the effect and the control run did not'
                              : 'poc_check ran the script and it did not prove the finding (see the write-up)'}
                          >
                            {f.check === 'verified' ? 'run-verified' : 'check failed'}
                          </Badge>
                        )}
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">
                        {[f.notes.length && `${f.notes.length} notes`, f.outputs.length && `${f.outputs.length} output`].filter(Boolean).join(' · ')}
                      </TableCell>
                    </TableRow>
                    {isOpen && (
                      <TableRow>
                        <TableCell colSpan={one ? 5 : 6} className="bg-muted/30 p-3">
                          <FindingPoC f={f} />
                        </TableCell>
                      </TableRow>
                    )}
                  </Fragment>
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}
      {unsaved.length > 0 && (
        <div className="space-y-1">
          <div className="flex items-center gap-1 text-xs font-medium text-amber-600 dark:text-amber-400">
            <TriangleAlert className="size-3.5" /> PoC scripts an agent wrote but never saved on a finding
          </div>
          <ul className="space-y-0.5 text-xs">
            {unsaved.map(w => (
              <li key={`${w.task_id}:${w.path}`} className="font-mono">
                {w.path} <span className="text-muted-foreground">· {when(w.when)}{!one && ` · #${w.task_id}`}{w.worker && ` · ${w.worker}`}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}

function FindingPoC({ f }: { f: PoCFinding }) {
  const qc = useQueryClient()
  const [built, setBuilt] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const title = `#${f.finding_id} ${f.name}`
  const build = async () => {
    setBusy(true)
    try {
      const { script, missing } = await pocFromRequests(f.finding_id, f.task_id, title)
      if (!script) toast.error('The recorded requests could not be read')
      else if (missing) toast.warning(`${missing} recorded request(s) could not be read and are left out`)
      setBuilt(script || null)
    } catch (e) {
      toast.error(String(e))
    } finally {
      setBusy(false)
    }
  }
  const save = async () => {
    if (!built) return
    try {
      const r = await savePoC(f.finding_id, f.task_id, built)
      toast.success(`Saved as ${r.name} on finding #${f.finding_id}`)
      await qc.invalidateQueries({ queryKey: ['pocs'] })
    } catch (e) {
      toast.error(`Could not save: ${String(e)}`)
    }
  }
  const [older, setOlder] = useState(false)
  const writeups = older ? f.writeups : f.writeups.slice(0, 1)
  return (
    <div className="space-y-4">
      {writeups.map(w => <Writeup key={w.id} note={w} findingId={f.finding_id} />)}
      {f.writeups.length > 1 && (
        <button type="button" className="text-xs text-muted-foreground underline-offset-2 hover:underline" onClick={() => setOlder(!older)}>
          {older ? 'Show only the newest write-up' : `Show ${f.writeups.length - 1} older write-up(s)`}
        </button>
      )}
      {f.pocs.map(p => <SavedFile key={p.id} file={p} view={/\.(md|markdown)$/i.test(p.name) ? 'markdown' : 'code'} open={!f.writeups.length} />)}
      {f.requests > 0 && (
        <div className="space-y-2">
          {!built ? (
            <button type="button" disabled={busy} onClick={build}
              className="flex items-center gap-1 rounded border bg-background px-2 py-1 text-xs hover:bg-muted disabled:opacity-50">
              <FileCode className="size-3.5" /> Build a PoC script from the {f.requests} recorded request{f.requests > 1 ? 's' : ''}
            </button>
          ) : (
            <FileBody name={`poc-${f.finding_id}-requests.sh`} text={built} view="code"
              extra={<button type="button" onClick={save} className="flex items-center gap-1 rounded border px-2 py-0.5 hover:bg-background"><Save className="size-3.5" /> Save as PoC</button>} />
          )}
        </div>
      )}
      {!f.writeups.length && !f.pocs.length && !f.requests && (
        <div className="text-sm text-muted-foreground">
          No runnable PoC: no script was saved and no recorded request is bound to this finding. Ask the agent to reproduce it
          (the finding's Retest/Ask), or bind the request from Traffic.
        </div>
      )}
      {f.notes.map(p => <SavedFile key={p.id} file={p} view="markdown" open={!f.pocs.length} />)}
      {f.outputs.map(p => <SavedFile key={p.id} file={p} view="text" />)}
    </div>
  )
}

/** An agent's PoC answer from the finding's thread, shown as the thread shows it. */
function Writeup({ note, findingId }: { note: PoCNote; findingId: number }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="rounded-md border border-emerald-500/30 bg-emerald-500/5 p-3 text-sm">
      <div className="mb-2 flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <Bot className="size-3.5 text-emerald-500" /> Agent
        <Badge variant="outline">{note.kind === 'poc' ? 'PoC' : note.kind}</Badge>
        <span>{when(note.when)}</span>
        <button type="button" className="ml-auto flex items-center gap-1 rounded border px-2 py-0.5 hover:bg-background"
          onClick={() => void navigator.clipboard?.writeText(note.body).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1500) })}>
          <Copy className="size-3.5" /> {copied ? 'Copied' : 'Copy'}
        </button>
        <button type="button" className="flex items-center gap-1 rounded border px-2 py-0.5 hover:bg-background" onClick={() => download(`poc-${findingId}-writeup.md`, note.body)}>
          <Download className="size-3.5" /> .md
        </button>
      </div>
      <MarkdownBody text={note.body} className="text-foreground" />
    </div>
  )
}

function SavedFile({ file, view, open: initial = false }: { file: PoCFile; view: 'code' | 'markdown' | 'text'; open?: boolean }) {
  const [open, setOpen] = useState(initial)
  const q = useQuery({ queryKey: ['poc-content', file.id], queryFn: () => getPoCContent(file.id), enabled: open })
  const label = view === 'code' ? 'PoC' : view === 'markdown' ? 'notes' : 'output'
  return (
    <div className="space-y-1">
      <button type="button" onClick={() => setOpen(!open)} className="flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground">
        {open ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
        <Badge variant={view === 'code' ? 'get' : 'outline'}>{label}</Badge>
        <span className="font-mono">{file.name}</span>
        <span>· {size(file.size)} · {when(file.when)}</span>
      </button>
      {open && (q.isLoading ? <div className="text-xs text-muted-foreground">Loading…</div>
        : q.isError ? <div className="text-xs text-destructive">{String(q.error)}</div>
        : q.data?.binary ? <div className="text-xs text-muted-foreground">Binary file: download it from the finding's evidence.</div>
        : q.data && <FileBody name={file.name} text={q.data.text ?? ''} view={view} truncated={q.data.truncated} />)}
    </div>
  )
}

function FileBody({ name, text, view, truncated, extra }: { name: string; text: string; view: 'code' | 'markdown' | 'text'; truncated?: boolean; extra?: React.ReactNode }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="space-y-1.5">
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <button type="button" className="flex items-center gap-1 rounded border px-2 py-0.5 hover:bg-background"
          onClick={() => void navigator.clipboard?.writeText(text).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1500) })}>
          <Copy className="size-3.5" /> {copied ? 'Copied' : 'Copy'}
        </button>
        <button type="button" className="flex items-center gap-1 rounded border px-2 py-0.5 hover:bg-background" onClick={() => download(name, text)}>
          <Download className="size-3.5" /> Download
        </button>
        {extra}
        {view === 'code' && <span>Secrets are masked. Read it before you run it; run it only from a run box.</span>}
        {truncated && <span className="text-amber-600">Shown up to 256 KB.</span>}
      </div>
      {view === 'markdown' ? (
        <div className="max-h-[32rem] overflow-auto rounded border bg-background p-3 text-sm"><MarkdownBody text={text} /></div>
      ) : view === 'code' && /^\$ \S/m.test(text) && !/\.(sh|bash|py|js|ts|rb|go|ps1|php|ya?ml|http)$/i.test(name) ? (
        <Transcript text={text} />
      ) : view === 'code' ? (
        <CodePreview name={name} text={text} />
      ) : (
        <pre className="max-h-[24rem] overflow-auto whitespace-pre-wrap break-all rounded border bg-background p-3 font-mono text-xs">{text}</pre>
      )}
    </div>
  )
}

const PREVIEW_LINES = 80

/** A script as code; a long one shows its start, and the full file is a download. */
function CodePreview({ name, text }: { name: string; text: string }) {
  const lines = text.split('\n')
  const [all, setAll] = useState(false)
  const long = lines.length > PREVIEW_LINES
  const shown = long && !all ? lines.slice(0, PREVIEW_LINES).join('\n') : text
  return (
    <div className="space-y-1">
      <div className="max-h-[32rem] overflow-auto"><CodeBlock code={shown} language={name.split('.').pop()} /></div>
      {long && (
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <span>{all ? `${lines.length} lines` : `First ${PREVIEW_LINES} of ${lines.length} lines.`}</span>
          <button type="button" className="underline-offset-2 hover:underline" onClick={() => setAll(!all)}>{all ? 'Show less' : 'Show all'}</button>
          <button type="button" className="underline-offset-2 hover:underline" onClick={() => download(name, text)}>Download the file</button>
        </div>
      )}
    </div>
  )
}

/** A command transcript: each "$ command" as code, followed by what it printed. */
function Transcript({ text }: { text: string }) {
  const parts: { cmd: string; out: string[] }[] = []
  for (const line of text.split('\n')) {
    if (line.startsWith('$ ')) parts.push({ cmd: line.slice(2), out: [] })
    else if (parts.length) parts[parts.length - 1].out.push(line)
    else parts.push({ cmd: '', out: [line] })
  }
  return (
    <div className="max-h-[32rem] space-y-2 overflow-auto">
      {parts.map((p, i) => (
        <div key={i} className="space-y-1">
          {p.cmd && <CodeBlock code={p.cmd} language="bash" />}
          {p.out.join('\n').trim() && (
            <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded border bg-background p-2 font-mono text-xs text-muted-foreground">
              {p.out.join('\n').trim()}
            </pre>
          )}
        </div>
      ))}
    </div>
  )
}
