// PoCs (fork addition, api/pocs.go): per finding, what can reproduce it. Used by the PoCs tab and
// the finding panel.
import { toPoCScript } from './curl'
import type { FindingDetail, TrafficBinding, TrafficDetail } from './types'

export interface PoCFile {
  id: string
  name: string
  kind: string
  size: number
  when: string
}

/** An agent's PoC write-up in the finding's thread (markdown with the commands in code blocks). */
export interface PoCNote {
  id: number
  kind: string
  body: string
  when: string
}

export interface PoCFinding {
  task_id: number
  engagement: string
  finding_id: number
  name: string
  severity: string
  resolved?: boolean
  /** Recorded requests bound to the finding: a runnable PoC can be built from them. */
  requests: number
  /** The newest poc_check result in its write-ups: the script was run as attack and control. */
  check?: 'verified' | 'not verified'
  writeups: PoCNote[]
  pocs: PoCFile[]
  outputs: PoCFile[]
  notes: PoCFile[]
}

export interface PoCWritten {
  task_id: number
  engagement: string
  path: string
  when: string
  worker?: string
}

export interface PoCReport {
  findings: PoCFinding[]
  unsaved: PoCWritten[]
}

export interface PoCContent {
  id: string
  name: string
  kind: string
  size: number
  truncated: boolean
  binary?: boolean
  text?: string
}

async function json<T>(res: Response): Promise<T> {
  if (!res.ok) {
    let msg = `${res.status} ${res.statusText}`
    try {
      const b = await res.json()
      if (b?.error) msg = b.error
    } catch {
      // keep the status text
    }
    throw new Error(msg)
  }
  return (await res.json()) as T
}

/** Scoped to an engagement explicitly (?task wins over the header), so the Overview can show any. */
const scoped = (path: string, task?: number | null) => (task ? `${path}${path.includes('?') ? '&' : '?'}task=${task}` : path)

export const getPoCs = (task?: number | null) => fetch(scoped('/api/pocs', task)).then(r => json<PoCReport>(r))

export const getPoCContent = (id: string) => fetch(`/api/pocs/content?id=${encodeURIComponent(id)}`).then(r => json<PoCContent>(r))

export const savePoC = (finding: number, task: number, text: string, name?: string) =>
  fetch(scoped(`/api/findings/${finding}/poc`, task), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name, text }),
  }).then(r => json<{ id: string; name: string }>(r))

/** A bash script that replays the finding's recorded requests in order, and how many were left out. */
export async function pocFromRequests(finding: number, task: number | null, title: string, bindings?: TrafficBinding[]) {
  const list = bindings ?? (await fetch(scoped(`/api/findings/${finding}`, task)).then(r => json<FindingDetail>(r))).traffic_bindings ?? []
  const ordered = [...list].sort((a, b) => a.position - b.position || a.id - b.id)
  const details = await Promise.all(
    ordered.map(tb => fetch(`/api/traffic/${encodeURIComponent(tb.snapshot_id)}`).then(r => json<TrafficDetail>(r)).catch(() => null)),
  )
  const steps = ordered.flatMap((tb, i) => {
    const d = details[i]
    return d ? [{ raw: d.request, url: d.url, label: [tb.role, tb.note].filter(Boolean).join(': ').slice(0, 120) }] : []
  })
  return { script: steps.length ? toPoCScript(title, steps) : '', missing: ordered.length - steps.length }
}

export function download(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }))
  const a = document.createElement('a')
  a.href = url
  a.download = name.replace(/[^A-Za-z0-9._-]/g, '_') || 'poc.txt'
  a.click()
  URL.revokeObjectURL(url)
}
