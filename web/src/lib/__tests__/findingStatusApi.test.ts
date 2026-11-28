import { afterEach, describe, expect, it, vi } from 'vitest'
import { reopenFindings, resolveFindings } from '../api/findingStatus'

function mockFetch(status = 200, body: unknown = { status: 'ok', updated: 1 }) {
  const fn = vi.fn(async () => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } }))
  vi.stubGlobal('fetch', fn)
  return fn
}

function call(fn: ReturnType<typeof mockFetch>) {
  const [url, init] = fn.mock.calls[0] as unknown as [string, RequestInit]
  return { url, method: init.method, body: JSON.parse(String(init.body)) }
}

describe('finding status api', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('uses the single-finding endpoint for one id', async () => {
    const fn = mockFetch()
    await resolveFindings([7], 'remediated', 'retest clean')
    expect(call(fn)).toEqual({ url: '/api/findings/7/resolve', method: 'POST', body: { status: 'remediated', note: 'retest clean' } })
  })

  it('uses the bulk endpoints for several ids', async () => {
    let fn = mockFetch(200, { status: 'ok', updated: 2 })
    const res = await resolveFindings([1, 2], 'accepted_risk', 'owner ok')
    expect(res.updated).toBe(2)
    expect(call(fn)).toEqual({ url: '/api/findings/resolve', method: 'POST', body: { ids: [1, 2], status: 'accepted_risk', note: 'owner ok' } })

    fn = mockFetch()
    await reopenFindings([1, 2], '')
    expect(call(fn)).toEqual({ url: '/api/findings/reopen', method: 'POST', body: { ids: [1, 2], note: '' } })
  })

  it('surfaces the server error message', async () => {
    mockFetch(404, { error: 'finding not found' })
    await expect(reopenFindings([9], 'x')).rejects.toThrow('finding not found')
  })
})
