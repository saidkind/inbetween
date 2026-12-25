import { requestProblem, transientRequest } from '../shared/mediaErrors.js'

// Only gate downloads. The original pump still owns its cursor, queued blobs
// and SourceBuffer, and can keep appending while the network is unavailable.
export function transferRetry(signal, resume, notify) {
  let timer, failures = 0

  function retry() {
    if (!timer || signal.aborted) return
    clearTimeout(timer)
    timer = null
    resume()
  }
  function reset() {
    clearTimeout(timer)
    timer = null
    if (failures >= 2) notify?.('')
    failures = 0
  }
  function schedule(error) {
    if (signal.aborted || !transientRequest(error)) return false
    failures++
    if (failures >= 2) notify?.(requestProblem(error))
    timer = setTimeout(retry, Math.min(1000 * 2 ** (failures - 1), 10000))
    return true
  }
  signal.addEventListener('abort', reset, { once: true })
  globalThis.addEventListener?.('online', retry, { signal })
  return { retry, reset, schedule, get waiting() { return !!timer } }
}
