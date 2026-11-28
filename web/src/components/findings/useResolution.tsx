import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { toast } from 'sonner'
import { reopenFindings, resolveFindings } from '../../lib/api/findingStatus'
import type { ResolutionAction } from '../../lib/findingStatus'
import { ResolveDialog } from './ResolveDialog'

// Query keys that show finding status or counts; refreshed after a change.
const INVALIDATE = ['findings', 'asset-findings', 'engagement', 'activity', 'search']

interface Vars {
  ids: number[]
  action: ResolutionAction
  note: string
}

const DONE: Record<ResolutionAction, string> = {
  remediated: 'marked remediated',
  accepted_risk: 'marked accepted risk',
  reopen: 'reopened',
}

/**
 * useResolution runs resolve / reopen requests. request() opens the note
 * dialog (or, with skipDialog, sends right away); render `dialog` once.
 */
export function useResolution(onDone?: () => void) {
  const qc = useQueryClient()
  const [pending, setPending] = useState<{ ids: number[]; action: ResolutionAction } | null>(null)

  const mutation = useMutation({
    mutationFn: ({ ids, action, note }: Vars) =>
      action === 'reopen' ? reopenFindings(ids, note) : resolveFindings(ids, action, note),
    onSuccess: (res, { ids, action }) => {
      const n = res.updated
      if (action === 'reopen' && n === 0) toast.info('Nothing to reopen: none of the findings was resolved')
      else toast.success(ids.length === 1 ? `Finding #${ids[0]} ${DONE[action]}` : `${n} findings ${DONE[action]}`)
      setPending(null)
      onDone?.()
    },
    onError: (err: Error) => toast.error(`Could not update findings: ${err.message}`),
    onSettled: () => {
      for (const key of INVALIDATE) qc.invalidateQueries({ queryKey: [key] })
    },
  })

  const request = (ids: number[], action: ResolutionAction, opts?: { skipDialog?: boolean }) => {
    if (ids.length === 0) return
    if (opts?.skipDialog) mutation.mutate({ ids, action, note: '' })
    else setPending({ ids, action })
  }

  const dialog = (
    <ResolveDialog
      action={pending?.action ?? null}
      count={pending?.ids.length ?? 0}
      busy={mutation.isPending}
      onCancel={() => setPending(null)}
      onConfirm={note => pending && mutation.mutate({ ids: pending.ids, action: pending.action, note })}
    />
  )

  return { request, dialog, busy: mutation.isPending }
}
