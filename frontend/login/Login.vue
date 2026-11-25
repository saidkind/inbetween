<script setup>
import { ref } from 'vue'
import { ArrowRight, CircleAlert, CircleCheck, Eye, EyeOff, KeyRound, LoaderCircle, Ticket } from 'lucide-vue-next'
import Brand from '../src/Brand.vue'

const passwordChanged = new URLSearchParams(location.search).get('changed') === '1'
const username = ref('')
const password = ref('')
const showPassword = ref(false)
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
    if (!response.ok) {
      const details = await response.json().catch(() => null)
      throw new Error(details?.error || '登录失败，请稍后重试。')
    }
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
  <main class="box-office">
    <div class="admission">
      <header class="masthead">
        <Brand/>
      </header>
      <section class="ticket" aria-labelledby="login-heading">
        <div class="ticket-body">
          <div class="ticket-heading">
            <h1 id="login-heading">登录放映室</h1>
            <Ticket :size="28" aria-hidden="true"/>
          </div>
          <form @submit.prevent="login">
            <p v-if="passwordChanged" class="notice success" role="status"><CircleCheck :size="17" aria-hidden="true"/>密码已修改，请使用新密码登录。</p>
            <div class="field">
              <label for="username">用户名</label>
              <input id="username" v-model="username" name="username" autocomplete="username" autocapitalize="none" :spellcheck="false" required maxlength="48">
            </div>
            <div class="field">
              <label for="password">密码</label>
              <div class="password-entry">
                <input id="password" v-model="password" :type="showPassword ? 'text' : 'password'" name="password" autocomplete="current-password" required>
                <button type="button" class="visibility" :aria-label="showPassword ? '隐藏密码' : '显示密码'" @click="showPassword = !showPassword">
                  <component :is="showPassword ? EyeOff : Eye" :size="19" aria-hidden="true"/>
                </button>
              </div>
            </div>
            <p v-if="error" class="notice failure" role="alert"><CircleAlert :size="17" aria-hidden="true"/>{{ error }}</p>
            <button type="submit" class="admit" :disabled="busy">
              {{ busy ? '正在登录…' : '登录' }}
              <LoaderCircle v-if="busy" class="spinner" :size="18" aria-hidden="true"/>
              <ArrowRight v-else :size="18" aria-hidden="true"/>
            </button>
          </form>
        </div>
        <footer class="ticket-stub">
          <KeyRound :size="16" aria-hidden="true"/>
          <p>开通账号或重置密码，请联系管理员。</p>
        </footer>
      </section>
    </div>
  </main>
</template>
