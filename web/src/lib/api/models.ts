// Models page: sign-ins and API keys for agents (fork addition, api/models.go). Secrets never come
// back from the server; the page only sees whether one is stored.
import { AUTH_REQUIRED_EVENT } from '../auth'

export interface ModelKind {
  id: string
  label: string
  runtime: 'claude' | 'codex' | 'copilot'
  login?: 'code' | 'address'
  key?: 'required' | 'optional'
  key_hint?: string
  base_url?: boolean
}

export interface ModelTest {
  ok: boolean
  at: string
  message: string
}

export interface ModelProfile {
  id: string
  kind: string
  name: string
  model?: string
  base_url?: string
  default?: boolean
  created: string
  updated: string
  signed_in?: string
  last_test?: ModelTest
  has_secret: boolean
  exception?: string
  available?: { id: string; label?: string }[]
  available_at?: string
}

export interface ModelsState {
  profiles: ModelProfile[]
  kinds: ModelKind[]
  engagements: Record<string, string>
  key_set: boolean
  runtimes: Record<string, string>
}

export interface ModelLogin {
  state: 'none' | 'starting' | 'waiting' | 'finishing' | 'done' | 'failed'
  message?: string
  url?: string
  paste?: 'code' | 'address'
  started?: string
}

export interface ModelInput {
  kind?: string
  name?: string
  model?: string
  base_url?: string
  secret?: string
  default?: boolean
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: init?.body ? { 'Content-Type': 'application/json' } : undefined,
  })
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
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

const json = (method: string, body?: unknown): RequestInit => ({
  method,
  body: body === undefined ? undefined : JSON.stringify(body),
})

export const getModels = () => request<ModelsState>('/api/models')
export const createModel = (input: ModelInput) => request<ModelProfile>('/api/models', json('POST', input))
export const updateModel = (id: string, input: ModelInput) =>
  request<ModelProfile>(`/api/models/${encodeURIComponent(id)}`, json('PATCH', input))
export const deleteModel = (id: string) => request<void>(`/api/models/${encodeURIComponent(id)}`, json('DELETE'))
export const startModelLogin = (id: string) =>
  request<ModelLogin>(`/api/models/${encodeURIComponent(id)}/login`, json('POST'))
export const getModelLogin = (id: string) => request<ModelLogin>(`/api/models/${encodeURIComponent(id)}/login`)
export const finishModelLogin = (id: string, input: string) =>
  request<ModelLogin>(`/api/models/${encodeURIComponent(id)}/login/finish`, json('POST', { input }))
export const cancelModelLogin = (id: string) =>
  request<void>(`/api/models/${encodeURIComponent(id)}/login`, json('DELETE'))
export const testModel = (id: string) => request<ModelTest>(`/api/models/${encodeURIComponent(id)}/test`, json('POST'))
export const setEngagementModel = (taskId: number, profileId: string) =>
  request<{ engagements: Record<string, string> }>('/api/models/engagement', json('PUT', { task_id: taskId, profile_id: profileId }))
export const refreshModels = (id: string) =>
  request<ModelProfile>(`/api/models/${encodeURIComponent(id)}/models`, json('POST'))
