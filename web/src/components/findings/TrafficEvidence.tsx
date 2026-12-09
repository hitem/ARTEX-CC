// A finding's recorded requests (fork addition): each links to Traffic and can be copied as curl;
// "Copy PoC script" copies them all, in order, as one bash script (lib/curl.ts).
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { Check, ExternalLink, FileCode, Terminal } from 'lucide-react'
import { toast } from 'sonner'
import { Badge } from '../ui/badge'
import { getTrafficDetail } from '../../lib/api'
import { toCurl, toPoCScript } from '../../lib/curl'
import type { TrafficBinding } from '../../lib/types'

async function copy(text: string, what: string) {
  if (!text) {
    toast.error(`Nothing to copy: the recorded request could not be read`)
    return false
  }
  await navigator.clipboard.writeText(text)
  toast.success(`Copied ${what}`)
  return true
}

export function TrafficEvidence({ bindings, title }: { bindings: TrafficBinding[]; title: string }) {
  const [done, setDone] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const flash = (k: string) => {
    setDone(k)
    setTimeout(() => setDone(d => (d === k ? null : d)), 1500)
  }
  const ordered = [...bindings].sort((a, b) => a.position - b.position || a.id - b.id)

  const copyOne = async (tb: TrafficBinding) => {
    try {
      const d = await getTrafficDetail(tb.snapshot_id)
      if (await copy(toCurl(d.request, d.url), 'curl command')) flash(tb.snapshot_id)
    } catch (e) {
      toast.error(`Could not read ${tb.snapshot_id}: ${String(e)}`)
    }
  }
  const copyAll = async () => {
    setBusy(true)
    try {
      const details = await Promise.all(ordered.map(tb => getTrafficDetail(tb.snapshot_id).catch(() => null)))
      const steps = ordered.flatMap((tb, i) => {
        const d = details[i]
        return d ? [{ raw: d.request, url: d.url, label: [tb.role, tb.note].filter(Boolean).join(': ').slice(0, 120) }] : []
      })
      const missing = ordered.length - steps.length
      if (await copy(steps.length ? toPoCScript(title, steps) : '', 'PoC script')) {
        flash('all')
        if (missing) toast.warning(`${missing} recorded request(s) could not be read and are left out`)
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <div>
      <div className="mb-2 flex items-center justify-between gap-2">
        <h3 className="text-xs font-medium uppercase tracking-wider text-muted-foreground">Traffic evidence ({bindings.length})</h3>
        <button
          type="button"
          disabled={busy}
          onClick={copyAll}
          title="Copy every recorded request of this finding, in order, as one bash script"
          className="flex items-center gap-1 rounded border px-2 py-0.5 text-xs text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-50"
        >
          {done === 'all' ? <Check className="h-3.5 w-3.5" /> : <FileCode className="h-3.5 w-3.5" />}
          Copy PoC script
        </button>
      </div>
      <div className="flex flex-col gap-2">
        {ordered.map(tb => (
          <div key={tb.id} className="flex items-center gap-2 rounded-md border border-border bg-muted px-3 py-2 text-sm">
            <Link to={`/traffic?selected=${tb.snapshot_id}`} className="flex min-w-0 flex-1 items-center gap-2 hover:underline">
              <ExternalLink className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
              <div className="min-w-0 flex-1">
                <span className="font-mono text-foreground">{tb.snapshot_id}</span>
                {tb.role && <Badge variant="default" className="ml-2">{tb.role}</Badge>}
                {tb.note && <p className="mt-0.5 truncate text-xs text-muted-foreground">{tb.note}</p>}
              </div>
            </Link>
            <button
              type="button"
              onClick={() => copyOne(tb)}
              title="Copy as curl"
              aria-label={`Copy ${tb.snapshot_id} as curl`}
              className="flex shrink-0 items-center gap-1 rounded px-1.5 py-0.5 text-xs text-muted-foreground hover:bg-background hover:text-foreground"
            >
              {done === tb.snapshot_id ? <Check className="h-3.5 w-3.5" /> : <Terminal className="h-3.5 w-3.5" />} curl
            </button>
          </div>
        ))}
      </div>
    </div>
  )
}
