import { Check, ChevronsUpDown, Layers, X } from 'lucide-react'
import { useLocation, useNavigate } from 'react-router-dom'
import { Button } from './ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from './ui/dropdown-menu'
import { setSelectedTask, useCurrentEngagement, useSelectedTask, withTask } from '../lib/engagement'
import { truncate } from '../lib/format'

export function EngagementPicker() {
  const { current, engagements, query } = useCurrentEngagement()
  const navigate = useNavigate()
  const location = useLocation()

  const pinned = useSelectedTask()

  function select(id: number | null) {
    setSelectedTask(id)
    navigate(withTask(location.pathname, location.search, id) + location.hash)
  }

  const label = current ? `#${current.id} ${truncate(current.goal || 'Untitled', 36)}` : query.isLoading ? 'Loading…' : 'No engagement'

  // No engagement chosen: the views follow the active one (where the agents work), marked "active".
  const following = pinned === null && current !== null
  return (
    <div className="flex items-center">
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="sm" className="max-w-[18rem] gap-2" aria-label="Select engagement">
          <Layers className="size-4 shrink-0 text-muted-foreground" />
          <span className="truncate">{label}</span>
          {following && <span className="shrink-0 rounded bg-muted px-1 text-[10px] text-muted-foreground" title="No engagement chosen: showing the active one">active</span>}
          <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-80 min-w-80">
        <DropdownMenuLabel>Engagements</DropdownMenuLabel>
        {engagements.map(e => (
          <DropdownMenuItem key={e.id} onSelect={() => select(e.id)} className="flex items-start gap-2">
            <Check className={`mt-0.5 size-4 shrink-0 ${current?.id === e.id ? 'opacity-100' : 'opacity-0'}`} />
            <div className="min-w-0 flex-1">
              <div className="truncate text-sm">
                <span className="text-muted-foreground">#{e.id}</span> {e.goal || 'Untitled'}
              </div>
              <div className="text-xs text-muted-foreground">
                {e.finding_count} findings · {e.asset_count} assets · {e.status}
                {e.default && ' · MCP default'}
              </div>
            </div>
          </DropdownMenuItem>
        ))}
        {query.isError && <div className="px-2 py-1.5 text-xs text-rose-500">Failed to load engagements</div>}
        <DropdownMenuSeparator />
        {pinned !== null && (
          <DropdownMenuItem onSelect={() => select(null)}>Show the active engagement</DropdownMenuItem>
        )}
        <DropdownMenuItem onSelect={() => navigate(withTask('/engagements', location.search, current?.id ?? null))}>
          Manage engagements…
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
    {pinned !== null && (
      <Button variant="ghost" size="icon" className="size-7" onClick={() => select(null)}
        aria-label="Clear the chosen engagement" title="Clear the choice: show the active engagement">
        <X className="size-3.5" />
      </Button>
    )}
    </div>
  )
}
