// Overview of every engagement: runs, requests, commands, files, installs (fork addition,
// api/runs.go).
import { AUTH_REQUIRED_EVENT } from '../auth'
import type { Activity } from '../types'

export interface ToolCount {
  tool: string
  kind: string
  count: number
}

export interface OverviewEngagement {
  task_id: number
  name: string
  status: string
  requests: number
  hosts: number
  errors: number
  activity: Record<string, number>
  tools: ToolCount[] | null
  runs: number
  findings?: number
  severity?: Record<string, number> | null
  pocs?: number
  pocs_unsaved?: number
  last?: string
}

export interface RunInfo {
  run: string
  label?: string
  ip?: string
  task_id: number
  started: string
  stopped?: string
  installs?: number
  files?: number
  note?: string
}

export interface OverviewRun extends RunInfo {
  requests: number
  hosts: number
  errors: number
}

export interface Overview {
  totals: Record<string, number>
  engagements: OverviewEngagement[] | null
  runs: OverviewRun[] | null
  untagged_requests: number
  active_task_id: number
}

export interface TagHost {
  host: string
  requests: number
  errors: number
}

export interface RunDetail {
  run: RunInfo
  activity?: Activity[] | null
  hosts?: TagHost[] | null
}

async function request<T>(path: string): Promise<T> {
  const res = await fetch(path)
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

export type DetailKind = 'requests' | 'command' | 'mcp' | 'file_read' | 'file_write' | 'install'

export interface OverviewItem extends Activity {
  task_id: number
  engagement: string
}

export interface OverviewItems {
  kind: DetailKind
  items?: OverviewItem[] | null
  hosts?: (TagHost & { task_id: number; engagement: string })[] | null
}

export function getOverviewItems(kind: DetailKind, task?: number | null, tool?: string) {
  const q = new URLSearchParams({ kind })
  if (task) q.set('task', String(task))
  if (tool) q.set('tool', tool)
  return request<OverviewItems>(`/api/overview/items?${q}`)
}

export function getOverview() {
  return request<Overview>('/api/overview')
}

export function getRunDetail(run: string) {
  return request<RunDetail>(`/api/overview/run?run=${encodeURIComponent(run)}`)
}

/** One PoC (api/pocs.go): saved = evidence linked to a finding; written = a PoC-like file an agent wrote. */
export interface PoCItem {
  source: 'saved' | 'written'
  task_id: number
  engagement: string
  id?: string
  finding_id?: number
  finding_name?: string
  severity?: string
  kind?: string
  name: string
  size?: number
  when: string
  worker?: string
  saved?: boolean
}

export function getPoCs(task?: number | null) {
  return request<{ items: PoCItem[] | null }>(task ? `/api/pocs?task=${task}` : '/api/pocs')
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

export function getPoCContent(id: string) {
  return request<PoCContent>(`/api/pocs/content?id=${encodeURIComponent(id)}`)
}

export interface TaskFinding {
  id: number
  name?: string
  vulnclass: string
  severity: string
  summary: string
  status: string
  dismissed: boolean
  merged_into: number
  created_at?: string
}

/** One engagement's findings (the Findings page's list, for any engagement). */
export function getTaskFindings(task: number) {
  return request<TaskFinding[]>(`/api/findings?task=${task}`)
}
