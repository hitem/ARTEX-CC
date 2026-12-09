// Pages about one engagement (fork addition). With no engagement chosen in the top bar, the
// dashboard's home goes to the Overview, and any other engagement page asks which engagement to
// show instead of silently showing the one artex started on.
import type { ReactNode } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router-dom'
import { Layers } from 'lucide-react'
import { setSelectedTask, useEngagements, useSelectedTask, withTask } from '../lib/engagement'
import { Card, CardContent, CardHeader, CardTitle } from './ui/card'

export function RequireEngagement({ children, home = false }: { children: ReactNode; home?: boolean }) {
  const task = useSelectedTask()
  const location = useLocation()
  if (task !== null) return <>{children}</>
  if (home) return <Navigate to={`/overview${location.search}`} replace />
  return <ChooseEngagement />
}

function ChooseEngagement() {
  const list = useEngagements()
  const navigate = useNavigate()
  const location = useLocation()
  const pick = (id: number) => {
    setSelectedTask(id)
    navigate(withTask(location.pathname, location.search, id) + location.hash)
  }
  const items = [...(list.data ?? [])].sort((a, b) => b.id - a.id)
  return (
    <div className="p-6">
      <Card className="mx-auto max-w-2xl">
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Layers className="size-5" /> Choose an engagement</CardTitle>
          <p className="text-sm text-muted-foreground">This page shows one engagement. Pick it here or in the top bar; the Overview shows them all.</p>
        </CardHeader>
        <CardContent className="space-y-1">
          {list.isLoading && <div className="text-sm text-muted-foreground">Loading…</div>}
          {list.isError && <div className="text-sm text-destructive">Engagements could not be loaded.</div>}
          {items.map(e => (
            <button key={e.id} type="button" onClick={() => pick(e.id)}
              className="flex w-full items-center justify-between gap-3 rounded-md border border-border px-3 py-2 text-left text-sm hover:bg-muted">
              <span className="min-w-0 truncate"><span className="text-muted-foreground">#{e.id}</span> {e.goal || 'Untitled'}</span>
              <span className="shrink-0 text-xs text-muted-foreground">{e.finding_count} findings · {e.status}</span>
            </button>
          ))}
        </CardContent>
      </Card>
    </div>
  )
}
