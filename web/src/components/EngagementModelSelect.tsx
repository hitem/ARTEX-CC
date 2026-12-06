// The model one engagement uses (fork addition, api/models.go): the system-wide default unless
// this engagement picks another one. Shown on the engagement's dashboard.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Cpu } from 'lucide-react'
import { Link } from 'react-router-dom'
import { getModels, setEngagementModel } from '../lib/api/models'

export function EngagementModelSelect({ taskId }: { taskId: number }) {
  const qc = useQueryClient()
  const { data } = useQuery({ queryKey: ['models'], queryFn: getModels })
  const set = useMutation({
    mutationFn: (profile: string) => setEngagementModel(taskId, profile),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['models'] }),
  })
  if (!data) return null
  if (!data.profiles.length) {
    return (
      <Link to="/models" className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
        <Cpu className="size-3.5" /> No model yet: add one
      </Link>
    )
  }
  const def = data.profiles.find(p => p.default)
  return (
    <label className="inline-flex items-center gap-2 text-xs text-muted-foreground">
      <Cpu className="size-3.5" />
      <span>Model</span>
      <select
        aria-label="Model for this engagement"
        className="h-7 rounded-md border border-input bg-background px-2 text-xs text-foreground"
        value={data.engagements[String(taskId)] ?? ''}
        disabled={set.isPending}
        onChange={e => set.mutate(e.target.value)}
      >
        <option value="">Default{def ? ` (${def.name})` : ''}</option>
        {data.profiles.map(p => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </select>
    </label>
  )
}
