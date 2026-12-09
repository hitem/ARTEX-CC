// Copy as curl (fork addition): a recorded request as a curl command, and a finding's recorded
// requests as one PoC script. Used by the Traffic page and the finding panel.
//
// The command repeats the request as recorded (method, path as-is, headers, body), minus the
// headers curl sets itself or that belong to the hop to the recording proxy (Host, Content-Length,
// Connection, Proxy-*). Everything is single-quoted, so nothing in a recorded request is run by
// the shell.

const DROP = new Set([
  'host', 'content-length', 'connection', 'keep-alive', 'proxy-connection', 'proxy-authorization',
  'proxy-authenticate', 'transfer-encoding', 'te', 'trailer', 'upgrade', 'accept-encoding',
])

export function shq(s: string): string {
  return `'${s.replace(/'/g, `'\\''`)}'`
}

export interface ParsedRequest {
  method: string
  url: string
  headers: [string, string][]
  body: string
  compressed: boolean
}

/** Parses raw HTTP request text. url (from the exchange record) wins over the request line. */
export function parseRequest(raw: string, url?: string): ParsedRequest | null {
  if (!raw) return null
  const m = /\r?\n\r?\n/.exec(raw)
  const head = m ? raw.slice(0, m.index) : raw
  const body = m ? raw.slice(m.index + m[0].length) : ''
  const lines = head.split(/\r?\n/)
  const [method, target] = (lines[0] ?? '').split(' ')
  if (!method || !target) return null
  const headers: [string, string][] = []
  let host = ''
  let compressed = false
  for (const l of lines.slice(1)) {
    const i = l.indexOf(':')
    if (i <= 0) continue
    const name = l.slice(0, i).trim()
    const value = l.slice(i + 1).trim()
    const lower = name.toLowerCase()
    if (lower === 'host') host = value
    if (lower === 'accept-encoding') compressed = true
    if (DROP.has(lower)) continue
    headers.push([name, value])
  }
  let full = url && /^https?:\/\//i.test(url) ? url : ''
  if (!full) {
    if (/^https?:\/\//i.test(target)) full = target
    else full = `${/:80$/.test(host) ? 'http' : 'https'}://${host}${target}`
  }
  return { method: method.toUpperCase(), url: full, headers, body, compressed }
}

/** One request as a curl command (one line per option). */
export function toCurl(raw: string, url?: string): string {
  const p = parseRequest(raw, url)
  if (!p) return ''
  const parts = ['curl -sS -i --path-as-is']
  if (p.compressed) parts.push('--compressed')
  // curl sends GET without a body and POST with one; anything else needs -X.
  if (!(p.method === 'GET' && !p.body) && !(p.method === 'POST' && p.body)) parts.push(`-X ${shq(p.method)}`)
  for (const [k, v] of p.headers) parts.push(`-H ${shq(`${k}: ${v}`)}`)
  if (p.body) parts.push(`--data-binary ${shq(p.body)}`)
  parts.push(shq(p.url))
  return parts.join(' \\\n  ')
}

export interface PoCStep {
  raw: string
  url?: string
  label?: string
}

/** A finding's recorded requests, in order, as one bash script. */
export function toPoCScript(title: string, steps: PoCStep[]): string {
  const out = [
    '#!/usr/bin/env bash',
    `# PoC: ${title.replace(/\r?\n/g, ' ')}`,
    '# Built from the requests recorded in ARTEX for this finding. Read it before running it,',
    '# and run it only against the authorized target, from a run box (it then goes through',
    '# the recording proxy and shows on the Traffic page).',
    'set -u',
    '',
  ]
  steps.forEach((s, i) => {
    const cmd = toCurl(s.raw, s.url)
    if (!cmd) return
    out.push(`echo ${shq(`== step ${i + 1}${s.label ? `: ${s.label}` : ''}`)}`)
    out.push(cmd)
    out.push('echo')
    out.push('')
  })
  return out.join('\n')
}
