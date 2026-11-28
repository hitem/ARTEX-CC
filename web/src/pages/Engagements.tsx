import { useNavigate } from 'react-router-dom'
import { Badge } from '../components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../components/ui/table'
import { setSelectedTask, useCurrentEngagement, withTask } from '../lib/engagement'
import { timeAgo } from '../lib/format'

export default function Engagements() {
  const { current, engagements, query } = useCurrentEngagement()
  const navigate = useNavigate()

  function open(id: number) {
    setSelectedTask(id)
    navigate(withTask('/', '', id))
  }

  return (
    <div className="space-y-4 p-3 md:p-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground md:text-2xl">Engagements</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          Pick an engagement to view its dashboard, findings, assets and coverage. Viewing one here does not change
          which engagement MCP agents work on (that is the one marked MCP default, or whatever an agent switched to).
        </p>
      </div>

      {query.isError && (
        <div className="rounded-lg border border-rose-200 bg-rose-50 p-4 dark:border-rose-800/50 dark:bg-rose-900/20">
          <p className="text-sm text-rose-600 dark:text-rose-400">
            Failed to load engagements: {(query.error as Error).message}
          </p>
        </div>
      )}

      <div className="overflow-x-auto rounded-lg border">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-16">ID</TableHead>
              <TableHead>Goal</TableHead>
              <TableHead className="w-24">Status</TableHead>
              <TableHead className="w-24 text-right">Findings</TableHead>
              <TableHead className="w-24 text-right">Assets</TableHead>
              <TableHead className="w-24 text-right">Nodes</TableHead>
              <TableHead className="w-32">Created</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {query.isLoading && (
              <TableRow>
                <TableCell colSpan={7} className="text-muted-foreground">
                  Loading…
                </TableCell>
              </TableRow>
            )}
            {engagements.map(e => (
              <TableRow
                key={e.id}
                onClick={() => open(e.id)}
                onKeyDown={ev => {
                  if (ev.key === 'Enter' || ev.key === ' ') {
                    ev.preventDefault()
                    open(e.id)
                  }
                }}
                tabIndex={0}
                aria-selected={current?.id === e.id}
                className={`cursor-pointer ${current?.id === e.id ? 'bg-muted/60' : ''}`}
              >
                <TableCell className="font-mono text-muted-foreground">#{e.id}</TableCell>
                <TableCell>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{e.goal || 'Untitled'}</span>
                    {current?.id === e.id && <Badge variant="secondary">viewing</Badge>}
                    {e.default && <Badge variant="outline">MCP default</Badge>}
                    {e.goals_met && <Badge variant="get">goals met</Badge>}
                  </div>
                  {e.description && (
                    <div className="mt-0.5 line-clamp-1 text-xs text-muted-foreground">{e.description}</div>
                  )}
                </TableCell>
                <TableCell>{e.status}</TableCell>
                <TableCell className="text-right tabular-nums">{e.finding_count}</TableCell>
                <TableCell className="text-right tabular-nums">{e.asset_count}</TableCell>
                <TableCell className="text-right tabular-nums">{e.node_count}</TableCell>
                <TableCell className="text-muted-foreground">{e.created_at ? timeAgo(e.created_at) : '—'}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </div>
  )
}
