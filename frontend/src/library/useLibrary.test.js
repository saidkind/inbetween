import assert from 'node:assert/strict'
import test from 'node:test'
import { watch } from 'vue'
import { useLibrary } from './useLibrary.js'

test('a slow library read cannot restore a deleted movie', async t => {
  const first = Promise.withResolvers()
  const movie = { id: 'deleted', videoName: 'film.mp4' }
  const fetch = t.mock.method(globalThis, 'fetch', () => Promise.resolve(Response.json([])))
  fetch.mock.mockImplementationOnce(() => first.promise)

  const library = useLibrary()
  library.updateMovie(movie)
  const pending = library.refreshMovies()
  const refreshed = new Promise(resolve => watch(library.loadingMovies, resolve, { once: true }))
  library.removeMovie(movie.id)
  assert.equal(fetch.mock.callCount(), 2)
  await refreshed
  first.resolve(Response.json([movie]))
  await pending

  assert.deepEqual(library.movies.value, [])
})
