<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import AppHeader from './shared/AppHeader.vue'
import { useRoomDraft } from './rooms/useRoomDraft.js'
import CreateRoom from './rooms/CreateRoom.vue'
import { useLibrary } from './library/useLibrary.js'
import Room from './rooms/Room.vue'
import Users from './account/Users.vue'
import ServerSettings from './settings/ServerSettings.vue'
import ProfileForm from './account/ProfileForm.vue'
import PasswordForm from './account/PasswordForm.vue'
import Lobby from './rooms/Lobby.vue'
import MovieLibrary from './library/MovieLibrary.vue'
import { apiFetch } from './shared/session.js'

const props = defineProps({ user: { type: Object, required: true } })
const emit = defineEmits(['profile-saved'])
const canManage = computed(() => ['admin','manager'].includes(props.user.role))
const accountError = ref('')
const hash = ref(location.hash)
const roomId = computed(() => /^#room\/([a-f0-9]{32})$/.exec(hash.value)?.[1])
const page = computed(() => {
  if (roomId.value) return 'room'
  if (hash.value === '#users' && canManage.value) return 'users'
  if (hash.value === '#settings' && canManage.value) return 'settings'
  if (hash.value === '#profile') return 'profile'
  if (hash.value === '#account') return 'account'
  if (hash.value === '#library') return 'library'
  if (hash.value === '#new') return 'new'
  return 'lobby'
})
const { movies, libraryError, loadingMovies, refreshMovies, updateMovie, removeMovie } = useLibrary()
const currentRoom = ref(null)
const roomError = ref('')
const attempt = ref(0)
watch([roomId, attempt], async ([id], _, cleanup) => {
  currentRoom.value = null
  roomError.value = ''
  if (!id) return
  const controller = new AbortController()
  cleanup(() => controller.abort())
  try {
    const res = await apiFetch('/api/rooms/' + id, { signal:controller.signal })
    if (!res.ok) throw new Error(res.status === 404 ? '未找到这间放映室。' : '房间暂时无法打开。')
    const room = await res.json()
    if (!controller.signal.aborted) currentRoom.value = room
  } catch (e) { if (!controller.signal.aborted) roomError.value = e.message }
}, { immediate:true })
const { name, selection, creating, createError, createRoom } = useRoomDraft(movies)
function newWithFilm(id) {
  selection.value = id
  location.hash = 'new'
}
watch(page, p => {
  if (p === 'library' || p === 'room' || p === 'new') refreshMovies()
  if (p !== 'new') {
    selection.value = ''
    createError.value = ''
  }
}, { immediate:true })
const removedRoom = ref('')
function roomDeleted() {
  removedRoom.value = '该房间已删除，你已返回大厅。'
  location.hash = 'rooms'
}
function route() { hash.value = location.hash; if (page.value !== 'lobby') removedRoom.value = ''; window.scrollTo(0, 0) }
onMounted(() => {
  window.addEventListener('hashchange', route)
})
onBeforeUnmount(() => {
  window.removeEventListener('hashchange', route)
})
</script>
<template>
  <AppHeader :page="page" :can-manage="canManage" :user="user" @error="accountError = $event"/>
  <main :class="'page-' + page">
    <p v-if="accountError" class="error" role="alert">{{ accountError }}</p>
    <p v-if="removedRoom && page === 'lobby'" role="status">{{ removedRoom }}</p>
    <Lobby v-if="page === 'lobby'" :can-manage="canManage" :username="user.username"/>
    <Users v-else-if="page === 'users'" :super-admin="user.role === 'admin'"/>
    <ServerSettings v-else-if="page === 'settings'"/>
    <template v-else-if="page === 'profile'">
      <div class="page-heading"><h1>个人资料</h1><p>登录账号 · {{ user.username }}</p></div>
      <ProfileForm :user="user" @saved="emit('profile-saved', $event)"/>
    </template>
    <template v-else-if="page === 'account'">
      <div class="page-heading"><h1>修改密码</h1><p>当前账号 · {{ user.username }}</p></div>
      <PasswordForm class="panel room-form"/>
    </template>
    <CreateRoom v-else-if="page === 'new'" v-model:name="name" v-model:selection="selection"
      :movies="movies" :loading-movies="loadingMovies" :library-error="libraryError" :creating="creating" :create-error="createError"
      @refresh="refreshMovies" @create="createRoom"/>
    <MovieLibrary v-else-if="page === 'library'" :movies="movies" :loading="loadingMovies" :error="libraryError" :can-manage="canManage"
      @create="newWithFilm" @update="updateMovie" @delete="removeMovie" @retry="refreshMovies"/>
    <template v-else>
      <Room v-if="currentRoom" :key="currentRoom.id" :room="currentRoom" :movies="movies" :loading-movies="loadingMovies" :library-error="libraryError" :username="user.username" :can-manage="canManage" @deleted="roomDeleted" @updated-movie="updateMovie" @refresh-library="refreshMovies"/>
      <p v-else-if="!roomError" class="empty">正在打开放映室…</p>
      <div v-else class="empty panel"><h2>{{ roomError }}</h2><button class="secondary" @click="attempt++">重试</button><a href="#rooms">返回大厅</a></div>
    </template>
    <p v-if="['new', 'room'].includes(page) && libraryError" class="error">{{ libraryError }} <button class="secondary" @click="refreshMovies">重新读取片库</button></p>
  </main>
</template>
