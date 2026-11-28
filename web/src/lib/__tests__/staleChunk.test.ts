import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { isChunkLoadError, reloadOnceForStaleChunk } from '../staleChunk'

describe('isChunkLoadError', () => {
  it('recognises browser chunk-load failures', () => {
    expect(isChunkLoadError(new TypeError('error loading dynamically imported module: http://x/assets/A.js'))).toBe(true)
    expect(isChunkLoadError(new TypeError('Failed to fetch dynamically imported module: http://x/assets/A.js'))).toBe(true)
    expect(isChunkLoadError(new TypeError('Importing a module script failed.'))).toBe(true)
    expect(isChunkLoadError(new Error('Cannot read properties of undefined'))).toBe(false)
  })
})

describe('reloadOnceForStaleChunk', () => {
  const reload = vi.fn()
  const original = window.location

  beforeEach(() => {
    window.sessionStorage.clear()
    reload.mockReset()
    Object.defineProperty(window, 'location', { configurable: true, value: { ...original, reload } })
  })

  afterEach(() => {
    Object.defineProperty(window, 'location', { configurable: true, value: original })
  })

  it('reloads once, then not again within the guard window', () => {
    expect(reloadOnceForStaleChunk()).toBe(true)
    expect(reloadOnceForStaleChunk()).toBe(false)
    expect(reload).toHaveBeenCalledTimes(1)
  })
})
