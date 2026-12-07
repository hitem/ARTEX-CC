// Models (fork addition): sign in to Claude Code, Codex CLI or GitHub Copilot from the browser, or
// add an API key or a local model; test it; choose which one each engagement uses. Sign-ins are
// stored encrypted on the server and never come back to this page.
import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Bot, CheckCircle2, ExternalLink, KeyRound, LogIn, Pencil, Plus, RefreshCw, Star, Trash2, XCircle } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '../components/ui/alert'
import { Badge } from '../components/ui/badge'
import { Button } from '../components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '../components/ui/card'
import { Input } from '../components/ui/input'
import { Label } from '../components/ui/label'
import {
  cancelModelLogin,
  createModel,
  deleteModel,
  finishModelLogin,
  getModels,
  refreshModels,
  setEngagementModel,
  startModelLogin,
  testModel,
  updateModel,
  type ModelKind,
  type ModelLogin,
  type ModelProfile,
} from '../lib/api/models'
import { useEngagements } from '../lib/engagement'

const selectClass =
  'h-8 w-full rounded-md border border-input bg-background px-2 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-ring'

function when(ts?: string) {
  return ts ? new Date(ts).toLocaleString() : ''
}

export default function Models() {
  const qc = useQueryClient()
  const { data, isLoading, error } = useQuery({ queryKey: ['models'], queryFn: getModels })
  const refresh = () => qc.invalidateQueries({ queryKey: ['models'] })

  if (isLoading) return <div className="p-6 text-sm text-muted-foreground">Loading…</div>
  if (error || !data) return <div className="p-6 text-sm text-destructive">{String(error ?? 'no data')}</div>

  const kinds = Object.fromEntries(data.kinds.map(k => [k.id, k]))
  return (
    <div className="mx-auto max-w-5xl space-y-6 p-6">
      <div>
        <h1 className="text-2xl font-semibold text-foreground">Models</h1>
        <p className="text-sm text-muted-foreground">
          Sign in to the AI that runs the agents, or add a key or a local model. Sign-ins are stored encrypted in ARTEX
          and used for every engagement, unless an engagement picks another one below.
        </p>
      </div>
      {!data.key_set && (
        <Alert variant="destructive">
          <AlertTitle>Encryption key not set</AlertTitle>
          <AlertDescription>
            ARTEX_CREDENTIAL_KEY is missing, so sign-ins and keys cannot be stored. Ask your agent to set it (it needs
            a restart of the artex container).
          </AlertDescription>
        </Alert>
      )}
      <AddModel kinds={data.kinds} runtimes={data.runtimes} disabled={!data.key_set} onAdded={refresh} />
      {data.profiles.length === 0 ? (
        <p className="text-sm text-muted-foreground">No models yet.</p>
      ) : (
        <div className="space-y-4">
          {data.profiles.map(p => (
            <ModelCard
              key={p.id}
              profile={p}
              kind={kinds[p.kind]}
              installed={!!kinds[p.kind] && !!data.runtimes[kinds[p.kind].runtime]}
              onChange={refresh}
            />
          ))}
        </div>
      )}
      {data.profiles.length > 0 && (
        <EngagementChoices profiles={data.profiles} choices={data.engagements} onChange={refresh} />
      )}
    </div>
  )
}

function AddModel({
  kinds,
  runtimes,
  disabled,
  onAdded,
}: {
  kinds: ModelKind[]
  runtimes: Record<string, string>
  disabled: boolean
  onAdded: () => void
}) {
  const [kindId, setKindId] = useState(kinds[0]?.id ?? '')
  const [name, setName] = useState('')
  const [model, setModel] = useState('')
  const [baseURL, setBaseURL] = useState('')
  const [secret, setSecret] = useState('')
  const kind = kinds.find(k => k.id === kindId)
  const add = useMutation({
    mutationFn: () =>
      createModel({
        kind: kindId,
        name: name || kind?.label,
        model: model || undefined,
        base_url: kind?.base_url ? baseURL : undefined,
        secret: secret || undefined,
      }),
    onSuccess: async created => {
      setName('')
      setModel('')
      setBaseURL('')
      setSecret('')
      if (created.has_secret || created.base_url) await refreshModels(created.id).catch(() => undefined)
      onAdded()
    },
  })
  if (!kind) return null
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <Plus className="size-4" /> Add a model
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1">
            <Label htmlFor="model-kind">Kind</Label>
            <select id="model-kind" className={selectClass} value={kindId} onChange={e => setKindId(e.target.value)}>
              {kinds.map(k => (
                <option key={k.id} value={k.id}>
                  {k.label}
                </option>
              ))}
            </select>
          </div>
          <div className="space-y-1">
            <Label htmlFor="model-name">Name</Label>
            <Input id="model-name" value={name} placeholder={kind.label} onChange={e => setName(e.target.value)} />
          </div>
          <div className="space-y-1">
            <Label htmlFor="model-model">Model {kind.base_url ? '' : '(optional)'}</Label>
            <Input
              id="model-model"
              value={model}
              placeholder={kind.base_url ? 'llama3.3:70b' : 'default'}
              onChange={e => setModel(e.target.value)}
            />
          </div>
          {kind.base_url && (
            <div className="space-y-1">
              <Label htmlFor="model-base">Base URL</Label>
              <Input
                id="model-base"
                value={baseURL}
                placeholder="http://192.168.1.20:11434/v1"
                onChange={e => setBaseURL(e.target.value)}
              />
            </div>
          )}
          {kind.key && (
            <div className="space-y-1">
              <Label htmlFor="model-secret">{kind.key === 'required' ? 'API key' : 'Key or token (optional)'}</Label>
              <Input
                id="model-secret"
                type="password"
                autoComplete="off"
                value={secret}
                placeholder={kind.key_hint}
                onChange={e => setSecret(e.target.value)}
              />
            </div>
          )}
        </div>
        {kind.login && (
          <p className="text-xs text-muted-foreground">
            After adding it, press <b>Sign in</b> on its card: the sign-in happens in your browser.
          </p>
        )}
        {kind.base_url && (
          <p className="text-xs text-muted-foreground">
            A model on a private address (this PC or your LAN) gets one exception: only that address and port are opened
            for its runs, and it is shown on the card.
          </p>
        )}
        {!runtimes[kind.runtime] && (
          <p className="text-xs text-amber-500">
            {kind.runtime} is not installed in the container yet; it comes with the next image rebuild.
          </p>
        )}
        {add.error && <p className="text-sm text-destructive">{String((add.error as Error).message)}</p>}
        <Button disabled={disabled || add.isPending || (kind.key === 'required' && !secret)} onClick={() => add.mutate()}>
          <Plus /> Add
        </Button>
      </CardContent>
    </Card>
  )
}

// The user's favourite models, shown in orange in the model list: Sonnet 5 (5.0) and Opus 4.8,
// with or without a date suffix (claude-sonnet-5-20261001). Not Sonnet 5.5 or Opus 4.8x.
const FAVOURITE = /^claude-(sonnet-5|opus-4-8)(-\d{8})?$/
const FAV_STYLE = { color: '#f97316', fontWeight: 600 }

function ModelCard({
  profile: p,
  kind,
  installed,
  onChange,
}: {
  profile: ModelProfile
  kind?: ModelKind
  installed: boolean
  onChange: () => void
}) {
  const [login, setLogin] = useState<ModelLogin | null>(null)
  const [paste, setPaste] = useState('')
  const [newKey, setNewKey] = useState('')
  const [err, setErr] = useState('')
  const run = (fn: () => Promise<unknown>) => async () => {
    setErr('')
    try {
      await fn()
    } catch (e) {
      setErr((e as Error).message)
    }
    onChange()
  }
  const start = useMutation({
    mutationFn: () => startModelLogin(p.id),
    onSuccess: l => {
      setLogin(l)
      setPaste('')
      setErr('')
    },
    onError: e => setErr((e as Error).message),
  })
  const finish = useMutation({
    mutationFn: () => finishModelLogin(p.id, paste),
    onSuccess: async () => {
      setLogin(null)
      setPaste('')
      await refreshModels(p.id).catch(e => setErr(`Signed in, but the model list could not be read: ${(e as Error).message}`))
      onChange()
    },
    onError: e => {
      setErr((e as Error).message)
      setLogin(null)
    },
  })
  const test = useMutation({ mutationFn: () => testModel(p.id), onSettled: onChange })
  const refreshList = useMutation({
    mutationFn: () => refreshModels(p.id),
    onSuccess: onChange,
    onError: e => setErr((e as Error).message),
  })
  const choices = p.available ?? []
  const canList = p.has_secret || p.kind === 'openai-compatible'
  const result = test.data ?? p.last_test

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
        <CardTitle className="flex items-center gap-2 text-base">
          <Bot className="size-4" /> {p.name}
          <button
            className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
            aria-label={`Rename ${p.name}`}
            title="Rename"
            onClick={() => {
              const name = window.prompt('Name for this model', p.name)?.trim()
              if (name && name !== p.name) void run(() => updateModel(p.id, { name }))()
            }}
          >
            <Pencil className="size-3.5" />
          </button>
          {p.default && (
            <Badge variant="low" className="gap-1">
              <Star className="size-3" /> default
            </Badge>
          )}
        </CardTitle>
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span>{kind?.label ?? p.kind}</span>
          {p.model && <Badge variant="outline">{p.model}</Badge>}
          {p.has_secret ? (
            <Badge variant="get">{kind?.login ? `signed in ${when(p.signed_in)}` : 'key stored'}</Badge>
          ) : (
            p.kind !== 'openai-compatible' && <Badge variant="medium">not signed in</Badge>
          )}
          {!installed && <Badge variant="medium">CLI not installed yet</Badge>}
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {p.base_url && (
          <p className="text-xs text-muted-foreground">
            Endpoint <code>{p.base_url}</code>
            {p.exception && (
              <>
                {' '}
                · network exception for <code>{p.exception}</code> (private address, opened for this model only)
              </>
            )}
          </p>
        )}
        <div className="flex max-w-xl flex-wrap items-center gap-2">
          <Label htmlFor={`model-${p.id}`} className="text-sm">
            Model
          </Label>
          <select
            id={`model-${p.id}`}
            className={`${selectClass} max-w-xs`}
            style={FAVOURITE.test(p.model ?? '') ? FAV_STYLE : undefined}
            value={p.model ?? ''}
            disabled={!choices.length && !p.model}
            onChange={e => {
              const value = e.target.value
              void run(() => updateModel(p.id, { model: value }))()
            }}
          >
            <option value="">{p.kind === 'openai-compatible' ? 'choose a model' : 'default'}</option>
            {p.model && !choices.some(c => c.id === p.model) && <option value={p.model}>{p.model}</option>}
            {choices.map(c => (
              <option key={c.id} value={c.id} style={FAVOURITE.test(c.id) ? FAV_STYLE : undefined} className={FAVOURITE.test(c.id) ? undefined : 'font-normal text-foreground'}>
                {c.label ? `${c.label} (${c.id})` : c.id}
              </option>
            ))}
          </select>
          <Button variant="ghost" size="sm" disabled={!canList || refreshList.isPending} onClick={() => refreshList.mutate()}>
            <RefreshCw className={refreshList.isPending ? 'animate-spin' : ''} /> {choices.length ? 'Refresh' : 'Get models'}
          </Button>
          {p.available_at && <span className="text-xs text-muted-foreground">list from {when(p.available_at)}</span>}
        </div>
        {result && (
          <p className={`flex items-center gap-1 text-sm ${result.ok ? 'text-emerald-500' : 'text-destructive'}`}>
            {result.ok ? <CheckCircle2 className="size-4" /> : <XCircle className="size-4" />}
            Test {when(result.at)}: {result.message}
          </p>
        )}

        {login && login.url && (
          <div className="space-y-2 rounded-md border border-border p-3">
            <p className="text-sm">
              1.{' '}
              <a className="inline-flex items-center gap-1 text-primary underline" href={login.url} target="_blank" rel="noopener noreferrer">
                Open the sign-in page <ExternalLink className="size-3" />
              </a>{' '}
              and sign in.
            </p>
            <p className="text-sm">
              2.{' '}
              {login.paste === 'code'
                ? 'Copy the code shown after signing in and paste it here.'
                : 'After signing in, your browser ends on a page that cannot load (its address starts with http://localhost or http://127.0.0.1). Copy that whole address from the address bar and paste it here.'}
            </p>
            <div className="flex gap-2">
              <Input
                autoComplete="off"
                value={paste}
                placeholder={login.paste === 'code' ? 'code' : 'http://localhost:…/…?code=… or http://127.0.0.1:…'}
                onChange={e => setPaste(e.target.value)}
              />
              <Button disabled={!paste || finish.isPending} onClick={() => finish.mutate()}>
                {finish.isPending ? 'Finishing…' : 'Finish'}
              </Button>
              <Button
                variant="ghost"
                onClick={run(async () => {
                  await cancelModelLogin(p.id)
                  setLogin(null)
                })}
              >
                Cancel
              </Button>
            </div>
          </div>
        )}

        {kind?.key && (
          <div className="flex max-w-md gap-2">
            <Input
              type="password"
              autoComplete="off"
              value={newKey}
              placeholder={p.has_secret ? 'replace the key or token' : (kind.key_hint ?? 'key')}
              onChange={e => setNewKey(e.target.value)}
            />
            <Button
              variant="outline"
              disabled={!newKey}
              onClick={run(async () => {
                await updateModel(p.id, { secret: newKey })
                setNewKey('')
                await refreshModels(p.id).catch(() => undefined)
              })}
            >
              <KeyRound /> Save key
            </Button>
          </div>
        )}

        {err && <p className="text-sm text-destructive">{err}</p>}

        <div className="flex flex-wrap gap-2">
          {kind?.login && (
            <Button disabled={!installed || start.isPending} onClick={() => start.mutate()}>
              <LogIn /> {start.isPending ? 'Starting…' : p.has_secret ? 'Sign in again' : 'Sign in'}
            </Button>
          )}
          <Button variant="outline" disabled={!installed && p.kind !== 'openai-compatible'} onClick={() => test.mutate()}>
            {test.isPending ? 'Testing…' : 'Test'}
          </Button>
          {!p.default && (
            <Button variant="ghost" onClick={run(() => updateModel(p.id, { default: true }))}>
              <Star /> Make default
            </Button>
          )}
          <Button
            variant="destructive"
            onClick={run(async () => {
              if (window.confirm(`Delete ${p.name}? Its stored sign-in or key is deleted too.`)) await deleteModel(p.id)
            })}
          >
            <Trash2 /> Delete
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}

function EngagementChoices({
  profiles,
  choices,
  onChange,
}: {
  profiles: ModelProfile[]
  choices: Record<string, string>
  onChange: () => void
}) {
  const { data: engagements } = useEngagements()
  const set = useMutation({
    mutationFn: ({ task, profile }: { task: number; profile: string }) => setEngagementModel(task, profile),
    onSuccess: onChange,
  })
  const def = profiles.find(p => p.default)
  if (!engagements?.length) return null
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">Per engagement</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2">
        {engagements.map(e => (
          <div key={e.id} className="grid items-center gap-2 sm:grid-cols-[1fr_18rem]">
            <span className="truncate text-sm">
              #{e.id} {e.goal || e.description}
            </span>
            <select
              aria-label={`Model for engagement ${e.id}`}
              className={selectClass}
              value={choices[String(e.id)] ?? ''}
              onChange={ev => set.mutate({ task: e.id, profile: ev.target.value })}
            >
              <option value="">Default{def ? ` (${def.name})` : ''}</option>
              {profiles.map(p => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
        ))}
        {set.error && <p className="text-sm text-destructive">{String((set.error as Error).message)}</p>}
      </CardContent>
    </Card>
  )
}
