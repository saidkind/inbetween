import { ref } from 'vue'
import { apiFetch } from '../shared/session.js'

export function useLibrary() {
  const movies = ref([])
  const libraryError = ref('')
  const loadingMovies = ref(false)
  let libraryRequest = 0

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
      }
    } catch {
      if (request === libraryRequest) libraryError.value = '片库加载失败，请重试。'
    } finally {
      if (request === libraryRequest) loadingMovies.value = false
    }
  }

  function updateMovie(movie) {
    movies.value = [movie, ...movies.value.filter(item => item.id !== movie.id)]
    if (loadingMovies.value) refreshMovies()
  }

  function removeMovie(id) {
    movies.value = movies.value.filter(item => item.id !== id)
    refreshMovies()
  }

  return { movies, libraryError, loadingMovies, refreshMovies, updateMovie, removeMovie }
}
