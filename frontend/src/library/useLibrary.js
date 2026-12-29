import { ref, onBeforeUnmount, onMounted } from 'vue'
import { apiFetch } from '../shared/session.js'

export function mergeConversions(movies, tasks) {
  const index = new Map(tasks.map(task => [task.movieId, task]))
  let reload = false
  const items = movies.map(movie => {
    if (movie.status !== 'processing') return movie
    const conversion = index.get(movie.id)
    if (!conversion || ['ready', 'failed'].includes(conversion.stage)) {
      reload = true
      return movie
    }
    return { ...movie, conversion }
  })
  return { items, reload }
}

export function useLibrary() {
  const movies = ref([])
  const libraryError = ref('')
  const loadingMovies = ref(false)
  let libraryRequest = 0
  let poll, progressRequest, disposed = false

  function schedulePoll(delay) {
    clearTimeout(poll)
    const jobs = movies.value.filter(item => item.status === 'processing')
    if (disposed || !jobs.length || progressRequest || loadingMovies.value) return
    const idle = jobs.every(item => ['waiting_space', 'retry'].includes(item.conversion?.stage))
    const interval = idle ? 30000 : globalThis.document?.hidden ? 8000 : 1000
    poll = setTimeout(pollConversions, delay ?? interval)
  }
  async function pollConversions() {
    if (disposed || progressRequest || loadingMovies.value) return
    const controller = progressRequest = new AbortController()
    const request = libraryRequest
    let delay
    try {
      const response = await apiFetch('/api/conversions', { signal: AbortSignal.any([controller.signal, AbortSignal.timeout(8000)]) })
      if (!response.ok) throw new Error()
      const tasks = await response.json()
      if (request !== libraryRequest || disposed) return
      const { items, reload } = mergeConversions(movies.value, tasks)
      if (reload) await refreshMovies()
      else { movies.value = items; libraryError.value = '' }
    } catch {
      if (disposed || request !== libraryRequest) return
      delay = 4000
      await refreshMovies()
    } finally {
      progressRequest = null
      schedulePoll(delay)
    }
  }
  async function refreshMovies() {
    const request = ++libraryRequest
    clearTimeout(poll)
    loadingMovies.value = true
    try {
      const response = await apiFetch('/api/movies')
      if (!response.ok) throw new Error()
      const items = await response.json()
      if (request === libraryRequest && !disposed) {
        movies.value = items
        libraryError.value = ''
      }
    } catch {
      if (request === libraryRequest) libraryError.value = '片库加载失败，请重试。'
    } finally {
      if (request === libraryRequest) {
        loadingMovies.value = false
        schedulePoll(libraryError.value ? 4000 : undefined)
      }
    }
  }
  function updateMovie(movie) {
    const previous = movies.value.find(item => item.id === movie.id)
    if (movie.status === 'processing' && !movie.conversion && previous) movie = { ...movie, conversion: previous.conversion }
    movies.value = [movie, ...movies.value.filter(item => item.id !== movie.id)]
    if (loadingMovies.value || movie.duplicateOf) refreshMovies()
    else schedulePoll()
  }
  function removeMovie(id) {
    movies.value = movies.value.filter(item => item.id !== id)
    refreshMovies()
  }
  function visibility() { schedulePoll(document.hidden ? undefined : 0) }
  onMounted(() => document.addEventListener('visibilitychange', visibility))
  onBeforeUnmount(() => {
    disposed = true
    clearTimeout(poll)
    progressRequest?.abort()
    document.removeEventListener('visibilitychange', visibility)
  })
  return { movies, libraryError, loadingMovies, refreshMovies, updateMovie, removeMovie }
}
