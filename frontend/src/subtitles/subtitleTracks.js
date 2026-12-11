import { apiFetch } from '../shared/session.js'

// Keep same-name edits selectable without exposing their storage IDs.
export function subtitleTracks(movie) {
  const names = new Map()
  return (movie?.subtitleTracks || []).map(track => {
    const version = (names.get(track.name) || 0) + 1
    names.set(track.name, version)
    return { ...track, label: version === 1 ? track.name : track.name + '（版本 ' + version + '）' }
  })
}

export async function uploadSubtitle(movieId, file) {
  const data = new FormData()
  data.append('subtitle', file)
  const response = await apiFetch('/api/movies/' + movieId + '/subtitles', { method: 'POST', body: data })
  const movie = await response.json()
  if (!response.ok) throw new Error(movie.error || '字幕上传失败')
  return movie
}
