import { useState } from 'react'
import { Button } from '../ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '../ui/dialog'
import { Label } from '../ui/label'
import { Textarea } from '../ui/textarea'
import { ACTION_LABEL, defaultResolutionNote, type ResolutionAction } from '../../lib/findingStatus'

const DESCRIPTION: Record<ResolutionAction, string> = {
  remediated: 'The issue is fixed and a retest verified it. It stays in exports and the report under Resolved findings.',
  accepted_risk: 'The owner accepts the risk. It stays in exports and the report under Resolved findings.',
  reopen: 'The finding returns to confirmed and its resolved date is cleared.',
}

const NOTE_PLACEHOLDER: Record<ResolutionAction, string> = {
  remediated: 'How was the fix verified?',
  accepted_risk: 'Who accepted the risk, and why?',
  reopen: 'Why is it reopened? (optional)',
}

export function ResolveDialog({
  action,
  count,
  busy,
  onCancel,
  onConfirm,
}: {
  /** The action to confirm; null keeps the dialog closed. */
  action: ResolutionAction | null
  count: number
  busy?: boolean
  onCancel: () => void
  onConfirm: (note: string) => void
}) {
  return (
    <Dialog open={action !== null} onOpenChange={open => { if (!open) onCancel() }}>
      {action !== null && (
        // Keyed so every opening starts from the action's default note.
        <ResolveDialogBody key={`${action}-${count}`} action={action} count={count} busy={busy} onCancel={onCancel} onConfirm={onConfirm} />
      )}
    </Dialog>
  )
}

function ResolveDialogBody({
  action,
  count,
  busy,
  onCancel,
  onConfirm,
}: {
  action: ResolutionAction
  count: number
  busy?: boolean
  onCancel: () => void
  onConfirm: (note: string) => void
}) {
  const [note, setNote] = useState(() => defaultResolutionNote(action))
  const title = count > 1 ? `${ACTION_LABEL[action]}: ${count} findings` : ACTION_LABEL[action]
  return (
    <DialogContent onClick={e => e.stopPropagation()}>
      <form
        className="grid gap-4"
        onSubmit={e => {
          e.preventDefault()
          onConfirm(note.trim())
        }}
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{DESCRIPTION[action]}</DialogDescription>
        </DialogHeader>
        <div className="grid gap-1.5">
          <Label htmlFor="resolution-note">Note</Label>
          <Textarea
            id="resolution-note"
            value={note}
            onChange={e => setNote(e.target.value)}
            placeholder={NOTE_PLACEHOLDER[action]}
            maxLength={10_000}
            autoFocus
          />
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" disabled={busy}>
            {ACTION_LABEL[action]}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  )
}
