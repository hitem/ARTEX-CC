// New engagements and browser-started runs (fork addition, api/launch.go).
import { AUTH_REQUIRED_EVENT } from '../auth'

export type ScopeKind = 'root_domain' | 'subdomain' | 'ip' | 'cidr' | 'company' | 'keyword'

export interface ScopeEntry {
  kind: ScopeKind
  value: string
}

export interface CredentialEntry {
  type: 'login' | 'api_key' | 'token'
  domain: string
  username?: string
  secret: string
  note?: string
}

export interface NewEngagement {
  goal: string
  description?: string
  scope: ScopeEntry[]
  goals?: string[]
  constraints?: { type: 'allow' | 'deny'; text: string }[]
  credentials?: CredentialEntry[]
  profile_id?: string
}

export interface LaunchRequest {
  id: string
  task_id: number
  profile_id: string
  profile_name?: string
  instructions: string
  minutes: number
  max_commands: number
  max_turns: number
  status: 'queued' | 'starting' | 'running' | 'paused' | 'stopping' | 'done' | 'failed' | 'cancelled'
  want?: 'pause' | 'resume'
  run?: string
  message?: string
  created: string
  updated: string
  /** A focused run about findings (api/finding_notes.go). */
  finding_ids?: number[]
  purpose?: 'retest' | 'ask' | 'disprove'
  request?: string
  /** When the run is done, a Disprove run is queued for its findings (api/auto_disprove.go). */
  auto_disprove?: boolean
}

export interface LaunchInput {
  task_id: number
  profile_id?: string
  instructions?: string
  minutes?: number
  max_commands?: number
  max_turns?: number
  auto_disprove?: boolean
}

/** The tickbox text and its cost, the same on every page that starts a run. */
export const AUTO_DISPROVE_LABEL = 'Try to disprove the findings when the run ends'
export const AUTO_DISPROVE_HINT =
  'A second, fresh agent tries to refute each finding from the raw evidence with harmless replays and posts a verdict on it (survives, refuted or open proof gap). Covers findings rated low and above (info findings are observations; disprove one by hand if needed). Adds up to 10 minutes + 5 minutes per finding, one run per 20 findings; it usually ends sooner. Skipped when you stop the run yourself.'

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, { ...init, headers: init?.body ? { 'Content-Type': 'application/json' } : undefined })
  if (res.status === 401) window.dispatchEvent(new Event(AUTH_REQUIRED_EVENT))
  if (!res.ok) {
    let message = `${res.status} ${res.statusText}`
    try {
      const body = await res.json()
      if (body?.error) message = body.error
    } catch {
      // keep the status text
    }
    throw new Error(message)
  }
  return (await res.json()) as T
}

export const createEngagement = (input: NewEngagement) =>
  request<{ task_id: number; exploration_id: number; problems?: string[] | null }>('/api/engagements', {
    method: 'POST',
    body: JSON.stringify(input),
  })
export const listLaunches = (task?: number, finding?: number) => {
  const q = new URLSearchParams()
  if (task) q.set('task', String(task))
  if (finding) q.set('finding', String(finding))
  const qs = q.toString()
  return request<{ requests: LaunchRequest[]; launcher_online: boolean; launcher_configured: boolean }>(qs ? `/api/launch?${qs}` : '/api/launch')
}
export const startLaunch = (input: LaunchInput) =>
  request<LaunchRequest>('/api/launch', { method: 'POST', body: JSON.stringify(input) })
export const pauseLaunch = (id: string) =>
  request<LaunchRequest>(`/api/launch/${encodeURIComponent(id)}/pause`, { method: 'POST' })
export const resumeLaunch = (id: string) =>
  request<LaunchRequest>(`/api/launch/${encodeURIComponent(id)}/resume`, { method: 'POST' })
export const stopLaunch = (id: string) =>
  request<LaunchRequest>(`/api/launch/${encodeURIComponent(id)}/stop`, { method: 'POST' })

// Two-part public suffixes, so app.example.co.uk is a subdomain and example.co.uk a root domain.
const TWO_PART = /\.(co|com|net|org|gov|ac|edu)\.[a-z]{2}$/i

/** Turns one line the operator typed into a scope entry: URLs lose scheme and path. */
export function guessScope(line: string): ScopeEntry | null {
  let v = line.trim()
  if (!v || v.startsWith('#')) return null
  if (/^\d{1,3}(\.\d{1,3}){3}\/\d{1,2}$/.test(v)) return { kind: 'cidr', value: v }
  v = v.replace(/^[a-z]+:\/\//i, '').replace(/[/?#].*$/, '')
  if (/^\d{1,3}(\.\d{1,3}){3}(:\d+)?$/.test(v)) return { kind: 'ip', value: v.replace(/:\d+$/, '') }
  v = v.replace(/:\d+$/, '').toLowerCase()
  if (v.startsWith('*.')) return { kind: 'subdomain', value: v }
  if (/^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(v)) {
    const labels = v.split('.').length
    const root = TWO_PART.test(v) ? 3 : 2
    return { kind: labels <= root ? 'root_domain' : 'subdomain', value: v }
  }
  return { kind: 'keyword', value: line.trim() }
}
