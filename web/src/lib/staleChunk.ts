// After a redeploy, a tab still running the previous build asks for chunk
// files that no longer exist. Reloading picks up the new build; a timestamp
// in sessionStorage keeps a genuinely broken chunk from causing a reload loop.

const KEY = 'artex.staleChunkReloadAt'
const WINDOW_MS = 10_000

const CHUNK_ERROR =
  /dynamically imported module|Importing a module script failed|error loading dynamically imported module|Unable to preload CSS/i

export function isChunkLoadError(error: unknown): boolean {
  const message = error instanceof Error ? error.message : String(error ?? '')
  return CHUNK_ERROR.test(message)
}

/** Reloads the page unless it already did so moments ago. Returns whether it reloaded. */
export function reloadOnceForStaleChunk(): boolean {
  try {
    const last = Number(window.sessionStorage.getItem(KEY) || 0)
    if (Date.now() - last < WINDOW_MS) return false
    window.sessionStorage.setItem(KEY, String(Date.now()))
  } catch {
    return false
  }
  window.location.reload()
  return true
}

export function installStaleChunkRecovery(): void {
  window.addEventListener('vite:preloadError', event => {
    if (reloadOnceForStaleChunk()) event.preventDefault()
  })
}
