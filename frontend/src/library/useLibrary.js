import { ref, onBeforeUnmount } from 'vue'
import { apiFetch } from '../shared/session.js'

// A freshly uploaded movie is listed while the server converts it, so the list
// keeps refreshing until nothing is left in the processing state.
const processingPoll = 4000

export function useLibrary() {
  const movies = ref([])
  const libraryError = ref('')
  const loadingMovies = ref(false)
  let libraryRequest = 0
  let poll = null

  function schedulePoll() {
    const converting = movies.value.some(item => item.status === 'processing')
    if (!converting) {
      clearTimeout(poll)
      poll = null
      return
    }
    if (poll) return
    poll = setTimeout(async () => {
      poll = null
      await refreshMovies()
    }, processingPoll)
  }

  async function refreshMovies() {
    const request = ++libraryRequest
    loadingMovies.value = true
    try {
      const response = await apiFetch('/api/movies')
      if (!response.ok) throw new Error()
      const items = await response.json()
      if (request === libraryRequest) {
        movies.value = items
        libraryError.value = ''
        schedulePoll()
      }
    } catch {
      if (request === libraryRequest) libraryError.value = '片库加载失败，请重试。'
    } finally {
      if (request === libraryRequest) loadingMovies.value = false
    }
  }

  function updateMovie(movie) {
    movies.value = [movie, ...movies.value.filter(item => item.id !== movie.id)]
    schedulePoll()
    if (loadingMovies.value) refreshMovies()
  }

  function removeMovie(id) {
    movies.value = movies.value.filter(item => item.id !== id)
    refreshMovies()
  }

  onBeforeUnmount(() => clearTimeout(poll))

  return { movies, libraryError, loadingMovies, refreshMovies, updateMovie, removeMovie }
}
