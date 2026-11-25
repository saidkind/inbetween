export function showLogin() {
  location.replace('/login/' + location.hash)
}

export function endSession(passwordChanged = false) {
  try { localStorage.setItem('inbetween-logout', String(Date.now())) } catch { /* Storage is optional. */ }
  location.replace('/login/' + (passwordChanged ? '?changed=1' : '') + location.hash)
}

export async function apiFetch(url, options) {
  const response = await fetch(url, options)
  if (response.status === 401) showLogin()
  return response
}

export async function checkSession() {
  return apiFetch('/api/auth/me', { cache: 'no-store' })
}
