import type { ResolutionStatus } from '../findingStatus'

// REST client for finding resolution. The engagement scope header is added by
// the global fetch wrapper in lib/engagement.ts.

export interface ResolutionResult {
  status: string
  updated: number
}

async function post(path: string, body: unknown): Promise<ResolutionResult> {
  const res = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    let message = `${res.status} ${res.statusText}`
    try {
      const data = await res.json()
      if (data?.error) message = data.error
    } catch {
      // keep the status text
    }
    throw new Error(message)
  }
  return (await res.json()) as ResolutionResult
}

/** Resolves every id (all-or-nothing on the server). */
export function resolveFindings(ids: number[], status: ResolutionStatus, note: string) {
  if (ids.length === 1) return post(`/api/findings/${ids[0]}/resolve`, { status, note })
  return post('/api/findings/resolve', { ids, status, note })
}

/** Reopens every resolved id; ids that are not resolved are left alone. */
export function reopenFindings(ids: number[], note: string) {
  if (ids.length === 1) return post(`/api/findings/${ids[0]}/reopen`, { note })
  return post('/api/findings/reopen', { ids, note })
}
