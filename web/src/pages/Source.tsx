// Source code of the selected engagement (fork addition, api/source.go): where it came from,
// its versions, and a read-only file browser with delete.
import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useSearchParams } from 'react-router-dom'
import { Code2, Download, FileText, FolderIcon, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '../components/ui/alert-dialog'
import { Button } from '../components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '../components/ui/card'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '../components/ui/sheet'
import { Skeleton } from '../components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../components/ui/table'
import { SourceInput, emptySource, sourceReady, submitSource, type SourceDraft } from '../components/SourceInput'
import {
  MAX_SOURCE_PREVIEW,
  deleteAllSource,
  deleteSourcePath,
  deleteSourceVersion,
  describeSource,
  formatBytes,
  getSource,
  listSource,
  readSourceFile,
  setCurrentSource,
  sourceFileUrl,
  type SourceEntry,
  type SourceVersion,
} from '../lib/api/source'

const join = (dir: string, name: string) => (dir ? `${dir}/${name}` : name)

type Confirm =
  | { kind: 'path'; path: string; isDir: boolean }
  | { kind: 'version'; version: SourceVersion }
  | { kind: 'all' }

function FileSheet({ path, size, onClose, onDelete }: { path: string; size: number; onClose: () => void; onDelete: () => void }) {
  const { data, isLoading, error } = useQuery({
    queryKey: ['source-file', path],
    queryFn: () => readSourceFile(path),
    staleTime: 0,
    gcTime: 0,
  })
  return (
    <Sheet open onOpenChange={open => !open && onClose()}>
      <SheetContent className="w-full gap-0 sm:max-w-3xl">
        <SheetHeader>
          <SheetTitle className="break-all font-mono text-sm">{path}</SheetTitle>
          <SheetDescription>{formatBytes(size)} · read-only, shown as plain text</SheetDescription>
        </SheetHeader>
        <div className="flex flex-wrap items-center gap-2 px-4 pb-3">
          <Button size="sm" variant="outline" asChild>
            <a href={sourceFileUrl(path, true)} download>
              <Download /> Download
            </a>
          </Button>
          <Button size="sm" variant="destructive" className="ml-auto" onClick={onDelete}>
            <Trash2 /> Delete
          </Button>
        </div>
        <div className="min-h-0 flex-1 overflow-auto px-4 pb-4">
          {error ? (
            <p className="text-sm text-destructive">Failed to load file: {(error as Error).message}</p>
          ) : isLoading ? (
            <Skeleton className="h-48 rounded-xl" />
          ) : (
            <>
              {data?.truncated && (
                <p className="mb-2 text-xs text-amber-500">Showing the first {formatBytes(MAX_SOURCE_PREVIEW)}; download for the whole file.</p>
              )}
              <pre className="whitespace-pre-wrap break-all rounded-xl bg-muted/40 p-3 font-mono text-xs">{data?.text}</pre>
            </>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}

function VersionSummary({ v }: { v: SourceVersion }) {
  return (
    <div className="space-y-2 text-sm">
      <div className="font-medium">
        {v.url ? (
          <a href={v.url} target="_blank" rel="noreferrer noopener" className="text-primary hover:underline">
            {describeSource(v)}
          </a>
        ) : (
          describeSource(v)
        )}
      </div>
      <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <span>{v.files.toLocaleString()} files</span>
        <span>{formatBytes(v.bytes)}</span>
        <span>added {new Date(v.created).toLocaleString()}</span>
        {v.commit && <span className="font-mono">commit {v.commit}</span>}
        <span className="font-mono" title="sha256 of the archive">
          archive {v.archive_sha256.slice(0, 16)}…
        </span>
        {v.evidence_id && <span>manifest: evidence {v.evidence_id}</span>}
        {v.fact_id ? <span>fact #{v.fact_id}</span> : null}
      </div>
      {v.skipped_count > 0 && (
        <details className="text-xs">
          <summary className="cursor-pointer text-muted-foreground">{v.skipped_count} archive entries not kept (links, .git, unsafe paths)</summary>
          <ul className="mt-1 space-y-0.5 font-mono">
            {(v.skipped ?? []).map(s => (
              <li key={s}>{s}</li>
            ))}
            {v.skipped_count > (v.skipped?.length ?? 0) && <li>…</li>}
          </ul>
        </details>
      )}
      {(v.deleted?.length ?? 0) > 0 && (
        <details className="text-xs">
          <summary className="cursor-pointer text-amber-500">{v.deleted!.length} path(s) deleted here since the import (the manifest still lists them)</summary>
          <ul className="mt-1 space-y-0.5 font-mono">
            {v.deleted!.map(s => (
              <li key={s}>{s}</li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}

export default function Source() {
  const qc = useQueryClient()
  const [params, setParams] = useSearchParams()
  const dir = params.get('path') ?? ''
  const segments = dir ? dir.split('/') : []
  const [openFile, setOpenFile] = useState<{ path: string; size: number } | null>(null)
  const [confirm, setConfirm] = useState<Confirm | null>(null)
  const [adding, setAdding] = useState(false)
  const [draft, setDraft] = useState<SourceDraft>({ ...emptySource, mode: 'link' })

  const state = useQuery({ queryKey: ['source'], queryFn: getSource })
  const current = state.data?.versions.find(v => v.version === state.data?.current)
  const tree = useQuery({ queryKey: ['source-tree', state.data?.current, dir], queryFn: () => listSource(dir), enabled: !!current })

  const goto = (path: string) => {
    const next = new URLSearchParams(params)
    if (path) next.set('path', path)
    else next.delete('path')
    setParams(next)
  }
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['source'] })
    qc.invalidateQueries({ queryKey: ['source-tree'] })
  }

  const add = useMutation({
    mutationFn: () => submitSource(draft),
    onSuccess: v => {
      toast.success(v ? `Source added: ${v.files.toLocaleString()} files` : 'Nothing added')
      setAdding(false)
      setDraft({ ...emptySource, mode: 'link' })
      goto('')
      refresh()
    },
    onError: (e: Error) => toast.error(e.message),
  })
  const makeCurrent = useMutation({
    mutationFn: (v: string) => setCurrentSource(v),
    onSuccess: () => {
      toast.success('Version is now current; new runs get it')
      goto('')
      refresh()
    },
    onError: (e: Error) => toast.error(e.message),
  })
  const remove = useMutation({
    mutationFn: async (c: Confirm) => {
      if (c.kind === 'path') await deleteSourcePath(c.path)
      else if (c.kind === 'version') await deleteSourceVersion(c.version.version)
      else await deleteAllSource()
      return c
    },
    onSuccess: c => {
      toast.success('Deleted')
      if (c.kind === 'path') setOpenFile(null)
      else goto('')
      setConfirm(null)
      refresh()
    },
    onError: (e: Error) => {
      toast.error(e.message)
      setConfirm(null)
    },
  })

  const versions = [...(state.data?.versions ?? [])].reverse()

  return (
    <div className="space-y-4 p-4 md:p-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold text-foreground">
            <Code2 className="size-6 text-muted-foreground" /> Source code
          </h1>
          <p className="text-sm text-muted-foreground">
            The client's code for white-box testing. Runs of this engagement read the current version at <code>/src</code> (read-only)
            and follow the white-box method; findings are still proven on the live target.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button size="sm" onClick={() => setAdding(a => !a)}>
            <Plus /> {current ? 'Add a new version' : 'Add source code'}
          </Button>
          <Button size="icon-sm" variant="outline" aria-label="Refresh" onClick={refresh}>
            <RefreshCw className={state.isFetching || tree.isFetching ? 'animate-spin' : ''} />
          </Button>
        </div>
      </div>

      {state.error && <p className="text-sm text-destructive">{(state.error as Error).message}</p>}
      {state.data?.importing && <p className="text-sm text-amber-500">An import is running for this engagement…</p>}

      {adding && (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">{current ? 'New version' : 'Add source code'}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <SourceInput value={draft} onChange={setDraft} allowNone={false} />
            <div className="flex gap-2">
              <Button disabled={!sourceReady(draft) || add.isPending} onClick={() => add.mutate()}>
                {add.isPending ? 'Importing…' : 'Import'}
              </Button>
              <Button variant="outline" onClick={() => setAdding(false)}>
                Cancel
              </Button>
            </div>
          </CardContent>
        </Card>
      )}

      {state.isLoading ? (
        <Skeleton className="h-24 rounded-xl" />
      ) : !current ? (
        !adding && (
          <Card>
            <CardContent className="py-6 text-sm text-muted-foreground">
              This engagement has no source code. Add a GitHub or GitLab link, or upload a .zip or .tar.gz of the source folder.
            </CardContent>
          </Card>
        )
      ) : (
        <>
          <Card>
            <CardHeader className="flex flex-row items-center justify-between">
              <CardTitle className="text-base">Current version</CardTitle>
              <Button size="sm" variant="outline" className="text-destructive" onClick={() => setConfirm({ kind: 'all' })}>
                <Trash2 /> Remove all source code
              </Button>
            </CardHeader>
            <CardContent>
              <VersionSummary v={current} />
            </CardContent>
          </Card>

          <nav className="flex flex-wrap items-center gap-1 font-mono text-xs" aria-label="Path">
            <button type="button" className="text-primary hover:underline" onClick={() => goto('')}>
              /src
            </button>
            {segments.map((seg, i) => (
              <span key={i} className="flex items-center gap-1">
                <span className="text-muted-foreground">/</span>
                {i === segments.length - 1 ? (
                  <span>{seg}</span>
                ) : (
                  <button type="button" className="text-primary hover:underline" onClick={() => goto(segments.slice(0, i + 1).join('/'))}>
                    {seg}
                  </button>
                )}
              </span>
            ))}
          </nav>

          {tree.error && <p className="text-sm text-destructive">{(tree.error as Error).message}</p>}
          {tree.isLoading ? (
            <Skeleton className="h-48 rounded-xl" />
          ) : (
            <div className="overflow-hidden rounded-xl bg-card ring-1 ring-foreground/10">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Name</TableHead>
                    <TableHead className="w-28 text-right">Size</TableHead>
                    <TableHead className="w-12" />
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(tree.data ?? []).length === 0 && (
                    <TableRow>
                      <TableCell colSpan={3} className="text-xs italic text-muted-foreground">
                        This folder is empty.
                      </TableCell>
                    </TableRow>
                  )}
                  {(tree.data ?? []).map((e: SourceEntry) => {
                    const p = join(dir, e.name)
                    const isDir = e.type === 'dir'
                    return (
                      <TableRow key={e.name}>
                        <TableCell className="py-1">
                          <button
                            type="button"
                            className="flex items-center gap-2 text-left text-xs hover:underline"
                            onClick={() => (isDir ? goto(p) : setOpenFile({ path: p, size: e.size }))}
                          >
                            {isDir ? <FolderIcon className="size-3.5 shrink-0 text-primary" /> : <FileText className="size-3.5 shrink-0 text-muted-foreground" />}
                            <span className="font-mono">{e.name}</span>
                          </button>
                        </TableCell>
                        <TableCell className="py-1 text-right text-xs tabular-nums text-muted-foreground">{isDir ? '' : formatBytes(e.size)}</TableCell>
                        <TableCell className="py-1 text-right">
                          <Button size="icon-xs" variant="ghost" aria-label={`Delete ${e.name}`} onClick={() => setConfirm({ kind: 'path', path: p, isDir })}>
                            <Trash2 />
                          </Button>
                        </TableCell>
                      </TableRow>
                    )
                  })}
                </TableBody>
              </Table>
            </div>
          )}

          {versions.length > 1 && (
            <Card>
              <CardHeader>
                <CardTitle className="text-base">All versions</CardTitle>
              </CardHeader>
              <CardContent className="space-y-3">
                {versions.map(v => (
                  <div key={v.version} className="flex flex-wrap items-start justify-between gap-3 border-b pb-3 last:border-0 last:pb-0">
                    <VersionSummary v={v} />
                    <div className="flex gap-2">
                      {v.version === state.data?.current ? (
                        <span className="rounded-full bg-emerald-500/15 px-2 py-0.5 text-xs text-emerald-500">current</span>
                      ) : (
                        <Button size="sm" variant="outline" disabled={makeCurrent.isPending} onClick={() => makeCurrent.mutate(v.version)}>
                          Make current
                        </Button>
                      )}
                      <Button size="icon-sm" variant="ghost" aria-label={`Delete version ${v.version}`} onClick={() => setConfirm({ kind: 'version', version: v })}>
                        <Trash2 />
                      </Button>
                    </div>
                  </div>
                ))}
              </CardContent>
            </Card>
          )}
        </>
      )}

      {openFile && (
        <FileSheet
          key={openFile.path}
          path={openFile.path}
          size={openFile.size}
          onClose={() => setOpenFile(null)}
          onDelete={() => setConfirm({ kind: 'path', path: openFile.path, isDir: false })}
        />
      )}

      <AlertDialog open={confirm !== null} onOpenChange={open => !open && setConfirm(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {confirm?.kind === 'all' ? 'Remove all source code?' : confirm?.kind === 'version' ? 'Delete this version?' : `Delete ${confirm?.kind === 'path' && confirm.isDir ? 'folder' : 'file'}?`}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {confirm?.kind === 'path' && (
                <>
                  <span className="font-mono">{confirm.path}</span> is removed from the current version
                  {confirm.isDir ? ', with everything in it' : ''}. New runs no longer see it; the import's manifest still lists it.
                </>
              )}
              {confirm?.kind === 'version' && <>{describeSource(confirm.version)} and its files are removed. Its manifest stays as evidence.</>}
              {confirm?.kind === 'all' &&
                'Every version of this engagement’s source code is removed. The manifests stay as evidence and the facts stay in the record. Runs that are already going lose it too.'}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={remove.isPending} onClick={() => confirm && remove.mutate(confirm)}>
              Delete
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
