// Source code for an engagement (fork addition): a GitHub/GitLab link or an uploaded archive.
// Used on New engagement and on the Source page.
import { Input } from './ui/input'
import { Label } from './ui/label'
import { MAX_SOURCE_UPLOAD, addSourceLink, formatBytes, uploadSource, type SourceVersion } from '../lib/api/source'

export type SourceMode = 'none' | 'link' | 'upload'

export interface SourceDraft {
  mode: SourceMode
  url: string
  ref: string
  token: string
  file: File | null
}

export const emptySource: SourceDraft = { mode: 'none', url: '', ref: '', token: '', file: null }

export function sourceReady(d: SourceDraft) {
  if (d.mode === 'link') return /^(https:\/\/)?(www\.)?(github|gitlab)\.com\/[^/\s]+\/[^\s]+$/i.test(d.url.trim())
  if (d.mode === 'upload') return !!d.file && d.file.size <= MAX_SOURCE_UPLOAD
  return true
}

/** Sends the draft to artex; null when no source was chosen. */
export async function submitSource(d: SourceDraft, task?: number): Promise<SourceVersion | null> {
  if (d.mode === 'link') {
    return addSourceLink({ url: d.url.trim(), ref: d.ref.trim() || undefined, token: d.token.trim() || undefined }, task)
  }
  if (d.mode === 'upload' && d.file) return uploadSource(d.file, task)
  return null
}

export function SourceInput({ value, onChange, allowNone = true }: { value: SourceDraft; onChange: (d: SourceDraft) => void; allowNone?: boolean }) {
  const set = (patch: Partial<SourceDraft>) => onChange({ ...value, ...patch })
  const modes: { id: SourceMode; label: string }[] = [
    ...(allowNone ? [{ id: 'none' as const, label: 'No source code' }] : []),
    { id: 'link', label: 'GitHub or GitLab link' },
    { id: 'upload', label: 'Upload .zip / .tar.gz' },
  ]
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap gap-4 text-sm" role="radiogroup" aria-label="Source code">
        {modes.map(m => (
          <label key={m.id} className="flex items-center gap-2">
            <input type="radio" name="source-mode" checked={value.mode === m.id} onChange={() => set({ mode: m.id })} />
            {m.label}
          </label>
        ))}
      </div>
      {value.mode === 'link' && (
        <div className="grid gap-3 sm:grid-cols-[2fr_1fr]">
          <div className="space-y-1">
            <Label htmlFor="src-url">Repository link</Label>
            <Input id="src-url" value={value.url} placeholder="https://github.com/example/app" onChange={e => set({ url: e.target.value })} />
          </div>
          <div className="space-y-1">
            <Label htmlFor="src-ref">Branch, tag or commit (optional)</Label>
            <Input id="src-ref" value={value.ref} placeholder="default branch" onChange={e => set({ ref: e.target.value })} />
          </div>
          <div className="space-y-1 sm:col-span-2">
            <Label htmlFor="src-token">Access token for a private repository (optional)</Label>
            <Input
              id="src-token"
              type="password"
              autoComplete="off"
              value={value.token}
              placeholder="read-only token; used for this download only, never stored"
              onChange={e => set({ token: e.target.value })}
            />
          </div>
        </div>
      )}
      {value.mode === 'upload' && (
        <div className="space-y-1">
          <Label htmlFor="src-file">Archive of the source folder (up to 500 MB)</Label>
          <Input id="src-file" type="file" accept=".zip,.tar.gz,.tgz,.tar" onChange={e => set({ file: e.target.files?.[0] ?? null })} />
          {value.file && (
            <p className={value.file.size > MAX_SOURCE_UPLOAD ? 'text-xs text-destructive' : 'text-xs text-muted-foreground'}>
              {value.file.name}, {formatBytes(value.file.size)}
              {value.file.size > MAX_SOURCE_UPLOAD && ': larger than 500 MB'}
            </p>
          )}
        </div>
      )}
      {value.mode !== 'none' && (
        <p className="text-xs text-muted-foreground">
          Stored as data only, pinned to an exact version (commit or checksum), and given to this engagement's runs read-only at{' '}
          <code>/src</code>. It is never built or run: no symlinks, no <code>.git</code> folder, no executable files. The repository is not
          added to the scope.
        </p>
      )}
    </div>
  )
}
