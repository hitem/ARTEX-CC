// An engagement's source code (fork addition, api/source.go). Every request is scoped to the
// selected engagement by the global fetch wrapper; pass `task` to aim at another one (New
// engagement, right after creating it).
import { AUTH_REQUIRED_EVENT } from '../auth'

export interface SourceVersion {
  version: string
  kind: 'github' | 'gitlab' | 'upload'
  repo?: string
  url?: string
  ref?: string
  commit?: string
  upload?: string
  archive_sha256: string
  files: number
  bytes: number
  skipped?: string[]
  skipped_count: number
  deleted?: string[]
  created: string
  evidence_id?: string
  fact_id?: number
}

export interface SourceState {
  current: string
  versions: SourceVersion[]
  importing: boolean
}

export interface SourceEntry {
  name: string
  type: 'file' | 'dir'
  size: number
  modified: string
}

export const MAX_SOURCE_UPLOAD = 500 * 1024 * 1024
export const MAX_SOURCE_PREVIEW = 2 * 1024 * 1024

async function check(res: Response) {
  if (res.status === 401) window.dispatchEvent(new Event(AUTH_REQUIRED_EVENT))
  if (res.ok) return res
  let message = `${res.status} ${res.statusText}`
  try {
    const body = await res.json()
    if (body?.error) message = body.error
  } catch {
    // keep the status text
  }
  throw new Error(message)
}

const withTask = (url: string, task?: number) => (task ? `${url}${url.includes('?') ? '&' : '?'}task=${task}` : url)
const q = (path: string) => `?path=${encodeURIComponent(path)}`

export async function getSource(): Promise<SourceState> {
  return (await (await check(await fetch('/api/source'))).json()) as SourceState
}

export async function addSourceLink(input: { url: string; ref?: string; token?: string }, task?: number): Promise<SourceVersion> {
  const res = await fetch(withTask('/api/source/link', task), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input),
  })
  return (await (await check(res)).json()) as SourceVersion
}

export async function uploadSource(file: File, task?: number): Promise<SourceVersion> {
  if (file.size > MAX_SOURCE_UPLOAD) throw new Error('The archive is larger than 500 MB')
  const res = await fetch(withTask(`/api/source/upload?name=${encodeURIComponent(file.name)}`, task), { method: 'PUT', body: file })
  return (await (await check(res)).json()) as SourceVersion
}

export async function listSource(path: string): Promise<SourceEntry[]> {
  return ((await (await check(await fetch(`/api/source/tree${q(path)}`))).json()) as SourceEntry[] | null) ?? []
}

export function sourceFileUrl(path: string, download = false) {
  return `/api/source/file${q(path)}${download ? '&download=1' : ''}`
}

export async function readSourceFile(path: string): Promise<{ text: string; truncated: boolean }> {
  const res = await check(await fetch(sourceFileUrl(path)))
  return { text: await res.text(), truncated: res.headers.get('X-Artex-Truncated') === '1' }
}

export async function deleteSourcePath(path: string) {
  await check(await fetch(`/api/source/file${q(path)}`, { method: 'DELETE' }))
}

export async function setCurrentSource(version: string) {
  await check(
    await fetch('/api/source/current', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ version }),
    }),
  )
}

export async function deleteSourceVersion(version: string) {
  await check(await fetch(`/api/source/versions/${encodeURIComponent(version)}`, { method: 'DELETE' }))
}

export async function deleteAllSource() {
  await check(await fetch('/api/source', { method: 'DELETE' }))
}

export function formatBytes(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  const units = ['KB', 'MB', 'GB', 'TB']
  let value = bytes / 1024
  let i = 0
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024
    i++
  }
  return `${value.toFixed(value < 10 ? 1 : 0)} ${units[i]}`
}

/** One line naming where a version came from. */
export function describeSource(v: SourceVersion) {
  if (v.kind === 'upload') return `Uploaded archive ${v.upload ?? ''}`.trim()
  return `${v.kind === 'github' ? 'GitHub' : 'GitLab'} ${v.repo}${v.ref ? ` (${v.ref})` : ''} @ ${(v.commit ?? '').slice(0, 12)}`
}
