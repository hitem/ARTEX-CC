import { useQuery } from '@tanstack/react-query'
import { ShieldAlert } from 'lucide-react'
import { Link } from 'react-router-dom'
import { timeAgo } from '../lib/format'

// Fork addition (traffic/injection.go): target responses the recording proxy flagged as suspected
// prompt injection in the last 24 hours. Agents are warned in their tool results; this tells the
// operator.

interface Suspect {
  exchange_id: string
  at: string
  host: string
  url: string
  level: string
  signals: { id: string; excerpt?: string }[]
}

async function getSuspects(): Promise<Suspect[]> {
  const res = await fetch('/api/traffic/injection-suspects?limit=20')
  if (!res.ok) return []
  const body = (await res.json()) as { suspects?: Suspect[] }
  return body.suspects ?? []
}

const DAY_MS = 24 * 60 * 60 * 1000

export function InjectionBanner() {
  const q = useQuery({ queryKey: ['injection-suspects'], queryFn: getSuspects, refetchInterval: 15_000 })
  const recent = (q.data ?? []).filter((s) => Date.now() - new Date(s.at).getTime() < DAY_MS)
  if (recent.length === 0) return null
  const last = recent[0]
  return (
    <div
      role="alert"
      className="no-print flex flex-wrap items-center justify-center gap-2 border-b border-amber-500/30 bg-amber-500/15 px-4 py-1.5 text-xs text-amber-800 dark:text-amber-300"
    >
      <ShieldAlert className="h-3.5 w-3.5" />
      <span>
        Suspected prompt injection in {recent.length} target response{recent.length === 1 ? '' : 's'} (24 h). Latest:{' '}
        <span className="font-mono">{last.host}</span> ({last.signals.map((s) => s.id).join(', ')}), {timeAgo(last.at)}.
      </span>
      <Link className="underline" to={`/traffic?host=${encodeURIComponent(last.host)}&selected=${encodeURIComponent(last.exchange_id)}`}>
        Open
      </Link>
    </div>
  )
}
