import { useEffect, useRef, useSyncExternalStore } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'

// Engagement scoping for the web UI.
//
// The server binds MCP tools to one engagement, but the UI can browse any of
// them: every /api/ request carries the selected task id in the X-Artex-Task
// header, and the server scopes that request to it. The selection lives in the
// URL (?task=<id>) so views are bookmarkable and tabs are independent; the last
// choice is remembered as the default for new tabs. Selecting an engagement in
// the UI never changes what the MCP tools (and agents) are working on.

export const TASK_HEADER = 'X-Artex-Task'
const STORAGE_KEY = 'artex.selectedTask'

export interface EngagementListItem {
  id: number
  goal: string
  description: string
  status: string
  exploration_id: number
  created_at: string
  node_count: number
  finding_count: number
  asset_count: number
  goals_met: boolean
  default: boolean
}

export function parseTaskId(v: string | null | undefined): number | null {
  if (!v) return null
  const n = Number(v)
  return Number.isInteger(n) && n > 0 ? n : null
}

function initialTask(): number | null {
  if (typeof window === 'undefined') return null
  const fromUrl = parseTaskId(new URLSearchParams(window.location.search).get('task'))
  if (fromUrl !== null) return fromUrl
  try {
    return parseTaskId(window.localStorage.getItem(STORAGE_KEY))
  } catch {
    return null
  }
}

let selected: number | null = initialTask()
const listeners = new Set<() => void>()

export function getSelectedTask(): number | null {
  return selected
}

export function setSelectedTask(id: number | null): void {
  if (id === selected) return
  selected = id
  try {
    if (id === null) window.localStorage.removeItem(STORAGE_KEY)
    else window.localStorage.setItem(STORAGE_KEY, String(id))
  } catch {
    // storage unavailable (private mode): the URL still carries the selection
  }
  listeners.forEach(l => l())
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function useSelectedTask(): number | null {
  return useSyncExternalStore(subscribe, getSelectedTask, getSelectedTask)
}

function isApiPath(pathname: string): boolean {
  const base = (import.meta.env.BASE_URL ?? '/').replace(/\/?$/, '/')
  return pathname.startsWith('/api/') || pathname.startsWith(`${base}api/`)
}

/** Adds the selected engagement to every same-origin /api/ request. */
export function installEngagementFetch(): void {
  const realFetch = window.fetch.bind(window)
  window.fetch = (input: RequestInfo | URL, init?: RequestInit) => {
    const task = selected
    if (task === null) return realFetch(input, init)
    const raw = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    let url: URL
    try {
      url = new URL(raw, window.location.origin)
    } catch {
      return realFetch(input, init)
    }
    if (url.origin !== window.location.origin || !isApiPath(url.pathname)) return realFetch(input, init)
    const headers = new Headers(init?.headers ?? (input instanceof Request ? input.headers : undefined))
    if (!headers.has(TASK_HEADER)) headers.set(TASK_HEADER, String(task))
    return realFetch(input, { ...init, headers })
  }
}

async function fetchEngagements(): Promise<EngagementListItem[]> {
  const res = await fetch('/api/engagements')
  if (!res.ok) throw new Error(`${res.status} ${res.statusText}`)
  return res.json()
}

export function useEngagements() {
  return useQuery({ queryKey: ['engagements'], queryFn: fetchEngagements, refetchInterval: 15_000 })
}

/** The engagement currently shown: the selection, or the server default. */
export function useCurrentEngagement() {
  const task = useSelectedTask()
  const list = useEngagements()
  const items = list.data ?? []
  const current = items.find(e => e.id === task) ?? items.find(e => e.default) ?? null
  return { current, engagements: items, query: list }
}

/** Where the x in the top bar goes: the Overview, with the engagement closed (useEngagementSync). */
export const CLOSE_ENGAGEMENT = { pathname: '/overview', state: { closeEngagement: true } } as const

/** Builds a URL for path with ?task set, keeping other query params. */
export function withTask(path: string, search: string, task: number | null): string {
  const params = new URLSearchParams(search)
  if (task === null) params.delete('task')
  else params.set('task', String(task))
  const qs = params.toString()
  return qs ? `${path}?${qs}` : path
}

/**
 * Keeps the URL and the selection in step: a ?task in the URL wins (bookmarks,
 * shared links), navigation that drops it gets it back, and switching
 * engagements clears cached data so no view shows the previous one's data.
 */
export function useEngagementSync(): void {
  const location = useLocation()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const task = useSelectedTask()
  const { engagements, query } = useCurrentEngagement()

  // The URL chooses the engagement only when the URL itself changed (a link, a bookmark, back);
  // when the choice changed (picked, or closed with the x) the URL follows it. Without this, closing
  // an engagement was undone at once by the ?task still in the address.
  const lastSearch = useRef<string | null>(null)
  useEffect(() => {
    const searchChanged = lastSearch.current !== location.search
    lastSearch.current = location.search
    // Closing the engagement (closeEngagement): navigation and clearing in one step.
    if ((location.state as { closeEngagement?: boolean } | null)?.closeEngagement) {
      if (task !== null) setSelectedTask(null)
      return
    }
    const fromUrl = parseTaskId(new URLSearchParams(location.search).get('task'))
    if (fromUrl !== null && fromUrl !== getSelectedTask()) {
      if (searchChanged) setSelectedTask(fromUrl)
      else navigate(withTask(location.pathname, location.search, task) + location.hash, { replace: true })
      return
    }
    if (fromUrl === null && task !== null) {
      navigate(withTask(location.pathname, location.search, task) + location.hash, { replace: true })
    }
  }, [location.pathname, location.search, location.hash, location.state, task, navigate])

  // A remembered engagement that no longer exists falls back to the default.
  useEffect(() => {
    if (!query.isSuccess || task === null) return
    if (!engagements.some(e => e.id === task)) {
      setSelectedTask(null)
      navigate(withTask(location.pathname, location.search, null) + location.hash, { replace: true })
    }
  }, [query.isSuccess, engagements, task, navigate, location.pathname, location.search, location.hash])

  const previous = useRef(task)
  useEffect(() => {
    if (previous.current === task) return
    previous.current = task
    // reset (not just invalidate) so views drop the previous engagement's data
    // at once instead of showing it until the refetch lands
    qc.resetQueries({ predicate: q => q.queryKey[0] !== 'engagements' })
  }, [task, qc])
}
