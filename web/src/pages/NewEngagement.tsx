// New engagement (fork addition): one page to set up a target and, if wanted, start the agent.
// Scope added here counts as the operator's and is approved; scope an agent adds later still
// waits for approval. Credentials are stored encrypted with the engagement.
import { useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import { Loader2, Plus, Rocket, Trash2 } from 'lucide-react'
import { Button } from '../components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '../components/ui/card'
import { Input } from '../components/ui/input'
import { Label } from '../components/ui/label'
import { Textarea } from '../components/ui/textarea'
import { getModels } from '../lib/api/models'
import {
  AUTO_DISPROVE_HINT,
  AUTO_DISPROVE_LABEL,
  createEngagement,
  guessScope,
  startLaunch,
  type CredentialEntry,
  type ScopeEntry,
  type ScopeKind,
} from '../lib/api/launch'
import { setSelectedTask } from '../lib/engagement'
import { SourceInput, emptySource, sourceReady, submitSource, type SourceDraft } from '../components/SourceInput'

const selectClass =
  'h-8 rounded-md border border-input bg-background px-2 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-ring'
const KINDS: { id: ScopeKind; label: string }[] = [
  { id: 'root_domain', label: 'domain + all subdomains' },
  { id: 'subdomain', label: 'this host only' },
  { id: 'ip', label: 'IP address' },
  { id: 'cidr', label: 'IP range' },
  { id: 'keyword', label: 'keyword' },
]
// Defaults: with only a name and a scope this is a full pentest, like asking the agent for
// "a full pentest engagement on example.com". Everything here can be changed or removed.
export const DEFAULT_PROMPT = `Run a full penetration test of this engagement's approved scope, with ARTEX's method from your rules, augmented with the redcat checklists and skills in /opt/redcat (its router for this target type).
1. Recon: find the subdomains, hosts, services and technologies inside the scope.
2. Map the attack surface: web applications, APIs, logins, exposed files and services.
3. Test for vulnerabilities: your own ideas from what you see first, then the checklists. Prove every finding with a control request and evidence before you report it.
4. Record assets, facts, findings (severity, affected assets, evidence) and coverage in artex as you go.
5. Follow the rules and rate limits. Never test outside the scope.
Stop when the goals are met or nothing useful is left to test, and end with a short summary of what was tested and found.`
const DEFAULT_GOALS = `Find exploitable vulnerabilities in the approved scope
Prove each finding with evidence and record it in artex`

// "Plant a flag" style: an authorized red-team engagement where proof of access is a flag, so the
// blue team has a trace to hunt. Added to the prompt, goals and allowed rules only when ticked.
const FLAG_PROMPT =
  'Flag mode (authorized red team): where you reach a place that proves a finding, capture the flag present there if any, or plant one unique marker as proof. Put the flag value and its exact location in the finding\'s PoC so the blue team can find the trace. Do not change anything else on the target, and do not plant where it would disrupt a live system.'
const FLAG_GOAL = 'Prove access with a flag where possible: capture the flag at a place that proves a finding, or plant a unique marker there, and record its value and location in the PoC'
// Added to the prompt when the engagement gets source code (fork: api/source.go).
const SOURCE_PROMPT =
  "White-box: the client's source code for this engagement is read-only at /src. Follow /opt/runner/whitebox-method.md: list every entry point from the code, trace dangerous calls back to them, cite path:line, and prove every finding on the live target. Never build, install or run anything from /src."
const FLAG_ALLOW = 'Planting a single unique proof-of-access marker (flag) where it proves a finding, and only there'

const lines = (s: string) =>
  s
    .split('\n')
    .map(l => l.trim())
    .filter(Boolean)

export default function NewEngagement() {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const [stage, setStage] = useState('')
  const models = useQuery({ queryKey: ['models'], queryFn: getModels })
  const [goal, setGoal] = useState('')
  const [prompt, setPrompt] = useState(DEFAULT_PROMPT)
  const [scopeText, setScopeText] = useState('')
  const [kindOverride, setKindOverride] = useState<Record<string, ScopeKind>>({})
  const [goalsText, setGoalsText] = useState(DEFAULT_GOALS)
  const [denyText, setDenyText] = useState('No denial of service, no brute force, no destructive changes.')
  const [allowText, setAllowText] = useState('')
  const [creds, setCreds] = useState<CredentialEntry[]>([])
  const [profileId, setProfileId] = useState('')
  const [plantFlag, setPlantFlag] = useState(false)
  const [source, setSource] = useState<SourceDraft>(emptySource)
  const [runNow, setRunNow] = useState(true)
  const [autoDisprove, setAutoDisprove] = useState(true)
  const [minutes, setMinutes] = useState(60)
  const [maxCommands, setMaxCommands] = useState(500)
  const [maxTurns, setMaxTurns] = useState(200)

  const scope: ScopeEntry[] = useMemo(
    () =>
      lines(scopeText)
        .map(guessScope)
        .filter((e): e is ScopeEntry => !!e)
        .map(e => ({ ...e, kind: kindOverride[e.value] ?? e.kind })),
    [scopeText, kindOverride],
  )
  const profiles = models.data?.profiles ?? []
  const def = profiles.find(p => p.default)
  const chosen = profiles.find(p => p.id === profileId) ?? def
  const signedIn = !!chosen && (chosen.has_secret || chosen.kind === 'openai-compatible')

  const submit = useMutation({
    mutationFn: async () => {
      setStage('Creating the engagement…')
      const fullPrompt = [prompt.trim(), source.mode !== 'none' ? SOURCE_PROMPT : '', plantFlag ? FLAG_PROMPT : ''].filter(Boolean).join('\n\n')
      const created = await createEngagement({
        goal: goal.trim(),
        description: fullPrompt || undefined,
        scope,
        goals: [...lines(goalsText), ...(plantFlag ? [FLAG_GOAL] : [])],
        constraints: [
          ...lines(denyText).map(text => ({ type: 'deny' as const, text })),
          ...lines(allowText).map(text => ({ type: 'allow' as const, text })),
          ...(plantFlag ? [{ type: 'allow' as const, text: FLAG_ALLOW }] : []),
        ],
        credentials: creds.filter(c => c.domain.trim() && c.secret.trim()),
        profile_id: profileId || undefined,
      })
      // The source goes in before the run starts, so the run box gets it at /src.
      const problems = [...(created.problems ?? [])]
      if (source.mode !== 'none') {
        setStage(source.mode === 'link' ? 'Downloading the source code…' : 'Uploading the source code…')
        try {
          await submitSource(source, created.task_id)
        } catch (e) {
          problems.push(`source code: ${(e as Error).message} (add it later under Source code)`)
        }
      }
      let runError = ''
      if (runNow) {
        setStage('Starting the agent…')
        try {
          await startLaunch({
            task_id: created.task_id,
            profile_id: profileId || undefined,
            instructions: fullPrompt || undefined,
            minutes,
            max_commands: maxCommands,
            max_turns: maxTurns,
            auto_disprove: autoDisprove,
          })
        } catch (e) {
          runError = (e as Error).message
        }
      }
      // The engagement list must know the new engagement before its dashboard opens, or the
      // selection falls back to the default engagement.
      setStage('Opening its dashboard…')
      await qc.refetchQueries({ queryKey: ['engagements'] })
      return { ...created, problems, runError }
    },
    onSuccess: res => {
      setSelectedTask(res.task_id)
      navigate(`/?task=${res.task_id}`, { replace: true, state: { problems: res.problems, runError: res.runError } })
    },
    onSettled: () => setStage(''),
  })

  const setCred = (i: number, patch: Partial<CredentialEntry>) =>
    setCreds(cs => cs.map((c, j) => (j === i ? { ...c, ...patch } : c)))

  return (
    <div className="mx-auto max-w-4xl space-y-5 p-6">
      {submit.isPending && (
        <div role="status" className="fixed inset-0 z-50 flex items-center justify-center bg-background/70 backdrop-blur-sm">
          <div className="flex items-center gap-3 rounded-lg border bg-card px-5 py-4 shadow-lg">
            <Loader2 className="size-5 animate-spin text-teal-400" />
            <span className="text-sm">{stage || 'Working…'}</span>
          </div>
        </div>
      )}
      <div>
        <h1 className="text-2xl font-semibold text-foreground">New engagement</h1>
        <p className="text-sm text-muted-foreground">
          Only a name and a scope are needed: everything else is filled in for a full pentest and can be changed. Only test
          targets you are authorized to test; the agent works inside a disposable run box and only on the approved scope.
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Target and task</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="space-y-1">
            <Label htmlFor="ne-goal">Name / goal</Label>
            <Input id="ne-goal" value={goal} placeholder="Web application test of example.com" onChange={e => setGoal(e.target.value)} />
          </div>
          <div className="space-y-1">
            <div className="flex items-center justify-between">
              <Label htmlFor="ne-prompt">What should the agent do? (prompt)</Label>
              {prompt !== DEFAULT_PROMPT && (
                <button type="button" className="text-xs text-muted-foreground hover:text-foreground" onClick={() => setPrompt(DEFAULT_PROMPT)}>
                  Reset to full pentest
                </button>
              )}
            </div>
            <Textarea
              id="ne-prompt"
              rows={8}
              value={prompt}
              placeholder="Test the customer portal at app.example.com: authentication, authorization between tenants, and the public API. Use the test accounts below."
              onChange={e => setPrompt(e.target.value)}
            />
          </div>
          <div className="space-y-1">
            <Label htmlFor="ne-scope">Scope (one per line: domain, host, URL, IP or range)</Label>
            <Textarea id="ne-scope" rows={4} value={scopeText} placeholder={'example.com\napp.example.com\n203.0.113.10'} onChange={e => setScopeText(e.target.value)} />
            {scope.length > 0 && (
              <div className="space-y-1 pt-1">
                {scope.map(e => (
                  <div key={e.value} className="flex items-center gap-2 text-sm">
                    <code className="min-w-48">{e.value}</code>
                    <select
                      aria-label={`Scope kind for ${e.value}`}
                      className={selectClass}
                      value={e.kind}
                      onChange={ev => setKindOverride(o => ({ ...o, [e.value]: ev.target.value as ScopeKind }))}
                    >
                      {KINDS.map(k => (
                        <option key={k.id} value={k.id}>
                          {k.label}
                        </option>
                      ))}
                    </select>
                  </div>
                ))}
              </div>
            )}
          </div>
          <div className="space-y-1">
            <Label htmlFor="ne-goals">Goals (optional, one per line)</Label>
            <Textarea id="ne-goals" rows={2} value={goalsText} placeholder="Find ways to read another tenant's data" onChange={e => setGoalsText(e.target.value)} />
          </div>
          <label className="flex items-start gap-2 text-sm">
            <input type="checkbox" className="mt-0.5" checked={plantFlag} onChange={e => setPlantFlag(e.target.checked)} />
            <span>
              Plant a flag to prove access where possible
              <span className="block text-xs text-muted-foreground">
                Authorized red-team style: the agent captures or plants a unique marker where it proves a finding and puts it in the PoC, so the blue team has a trace to hunt. Adds a goal and an allowed-action rule.
              </span>
            </span>
          </label>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Rules</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1">
            <Label htmlFor="ne-deny">Not allowed (one per line)</Label>
            <Textarea id="ne-deny" rows={3} value={denyText} onChange={e => setDenyText(e.target.value)} />
          </div>
          <div className="space-y-1">
            <Label htmlFor="ne-allow">Explicitly allowed (one per line)</Label>
            <Textarea id="ne-allow" rows={3} value={allowText} placeholder="Creating test accounts on the sign-up page" onChange={e => setAllowText(e.target.value)} />
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <CardTitle className="text-base">Known credentials (optional)</CardTitle>
          <Button variant="outline" size="sm" onClick={() => setCreds(cs => [...cs, { type: 'login', domain: '', username: '', secret: '' }])}>
            <Plus /> Add
          </Button>
        </CardHeader>
        <CardContent className="space-y-2">
          {creds.length === 0 && (
            <p className="text-sm text-muted-foreground">Test accounts, API keys or tokens the client gave you. Stored encrypted with the engagement.</p>
          )}
          {creds.map((c, i) => (
            <div key={i} className="grid items-center gap-2 sm:grid-cols-[8rem_1fr_1fr_1fr_auto]">
              <select aria-label="Credential type" className={selectClass} value={c.type} onChange={e => setCred(i, { type: e.target.value as CredentialEntry['type'] })}>
                <option value="login">Login</option>
                <option value="api_key">API key</option>
                <option value="token">Token</option>
              </select>
              <Input aria-label="Domain or URL" placeholder="app.example.com" value={c.domain} onChange={e => setCred(i, { domain: e.target.value })} />
              <Input
                aria-label="Username"
                placeholder={c.type === 'login' ? 'user@example.com' : 'name (optional)'}
                value={c.username ?? ''}
                onChange={e => setCred(i, { username: e.target.value })}
              />
              <Input
                aria-label="Secret"
                type="password"
                autoComplete="off"
                placeholder={c.type === 'login' ? 'password' : c.type === 'api_key' ? 'key' : 'token'}
                value={c.secret}
                onChange={e => setCred(i, { secret: e.target.value })}
              />
              <Button variant="ghost" size="icon" aria-label="Remove credential" onClick={() => setCreds(cs => cs.filter((_, j) => j !== i))}>
                <Trash2 />
              </Button>
            </div>
          ))}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Source code (optional)</CardTitle>
        </CardHeader>
        <CardContent>
          <SourceInput value={source} onChange={setSource} />
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Model and run</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Label htmlFor="ne-model">Model</Label>
            <select id="ne-model" className={selectClass} value={profileId} onChange={e => setProfileId(e.target.value)}>
              <option value="">Default{def ? ` (${def.name})` : ''}</option>
              {profiles.map(p => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            {!profiles.length && <span className="text-xs text-amber-500">No model yet: add one under System → Models.</span>}
            {chosen && !signedIn && <span className="text-xs text-amber-500">{chosen.name} is not signed in yet.</span>}
          </div>
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={runNow} onChange={e => setRunNow(e.target.checked)} />
            Start the agent right away
          </label>
          {runNow && (
            <div className="grid gap-3 sm:grid-cols-3">
              <div className="space-y-1">
                <Label htmlFor="ne-minutes">Time limit (minutes)</Label>
                <Input id="ne-minutes" type="number" min={5} max={480} value={minutes} onChange={e => setMinutes(Number(e.target.value))} />
              </div>
              <div className="space-y-1">
                <Label htmlFor="ne-cmds">Max commands</Label>
                <Input id="ne-cmds" type="number" min={10} max={5000} value={maxCommands} onChange={e => setMaxCommands(Number(e.target.value))} />
              </div>
              <div className="space-y-1">
                <Label htmlFor="ne-turns">Max agent turns</Label>
                <Input id="ne-turns" type="number" min={10} max={1000} value={maxTurns} onChange={e => setMaxTurns(Number(e.target.value))} />
              </div>
            </div>
          )}
          {runNow && (
            <label className="flex items-start gap-2 text-sm">
              <input type="checkbox" className="mt-0.5" checked={autoDisprove} onChange={e => setAutoDisprove(e.target.checked)} />
              <span>
                {AUTO_DISPROVE_LABEL}
                <span className="block text-xs text-muted-foreground">{AUTO_DISPROVE_HINT}</span>
              </span>
            </label>
          )}
          {submit.error && <p className="text-sm text-destructive">{(submit.error as Error).message}</p>}
          <Button
            className="bg-gradient-to-r from-teal-400 to-emerald-400 font-semibold text-slate-900 hover:opacity-90"
            disabled={!goal.trim() || scope.length === 0 || submit.isPending || (runNow && !signedIn) || !sourceReady(source)}
            onClick={() => submit.mutate()}
          >
            <Rocket /> {submit.isPending ? 'Creating…' : runNow ? 'Create and start' : 'Create engagement'}
          </Button>
        </CardContent>
      </Card>
    </div>
  )
}
