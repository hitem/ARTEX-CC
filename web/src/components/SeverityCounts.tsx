// Open findings by severity as coloured counts: critical / high / medium / low (fork addition).
import { cn } from '../lib/utils'

const LEVELS = [
  { key: 'critical', short: 'C', color: 'text-red-500' },
  { key: 'high', short: 'H', color: 'text-orange-500' },
  { key: 'medium', short: 'M', color: 'text-amber-500' },
  { key: 'low', short: 'L', color: 'text-sky-500' },
] as const

export function SeverityCounts({ counts, className }: { counts?: Record<string, number> | null; className?: string }) {
  const c = counts ?? {}
  const info = c.info ?? 0
  const title = [...LEVELS.map(l => `${c[l.key] ?? 0} ${l.key}`), `${info} info`].join(', ')
  return (
    <span className={cn('inline-flex items-center gap-0.5 font-mono tabular-nums', className)} title={title} aria-label={`Findings: ${title}`}>
      {LEVELS.map((l, i) => (
        <span key={l.key} className="inline-flex items-center gap-0.5">
          {i > 0 && <span className="text-muted-foreground/50">/</span>}
          <span className={(c[l.key] ?? 0) > 0 ? cn('font-semibold', l.color) : 'text-muted-foreground/50'}>{c[l.key] ?? 0}</span>
        </span>
      ))}
    </span>
  )
}
