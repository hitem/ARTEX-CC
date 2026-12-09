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
import { CLOSE_ENGAGEMENT, setSelectedTask, useCurrentEngagement, useSelectedTask, withTask } from '../lib/engagement'
import { truncate } from '../lib/format'

export function EngagementPicker() {
  const { current, engagements, query } = useCurrentEngagement()
  const navigate = useNavigate()
  const location = useLocation()

  const pinned = useSelectedTask()

  function select(id: number) {
    setSelectedTask(id)
    navigate(withTask(location.pathname, location.search, id) + location.hash)
  }

  function clear() {
    navigate(withTask(CLOSE_ENGAGEMENT.pathname, location.search, null), { state: CLOSE_ENGAGEMENT.state })
  }


  // Nothing chosen means nothing chosen: engagement pages ask, home is the Overview (RequireEngagement).
  const chosen = pinned === null ? null : current
  const label = chosen ? `#${chosen.id} ${truncate(chosen.goal || 'Untitled', 36)}` : query.isLoading && pinned !== null ? 'Loading…' : 'Choose engagement'
  return (
    <div className="flex items-center">
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="sm" className="max-w-[18rem] gap-2" aria-label="Select engagement">
          <Layers className="size-4 shrink-0 text-muted-foreground" />
          <span className="truncate">{label}</span>
          <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-80 min-w-80">
        <DropdownMenuLabel>Engagements</DropdownMenuLabel>
        {engagements.map(e => (
          <DropdownMenuItem key={e.id} onSelect={() => select(e.id)} className="flex items-start gap-2">
            <Check className={`mt-0.5 size-4 shrink-0 ${chosen?.id === e.id ? 'opacity-100' : 'opacity-0'}`} />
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
          <DropdownMenuItem onSelect={() => clear()}>Close this engagement</DropdownMenuItem>
        )}
        <DropdownMenuItem onSelect={() => navigate(withTask('/engagements', location.search, chosen?.id ?? null))}>
          Manage engagements…
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
    {pinned !== null && (
      <Button variant="ghost" size="icon" className="size-7" onClick={() => clear()}
        aria-label="Close this engagement" title="Close this engagement and go to the Overview">
        <X className="size-3.5" />
      </Button>
    )}
    </div>
  )
}
