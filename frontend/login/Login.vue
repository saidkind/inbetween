<script setup>
import { ref } from 'vue'
import { ArrowRight } from 'lucide-vue-next'
import Brand from '../src/Brand.vue'

const passwordChanged = new URLSearchParams(location.search).get('changed') === '1'
const username = ref('')
const password = ref('')
const busy = ref(false)
const error = ref('')
async function login() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const response = await fetch('/api/auth/login', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: username.value, password: password.value }),
    })
    if (!response.ok) throw new Error((await response.json()).error)
    const session = await fetch('/api/auth/me', { cache: 'no-store' })
    if (!session.ok) throw new Error('浏览器未保存登录状态，请使用 HTTPS 房间网址或本机 localhost，并允许 Cookie。')
    location.replace('/' + location.hash)
  } catch (e) {
    error.value = e instanceof TypeError ? '连接失败，请检查网络后重试。' : e.message
    busy.value = false
  }
}
</script>

<template>
  <header class="topbar"><div class="top-inner"><Brand/></div></header>
  <main class="login-page">
    <section class="login-shell">
    <div class="login-content">
    <div class="page-heading"><h1>登录放映室</h1><p>使用超管为你创建的账号登录。</p></div>
    <form class="account-form" @submit.prevent="login">
      <p v-if="passwordChanged" role="status">密码已修改，请使用新密码登录。</p>
      <label>用户名<input v-model="username" name="username" autocomplete="username" required maxlength="48"></label>
      <label>密码<input v-model="password" type="password" name="password" autocomplete="current-password" required></label>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <button class="primary" :disabled="busy">{{ busy ? '正在登录…' : '登录' }}<ArrowRight :size="16"/></button>
    </form>
    </div><div class="login-photo" aria-hidden="true"></div>
    </section>
  </main>
</template>
