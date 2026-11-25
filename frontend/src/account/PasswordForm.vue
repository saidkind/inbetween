<script setup>
import { ref } from 'vue'
import { apiFetch, endSession } from '../shared/session.js'

const props = defineProps({ target: Object })
const emit = defineEmits(['saved', 'cancel', 'busy'])
const current = ref('')
const password = ref('')
const confirmation = ref('')
const busy = ref(false)
const error = ref('')

async function submit() {
  if (busy.value) return
  error.value = ''
  if ([...password.value].length < 8 || new TextEncoder().encode(password.value).length > 72) {
    error.value = '新密码至少 8 个字符，最多 72 字节。'
    return
  }
  if (password.value !== confirmation.value) {
    error.value = '两次输入的新密码不一致。'
    return
  }
  busy.value = true
  emit('busy', true)
  try {
    const reset = Boolean(props.target)
    const body = { newPassword: password.value }
    if (!reset) body.currentPassword = current.value
    const res = await apiFetch(reset ? '/api/admin/users/' + props.target.id + '/password' : '/api/auth/password', {
      method: reset ? 'PUT' : 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })
    if (!res.ok) throw new Error((await res.json()).error)
    current.value = password.value = confirmation.value = ''
    if (reset) emit('saved', props.target.username)
    else endSession(true)
  } catch (e) {
    error.value = e instanceof TypeError ? '连接失败，请稍后重试。' : e.message
  } finally {
    busy.value = false
    emit('busy', false)
  }
}
</script>

<template>
  <form class="account-form" :aria-label="target ? '重置用户密码' : '修改自己的密码'" @submit.prevent="submit">
    <h3 v-if="target">为「{{ target.username }}」重置密码</h3>
    <label v-else>当前密码<input v-model="current" type="password" name="current-password" autocomplete="current-password" required></label>
    <label>新密码<input v-model="password" type="password" name="new-password" autocomplete="new-password" required aria-describedby="new-password-rule"></label>
    <small id="new-password-rule" class="sync-note">至少 8 个字符，最多 72 字节。</small>
    <label>确认新密码<input v-model="confirmation" type="password" name="confirm-password" autocomplete="new-password" required></label>
    <p class="sync-note">{{ target ? '重置后，该用户需要在所有设备上重新登录。' : '修改后，请在所有设备上使用新密码重新登录。' }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <div class="form-actions">
      <button class="primary" :disabled="busy">{{ busy ? '正在保存…' : (target ? '确认重置密码' : '保存新密码') }}</button>
      <button v-if="target" type="button" class="secondary" :disabled="busy" @click="emit('cancel')">取消</button>
    </div>
  </form>
</template>
