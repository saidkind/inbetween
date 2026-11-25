<script setup>
import { onMounted, ref } from 'vue'
import { apiFetch } from '../shared/session.js'
import PasswordForm from './PasswordForm.vue'

defineProps({ superAdmin: Boolean })
const users = ref([])
const username = ref('')
const password = ref('')
const busy = ref(false)
const loading = ref(true)
const error = ref('')
const feedback = ref('')
const listError = ref('')
async function load() {
  loading.value = true
  listError.value = ''
  try {
    const r = await apiFetch('/api/admin/users')
    if (!r.ok) throw new Error()
    users.value = await r.json()
  } catch { listError.value = '用户列表加载失败。' }
  finally { loading.value = false }
}
async function create() {
  if (busy.value) return
  busy.value = true
  feedback.value = ''
  error.value = ''
  try {
    const r = await apiFetch('/api/admin/users', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: username.value, password: password.value }),
    })
    const item = await r.json()
    if (!r.ok) throw new Error(item.error)
    feedback.value = '已创建账号「' + item.username + '」。'
    username.value = password.value = ''
    await load()
  } catch (e) {
    error.value = e instanceof TypeError ? '连接失败，请稍后重试。' : e.message
  } finally { busy.value = false }
}
const selected = ref(null)
const action = ref('')
const updating = ref(false)
const manageError = ref('')
const manageFeedback = ref('')
function selectAction(user, kind) {
  if (updating.value) return
  selected.value = user.id
  action.value = kind
  manageError.value = manageFeedback.value = ''
}
function closeAction() {
  selected.value = null
  action.value = ''
}
function resetDone(name) {
  closeAction()
  manageFeedback.value = '已重置「' + name + '」的密码。'
}
async function updateAccount(user, field, value) {
  if (updating.value) return
  updating.value = true
  manageFeedback.value = manageError.value = ''
  try {
    const response = await apiFetch('/api/admin/users/' + user.id + (field === 'role' ? '/role' : '/status'), {
      method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ [field]: value }),
    })
    if (!response.ok) throw new Error((await response.json()).error)
    user[field] = value
    closeAction()
    manageFeedback.value = field === 'role' ? '已更新「' + user.username + '」的权限。' : '已' + (value ? '停用' : '启用') + '「' + user.username + '」。'
  } catch (e) {
    manageError.value = e instanceof TypeError ? '连接失败，请稍后重试。' : e.message
  } finally { updating.value = false }
}
onMounted(load)
</script>

<template>
  <div class="page-heading"><h1>用户管理</h1></div>
  <div class="workbench user-workbench">
    <form class="panel account-form" @submit.prevent="create">
      <div class="panel-heading"><h2>创建普通用户</h2></div>
      <label>用户名<input v-model="username" name="username" required autocomplete="off" maxlength="48"></label>
      <label>密码<input v-model="password" type="password" name="password" required autocomplete="new-password" minlength="8" aria-describedby="password-rule"></label>
      <small id="password-rule" class="sync-note">至少 8 个字符，最多 72 字节。</small>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <p v-if="feedback" role="status">{{ feedback }}</p>
      <button class="primary" :disabled="busy">{{ busy ? '正在创建…' : '创建用户' }}</button>
    </form>
    <section class="panel account-form">
      <div class="panel-heading"><h2>已有用户</h2></div>
      <p v-if="loading" role="status">正在读取…</p>
      <p v-else-if="listError" role="alert">{{ listError }} <button class="secondary" @click="load">重试</button></p>
      <ul v-else class="user-list">
        <li v-for="u in users" :key="u.id">
          <div class="user-summary">
            <div class="user-identity"><strong>{{ u.username }}</strong><span>{{ u.role === 'admin' ? '超管' : u.role === 'manager' ? '管理员' : '普通用户' }} · {{ u.disabled ? '已停用' : '已启用' }}</span></div>
            <div v-if="u.role === 'user' || (superAdmin && u.role === 'manager')" class="form-actions">
              <button v-if="superAdmin" class="secondary" :disabled="updating" @click="selectAction(u, 'role')">{{ u.role === 'manager' ? '收回管理员权限' : '设为管理员' }}</button>
              <button class="secondary" :disabled="updating" @click="selectAction(u, 'reset')">重置密码</button>
              <button v-if="u.disabled" class="secondary" :disabled="updating" @click="updateAccount(u, 'disabled', false)">启用</button>
              <button v-else class="secondary" :disabled="updating" @click="selectAction(u, 'disable')">停用</button>
            </div>
          </div>
          <template v-if="selected === u.id">
            <PasswordForm v-if="action === 'reset'" class="user-action" :target="u" @saved="resetDone" @cancel="closeAction" @busy="updating = $event"/>
            <div v-else-if="action === 'role' && superAdmin" class="user-action">
              <p>{{ u.role === 'manager' ? '收回「' + u.username + '」管理用户、影片和房间的权限？' : '授予「' + u.username + '」管理普通账号、删除影片和房间的权限？' }}</p>
              <div class="form-actions"><button class="primary" :disabled="updating" @click="updateAccount(u, 'role', u.role === 'manager' ? 'user' : 'manager')">{{ u.role === 'manager' ? '确认收回' : '确认授权' }}</button><button class="secondary" :disabled="updating" @click="closeAction">取消</button></div>
            </div>
            <div v-else-if="action === 'disable'" class="user-action">
              <p>停用「{{ u.username }}」后，该用户将立即退出，直到你重新启用账号。</p>
              <div class="form-actions"><button class="primary" :disabled="updating" @click="updateAccount(u, 'disabled', true)">确认停用</button><button class="secondary" :disabled="updating" @click="closeAction">取消</button></div>
            </div>
          </template>
        </li>
      </ul>
      <p v-if="manageError" role="alert" class="error">{{ manageError }}</p>
      <p v-if="manageFeedback" role="status">{{ manageFeedback }}</p>
    </section>
  </div>
</template>
