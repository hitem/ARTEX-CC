import { describe, expect, it } from 'vitest'
import { parseRequest, toCurl, toPoCScript } from '../curl'

const post = [
  'POST /api/login?next=/a HTTP/1.1',
  'Host: example.com',
  'User-Agent: Mozilla/5.0',
  'Content-Type: application/json',
  'Content-Length: 27',
  'Proxy-Authorization: Basic c2VjcmV0',
  'Accept-Encoding: gzip',
  'Cookie: sid=abc',
  '',
  `{"user":"a","pw":"it's:x"}`,
].join('\r\n')

describe('curl', () => {
  it('uses the recorded URL and https by default', () => {
    expect(parseRequest('GET /x HTTP/1.1\r\nHost: example.com\r\n\r\n')?.url).toBe('https://example.com/x')
    expect(parseRequest('GET /x HTTP/1.1\r\nHost: example.com:80\r\n\r\n')?.url).toBe('http://example.com:80/x')
    expect(parseRequest(post, 'http://example.com/api/login?next=/a')?.url).toBe('http://example.com/api/login?next=/a')
  })

  it('keeps body colons out of the headers and drops hop headers', () => {
    const c = toCurl(post)
    expect(c).not.toMatch(/Proxy-Authorization|Content-Length|Host:/)
    expect(c).toContain("-H 'Cookie: sid=abc'")
    expect(c).toContain('--compressed')
    expect(c).toContain(`--data-binary '{"user":"a","pw":"it'\\''s:x"}'`)
    expect(c).not.toContain('-X')
    expect(c).not.toContain(`-H '{"user"`) // the body is not read as a header
  })

  it('sets -X only when curl would guess wrong', () => {
    expect(toCurl('GET /x HTTP/1.1\r\nHost: example.com\r\n\r\n')).not.toContain('-X')
    expect(toCurl('DELETE /x HTTP/1.1\r\nHost: example.com\r\n\r\n')).toContain("-X 'DELETE'")
    expect(toCurl('GET /x HTTP/1.1\r\nHost: example.com\r\n\r\nbody')).toContain("-X 'GET'")
  })

  it('never lets the request reach the shell unquoted', () => {
    const c = toCurl("GET /$(id)`id` HTTP/1.1\r\nHost: example.com\r\nX: $(reboot)\r\n\r\n")
    expect(c).toContain("'https://example.com/$(id)`id`'")
    expect(c).toContain("-H 'X: $(reboot)'")
  })

  it('builds a script with every step', () => {
    const s = toPoCScript('IDOR in /api', [{ raw: post, label: 'login' }, { raw: 'GET /b HTTP/1.1\r\nHost: example.com\r\n\r\n' }])
    expect(s.startsWith('#!/usr/bin/env bash')).toBe(true)
    expect(s).toContain("echo '== step 1: login'")
    expect(s).toContain("'https://example.com/b'")
  })
})
