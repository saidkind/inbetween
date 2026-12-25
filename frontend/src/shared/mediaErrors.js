// These errors describe a request, not whether the browser can decode a movie.
// Callers must discard cancellations from a seek or a disposed player first.
export function transientRequest(error) {
  if (error.videoFailure) return false
  if (error.status) return error.status === 408 || error.status === 429 || error.status >= 500
  return ['TypeError', 'NetworkError', 'TimeoutError', 'AbortError'].includes(error.name)
}

export function requestProblem(error, fallback) {
  const { status, name } = error
  if (error.videoFailure === 'cache') return '服务器无法读取转码缓存。'
  if (status === 401 || status === 403) return '无法访问资源，请检查登录状态和权限。'
  if (status === 410) return '播放会话或分片已过期，请重试。'
  if (status === 429) return '服务器繁忙，请稍后重试。'
  if (status === 408 || status === 504 || name === 'TimeoutError' || name === 'AbortError') {
    return status ? `请求超时（HTTP ${status}）。` : '请求超时。'
  }
  if (status) return `服务器请求失败（HTTP ${status}）。`
  if (transientRequest(error)) return '网络连接中断或服务器无法访问。'
  return fallback
}

export function mediaProblem(code) {
  if (code === 2) return '影片传输中断，请检查网络后重试。'
  if (code === 3) return '影片解码失败，可重试或切换转码画质。'
  // MEDIA_ERR_SRC_NOT_SUPPORTED is also reported when loading the URL failed.
  return '无法读取影片，请检查连接和片源后重试。'
}
