// Work on one finding with the agent (fork addition): retest it, ask for a PoC or more detail, or
// leave a note. Each request starts a short focused run (api/finding_notes.go); its progress shows
// here live (pause, resume, stop, rerun with a yes/no first) and the agent answers in the thread.
import { memo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Bot, MessageSquare, RotateCcw, Send, ShieldQuestion, StickyNote, User } from 'lucide-react'
import { Badge } from '../ui/badge'
import { Button } from '../ui/button'
import { Input } from '../ui/input'
import { Textarea } from '../ui/textarea'
import { Confirm, LaunchRow, LIVE, useNow } from '../LaunchRow'
// Markdown as formatted text: headings, lists, tables, code blocks; no raw HTML from the text.
import { MarkdownBody } from '../chat/MarkdownBody'
import { listLaunches, type LaunchRequest } from '../../lib/api/launch'
import { addFindingNote, disproveFindings, listFindingNotes, retestFindings, startFindingWork, type FindingNote } from '../../lib/api/findingNotes'
import { cn } from '../../lib/utils'

const KIND_LABEL: Record<string, string> = {
  note: 'note',
  retest_request: 'retest requested',
  question: 'question',
  answer: 'answer',
  retest: 'retest result',
  poc: 'PoC',
  info: 'info',
  disprove_request: 'disprove requested',
  disprove: 'disprove verdict',
}

// The first line of a disprove note says the verdict (api/finding_notes.go disproveMethod).
export function disproveVerdict(body: string): 'survives' | 'refuted' | 'open proof gap' | null {
  const m = /verdict:\s*\**\s*(survives|refuted|open proof gap)/i.exec(body)
  return m ? (m[1].toLowerCase() as 'survives' | 'refuted' | 'open proof gap') : null
}
const VERDICT_CLASS: Record<string, string> = {
  survives: 'border-emerald-500/50 text-emerald-500',
  refuted: 'border-red-500/50 text-red-500',
  'open proof gap': 'border-amber-500/50 text-amber-500',
}

/** The Disprove state of a finding for lists: a verdict badge, "disproving…", or nothing. */
export function DisproveBadge({ verdict, pending }: { verdict?: string; pending?: boolean }) {
  if (pending) {
    return <Badge variant="outline" className="border-sky-500/50 text-sky-500" title="A Disprove run for this finding is queued or going">disproving…</Badge>
  }
  if (!verdict) return null
  const title =
    verdict === 'survives'
      ? 'Disprove: a fresh agent could not refute it (not the same as confirmed)'
      : verdict === 'refuted'
        ? 'Disprove: refuted; read the verdict on the finding page and dismiss it or answer the rebuttal'
        : 'Disprove: the evidence cannot settle it; the verdict names what is missing'
  return <Badge variant="outline" className={VERDICT_CLASS[verdict]} title={title}>{verdict}</Badge>
}

const heading ='mb-2 text-xs font-medium uppercase tracking-wider text-muted-foreground'

function rerunOf(r: LaunchRequest, findingId: number): (() => Promise<unknown>) | undefined {
  const ids = r.finding_ids ?? []
  if (r.purpose === 'retest' && ids.length > 1) return () => retestFindings(ids, r.minutes)
  if (r.purpose === 'disprove' && ids.length > 1) return () => disproveFindings(ids, r.minutes)
  const purpose = r.purpose
  if (purpose === 'retest' || purpose === 'ask' || purpose === 'disprove')
    return () => startFindingWork(findingId, { purpose, text: r.request, minutes: r.minutes, profile_id: r.profile_id })
  return undefined
}

const Note = memo(function Note({ n }: { n: FindingNote }) {
  const agent = n.author === 'agent'
  return (
    <li className={cn('rounded-md border p-2.5 text-sm', agent ? 'border-emerald-500/30 bg-emerald-500/5' : 'border-border bg-muted/40')}>
      <div className="mb-1 flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        {agent ? <Bot className="size-3.5 text-emerald-500" /> : <User className="size-3.5" />}
        <span className="font-medium text-foreground">{agent ? 'Agent' : 'You'}</span>
        <Badge variant="outline">{KIND_LABEL[n.kind] ?? n.kind}</Badge>
        {n.kind === 'disprove' && disproveVerdict(n.body) && (
          <Badge variant="outline" className={VERDICT_CLASS[disproveVerdict(n.body)!]}>{disproveVerdict(n.body)}</Badge>
        )}
        <span>{new Date(n.created_at).toLocaleString()}</span>
      </div>
      <MarkdownBody text={n.body} className="text-foreground" />
    </li>
  )
}, (a, b) => a.n.id === b.n.id && a.n.body === b.n.body)

export function FindingWork({ findingId }: { findingId: number }) {
  const qc = useQueryClient()
  const launches = useQuery({
    queryKey: ['launches', 'finding', findingId],
    queryFn: () => listLaunches(undefined, findingId),
    refetchInterval: 3000,
  })
  const runs = launches.data?.requests ?? []
  const live = runs.some(r => LIVE.includes(r.status))
  const notes = useQuery({
    queryKey: ['finding-notes', findingId],
    queryFn: () => listFindingNotes(findingId),
    refetchInterval: live ? 4000 : 30_000,
  })
  const now = useNow(live)
  const [text, setText] = useState('')
  const [minutes, setMinutes] = useState(20)
  const [confirmRetest, setConfirmRetest] = useState(false)
  const [confirmDisprove, setConfirmDisprove] = useState(false)
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['launches'] })
    qc.invalidateQueries({ queryKey: ['finding-notes', findingId] })
  }
  const retest = useMutation({
    mutationFn: () => startFindingWork(findingId, { purpose: 'retest', text: text.trim() || undefined, minutes: 15 }),
    onSuccess: () => {
      setConfirmRetest(false)
      setText('')
      refresh()
    },
  })
  const disprove = useMutation({
    mutationFn: () => startFindingWork(findingId, { purpose: 'disprove', text: text.trim() || undefined, minutes: 15 }),
    onSuccess: () => {
      setConfirmDisprove(false)
      setText('')
      refresh()
    },
  })
  const askAgent = useMutation({
    mutationFn: () => startFindingWork(findingId, { purpose: 'ask', text: text.trim(), minutes }),
    onSuccess: () => {
      setText('')
      refresh()
    },
  })
  const note = useMutation({
    mutationFn: () => addFindingNote(findingId, text.trim()),
    onSuccess: () => {
      setText('')
      refresh()
    },
  })
  const error = askAgent.error ?? note.error
  const thread = notes.data?.notes ?? []
  const launcher = launches.data

  return (
    <div className="space-y-3 rounded-md border border-border p-3" data-testid="finding-work">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className={cn(heading, 'mb-0 flex items-center gap-1.5')}>
          <MessageSquare className="size-3.5" /> Work on this finding
        </h3>
        {launcher && !launcher.launcher_online && (
          <span className="text-xs text-amber-500">launcher {launcher.launcher_configured ? 'offline: runs wait until it is up' : 'not set up'}</span>
        )}
      </div>

      <Textarea
        rows={3}
        aria-label="Request for the agent"
        placeholder="Ask for a PoC, more detail, an extra check… (Retest uses this as an extra hint; Note only saves it.)"
        value={text}
        onChange={e => setText(e.target.value)}
      />
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" disabled={live || retest.isPending} onClick={() => setConfirmRetest(true)} title={live ? 'A run for this finding is going' : undefined}>
          <RotateCcw /> Retest
        </Button>
        <Button size="sm" variant="outline" disabled={live || disprove.isPending} onClick={() => setConfirmDisprove(true)}
          title={live ? 'A run for this finding is going' : 'A fresh agent tries to refute this finding before the report'}>
          <ShieldQuestion /> Disprove
        </Button>
        <Button size="sm" variant="outline" disabled={live || !text.trim() || askAgent.isPending} onClick={() => askAgent.mutate()}>
          <Send /> {askAgent.isPending ? 'Queuing…' : 'Ask the agent'}
        </Button>
        <span className="flex items-center gap-1 text-xs text-muted-foreground">
          <Input className="h-7 w-16" type="number" min={5} max={120} value={minutes} onChange={e => setMinutes(Number(e.target.value))} aria-label="Time limit for a question" />
          min
        </span>
        <Button size="sm" variant="ghost" disabled={!text.trim() || note.isPending} onClick={() => note.mutate()}>
          <StickyNote /> Note
        </Button>
      </div>
      {error ? <p className="text-sm text-destructive">{(error as Error).message}</p> : null}

      {runs.length > 0 && (
        <div>
          <h3 className={heading}>Runs for this finding</h3>
          <div className="space-y-2">
            {runs.slice(0, 5).map(r => (
              <LaunchRow key={r.id} r={r} now={now} onRerun={rerunOf(r, findingId)}
                rerunText={`A new ${r.purpose === 'ask' ? 'run for the same question' : r.purpose === 'disprove' ? 'disprove run' : 'retest'} with ${r.profile_name || 'the same model'}, ${r.minutes} minutes. It sends new traffic to the target.`} />
            ))}
          </div>
        </div>
      )}

      <div>
        <h3 className={heading}>Thread</h3>
        {thread.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            Nothing yet. Retest it, or ask the agent for a PoC or more detail: it answers here.
          </p>
        ) : (
          <ul className="space-y-2">
            {thread.map(n => <Note key={n.id} n={n} />)}
          </ul>
        )}
        {live && <p className="mt-2 text-xs text-muted-foreground">The agent is working; its answer appears here when it posts it.</p>}
      </div>

      <Confirm
        open={confirmRetest}
        onOpenChange={o => { setConfirmRetest(o); if (!o) retest.reset() }}
        title={`Retest finding #${findingId}?`}
        body="A short focused run (15 minutes) reproduces the original check and a control request against this finding's assets, posts the result here and resolves the finding if the fix is verified. It sends traffic to the target."
        yes="Yes, retest"
        pending={retest.isPending}
        error={retest.error}
        onYes={() => retest.mutate()}
      />
      <Confirm
        open={confirmDisprove}
        onOpenChange={o => { setConfirmDisprove(o); if (!o) disprove.reset() }}
        title={`Try to disprove finding #${findingId}?`}
        body="A fresh agent (15 minutes) that did not find it tries to refute it from the raw evidence, the code at /src if any, and harmless replays with a control. It posts a verdict here (survives, refuted or open proof gap) and changes nothing on the finding: you decide. It sends read-only traffic to the target."
        yes="Yes, disprove"
        pending={disprove.isPending}
        error={disprove.error}
        onYes={() => disprove.mutate()}
      />
    </div>
  )
}

/** "Disprove selected" for the Findings page's bulk bar: one disprove run for all of them. */
export function BulkDisproveButton({ ids, onDone }: { ids: number[]; onDone?: () => void }) {
  const qc = useQueryClient()
  const [open, setOpen] = useState(false)
  const run = useMutation({
    mutationFn: () => disproveFindings(ids),
    onSuccess: () => {
      setOpen(false)
      qc.invalidateQueries({ queryKey: ['launches'] })
      qc.invalidateQueries({ queryKey: ['finding-notes'] })
      onDone?.()
    },
  })
  return (
    <>
      <button type="button" className="text-xs font-medium text-muted-foreground hover:text-foreground" disabled={ids.length === 0 || ids.length > 20} onClick={() => setOpen(true)}
        title={ids.length > 20 ? 'At most 20 findings per run' : 'Before the report: a fresh agent tries to refute each one'}>
        Disprove selected
      </button>
      <Confirm
        open={open}
        onOpenChange={o => { setOpen(o); if (!o) run.reset() }}
        title={`Try to disprove ${ids.length} finding${ids.length === 1 ? '' : 's'}?`}
        body={`One fresh agent (about ${10 + 5 * ids.length} minutes) tries to refute #${[...ids].sort((a, b) => a - b).join(', #')} from the raw evidence and harmless replays with controls, and posts a verdict on each (survives, refuted or open proof gap). Findings are not changed: you decide. It sends read-only traffic to the targets.`}
        yes="Yes, disprove"
        pending={run.isPending}
        error={run.error}
        onYes={() => run.mutate()}
      />
    </>
  )
}

/** "Retest selected" for the Findings page's bulk bar: one run for all of them, after a yes/no. */
export function BulkRetestButton({ ids, onDone }: { ids: number[]; onDone?: () => void }) {
  const qc = useQueryClient()
  const [open, setOpen] = useState(false)
  const run = useMutation({
    mutationFn: () => retestFindings(ids),
    onSuccess: () => {
      setOpen(false)
      qc.invalidateQueries({ queryKey: ['launches'] })
      qc.invalidateQueries({ queryKey: ['finding-notes'] })
      onDone?.()
    },
  })
  return (
    <>
      <button type="button" className="text-xs font-medium text-muted-foreground hover:text-foreground" disabled={ids.length === 0 || ids.length > 20} onClick={() => setOpen(true)}
        title={ids.length > 20 ? 'At most 20 findings per retest' : undefined}>
        Retest selected
      </button>
      <Confirm
        open={open}
        onOpenChange={o => { setOpen(o); if (!o) run.reset() }}
        title={`Retest ${ids.length} finding${ids.length === 1 ? '' : 's'}?`}
        body={`One focused run (about ${10 + 5 * ids.length} minutes) retests #${[...ids].sort((a, b) => a - b).join(', #')}, posts each result to its finding and resolves the fixed ones. It sends traffic to the targets.`}
        yes="Yes, retest"
        pending={run.isPending}
        error={run.error}
        onYes={() => run.mutate()}
      />
    </>
  )
}
