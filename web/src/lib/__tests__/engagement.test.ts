import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TASK_HEADER, installEngagementFetch, parseTaskId, setSelectedTask, withTask } from '../engagement'

describe('parseTaskId', () => {
  it('accepts positive integers only', () => {
    expect(parseTaskId('2')).toBe(2)
    expect(parseTaskId('0')).toBeNull()
    expect(parseTaskId('-1')).toBeNull()
    expect(parseTaskId('abc')).toBeNull()
    expect(parseTaskId('1.5')).toBeNull()
    expect(parseTaskId(null)).toBeNull()
  })
})

describe('withTask', () => {
  it('sets, replaces and removes ?task while keeping other params', () => {
    expect(withTask('/findings', '', 2)).toBe('/findings?task=2')
    expect(withTask('/traffic', '?selected=abc&task=1', 2)).toBe('/traffic?selected=abc&task=2')
    expect(withTask('/traffic', '?selected=abc&task=1', null)).toBe('/traffic?selected=abc')
  })
})

describe('installEngagementFetch', () => {
  const original = window.fetch
  let spy: ReturnType<typeof vi.fn>

  beforeEach(() => {
    spy = vi.fn().mockResolvedValue(new Response('{}'))
    window.fetch = spy as unknown as typeof fetch
    installEngagementFetch()
  })

  afterEach(() => {
    window.fetch = original
    setSelectedTask(null)
  })

  function headerOf(call: unknown[]): string | null {
    const init = call[1] as RequestInit | undefined
    return init?.headers ? new Headers(init.headers).get(TASK_HEADER) : null
  }

  it('adds the selected task to same-origin /api/ requests', async () => {
    setSelectedTask(2)
    await fetch('/api/findings')
    expect(headerOf(spy.mock.calls[0])).toBe('2')
  })

  it('leaves non-api and cross-origin requests alone', async () => {
    setSelectedTask(2)
    await fetch('/assets/app.js')
    await fetch('https://example.com/api/findings')
    expect(headerOf(spy.mock.calls[0])).toBeNull()
    expect(headerOf(spy.mock.calls[1])).toBeNull()
  })

  it('sends nothing when no engagement is selected', async () => {
    setSelectedTask(null)
    await fetch('/api/findings')
    expect(headerOf(spy.mock.calls[0])).toBeNull()
  })

  it('keeps an explicit header and other headers', async () => {
    setSelectedTask(2)
    await fetch('/api/findings', { headers: { [TASK_HEADER]: '5', 'Content-Type': 'application/json' } })
    const h = new Headers((spy.mock.calls[0][1] as RequestInit).headers)
    expect(h.get(TASK_HEADER)).toBe('5')
    expect(h.get('Content-Type')).toBe('application/json')
  })
})
