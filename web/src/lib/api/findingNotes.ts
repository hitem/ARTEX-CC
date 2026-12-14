// A finding's thread and focused agent runs (fork addition, api/finding_notes.go).
import { AUTH_REQUIRED_EVENT } from '../auth'
import type { LaunchRequest } from './launch'

export interface FindingNote {
  id: number
  finding_id: number
  author: 'operator' | 'agent'
  kind: string
  body: string
  launch_id?: string
  created_at: string
}

export interface FindingWorkInput {
  purpose: 'retest' | 'ask' | 'disprove'
  text?: string
  minutes?: number
  profile_id?: string
}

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

const post = (body: unknown): RequestInit => ({ method: 'POST', body: JSON.stringify(body) })

export const listFindingNotes = (id: number) => request<{ notes: FindingNote[] }>(`/api/findings/${id}/notes`)
export const addFindingNote = (id: number, body: string) => request<FindingNote>(`/api/findings/${id}/notes`, post({ body }))
export const startFindingWork = (id: number, input: FindingWorkInput) =>
  request<{ launch: LaunchRequest; note: FindingNote }>(`/api/findings/${id}/work`, post(input))
export const disproveFindings = (ids: number[], minutes?: number) =>
  request<{ launch: LaunchRequest }>('/api/findings/disprove', post({ ids, minutes }))
export const retestFindings = (ids: number[], minutes?: number) =>
  request<{ launch: LaunchRequest }>('/api/findings/retest', post({ ids, minutes }))
