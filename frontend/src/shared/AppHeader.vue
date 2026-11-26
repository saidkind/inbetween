<script setup>
import { onMounted, onBeforeUnmount, ref } from 'vue'
import { Projector, Library, ChevronDown, UsersRound, UserRound, KeyRound, LogOut, Settings } from 'lucide-vue-next'
import UserAvatar from './UserAvatar.vue'
import Brand from './Brand.vue'
import { apiFetch, endSession } from './session.js'

defineProps({ page: String, user: { type: Object, required: true }, canManage: Boolean })
const emit = defineEmits(['error'])
const accountMenu = ref(null)
function closeMenu() { if (accountMenu.value) accountMenu.value.open = false }
function outsideMenu(e) {
  if (!accountMenu.value?.contains(e.target)) closeMenu()
}
function escapeMenu(e) {
  if (e.key === 'Escape' && accountMenu.value?.open) {
    closeMenu()
    accountMenu.value.querySelector('summary').focus()
  }
}
const signingOut = ref(false)
async function logout() {
  signingOut.value = true
  emit('error', '')
  try {
    const res = await apiFetch('/api/auth/logout', { method: 'POST' })
    if (!res.ok) throw new Error()
    endSession()
  } catch { emit('error', '退出失败，请检查连接后重试。') }
  finally { signingOut.value = false }
}

onMounted(() => {
  window.addEventListener('hashchange', closeMenu)
  document.addEventListener('pointerdown', outsideMenu)
  document.addEventListener('keydown', escapeMenu)
})
onBeforeUnmount(() => {
  window.removeEventListener('hashchange', closeMenu)
  document.removeEventListener('pointerdown', outsideMenu)
  document.removeEventListener('keydown', escapeMenu)
})
</script>
<template>
  <header class="topbar"><div class="top-inner">
    <a href="#rooms" aria-label="Inbetween 首页"><Brand/></a>
    <nav class="main-nav" aria-label="主导航">
      <a href="#rooms" :aria-current="['room','lobby','new'].includes(page) ? 'page' : null"><Projector :size="17"/>放映室大厅</a>
      <a href="#library" :aria-current="page === 'library' ? 'page' : null"><Library :size="17"/>片库</a>
    </nav>
    <details ref="accountMenu" class="account-menu">
      <summary :aria-label="'账号菜单，' + (user.nickname || user.username)"><UserAvatar :src="user.avatarUrl" :name="user.nickname || user.username"/><span class="nav-username">{{ user.nickname || user.username }}</span><ChevronDown :size="14" aria-hidden="true"/></summary>
      <div class="account-popover">
        <a href="#profile" @click="closeMenu"><UserRound :size="16"/>个人资料</a>
        <a href="#account" @click="closeMenu"><KeyRound :size="16"/>修改密码</a>
        <a v-if="canManage" href="#users" @click="closeMenu"><UsersRound :size="16"/>用户管理</a>
        <a v-if="canManage" href="#settings" @click="closeMenu"><Settings :size="16"/>服务器设置</a>
        <button :disabled="signingOut" @click="logout"><LogOut :size="16"/>退出登录</button>
      </div>
    </details>
  </div></header>
</template>
