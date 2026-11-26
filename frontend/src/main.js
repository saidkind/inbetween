import { createApp, shallowReactive } from 'vue'
import App from './App.vue'
import { checkSession, showLogin } from './shared/session.js'
import './styles/style.css'

async function start() {
  try {
    const response = await checkSession()
    if (response.status === 401) return
    if (!response.ok) throw new Error()
    const user = shallowReactive(await response.json())
    createApp(App, { user, onProfileSaved: profile => Object.assign(user, profile) }).mount('#app')
    window.addEventListener('focus', async () => {
      try {
        const current = await checkSession()
        if (!current.ok) return
        const fresh = await current.json()
        if (fresh.id !== user.id) location.reload()
        else Object.assign(user, fresh)
      } catch { /* The next focus or page load retries. */ }
    })
    setTimeout(() => location.reload(), Math.max(100, user.expires * 1000 - Date.now() + 100))
    window.addEventListener('pageshow', e => { if (e.persisted) location.reload() })
    window.addEventListener('storage', e => { if (e.key === 'inbetween-logout') showLogin() })
  } catch {
    document.getElementById('app').textContent = '无法读取登录状态，请检查网络后刷新页面。'
  }
}
start()
