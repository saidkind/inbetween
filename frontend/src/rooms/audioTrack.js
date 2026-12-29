const names = new Intl.DisplayNames(['zh-CN'], { type: 'language', fallback: 'none' })

export function audioName(track) {
  const language = track?.language
  if (language && /^[a-z]{2,3}(-[a-z]{2,4})?$/i.test(language)) {
    return names.of(language) || language.toUpperCase()
  }
  return '音轨 ' + track.id
}
