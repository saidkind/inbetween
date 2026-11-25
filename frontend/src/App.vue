<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { Projector, Library, ChevronDown, UsersRound, KeyRound, LogOut, ArrowLeft } from 'lucide-vue-next'
import Brand from './Brand.vue'
import MoviePicker from './MoviePicker.vue'
import { catalogEntry } from './filmTitle.js'
import Room from './Room.vue'
import Users from './Users.vue'
import PasswordForm from './PasswordForm.vue'
import Lobby from './Lobby.vue'
import MovieLibrary from './MovieLibrary.vue'
import { apiFetch, endSession } from './auth.js'

const props = defineProps({ user: { type: Object, required: true } })
const canManage = computed(() => ['admin','manager'].includes(props.user.role))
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
const accountError = ref('')
async function logout() {
  signingOut.value = true
  accountError.value = ''
  try {
    const res = await apiFetch('/api/auth/logout', { method: 'POST' })
    if (!res.ok) throw new Error()
    endSession()
  } catch { accountError.value = '退出失败，请检查连接后重试。' }
  finally { signingOut.value = false }
}
const hash = ref(location.hash)
const roomId = computed(() => /^#room\/([a-f0-9]{32})$/.exec(hash.value)?.[1])
const page = computed(() => {
  if (roomId.value) return 'room'
  if (hash.value === '#users' && canManage.value) return 'users'
  if (hash.value === '#account') return 'account'
  if (hash.value === '#library') return 'library'
  if (hash.value === '#new') return 'new'
  return 'lobby'
})
const movies = ref([])
const libraryError = ref('')
const loadingMovies = ref(false)
let libraryRequest = 0
async function refreshMovies() {
  const seq = ++libraryRequest
  loadingMovies.value = true
  try {
    const res = await apiFetch('/api/movies')
    if (!res.ok) throw new Error()
    const items = await res.json()
    if (seq === libraryRequest) { movies.value = items; libraryError.value = '' }
  } catch { if (seq === libraryRequest) libraryError.value = '片库加载失败，请重试。' }
  finally { if (seq === libraryRequest) loadingMovies.value = false }
}
function updateMovie(m) {
  movies.value = [m, ...movies.value.filter(item => item.id !== m.id)]
  if (loadingMovies.value) refreshMovies()
}
function removeMovie(id) {
  movies.value = movies.value.filter(item => item.id !== id)
  refreshMovies()
}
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
const name = ref('')
const selection = ref('')
const choosingMovie = ref(false)
const selectedFilm = computed(() => {
  const item = movies.value.find(m => m.id === selection.value)
  return item && catalogEntry(item)
})
function chooseForRoom(id) {
  selection.value = id
  choosingMovie.value = false
}
function browseMovies() {
  choosingMovie.value = true
  refreshMovies()
}
const creating = ref(false)
const createError = ref('')
function newWithFilm(id) {
  selection.value = id
  location.hash = 'new'
}
async function createRoom() {
  if (creating.value || !name.value.trim() || (selection.value && !selectedFilm.value)) return
  creating.value = true
  createError.value = ''
  try {
    const res = await apiFetch('/api/rooms', {method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({ name:name.value, movieId:selection.value })})
    const room = await res.json()
    if (!res.ok) throw new Error(room.error)
    name.value = selection.value = ''
    location.hash = 'room/' + room.id
  } catch (e) { createError.value = e.message || '创建房间失败。' }
  finally { creating.value = false }
}
watch(page, p => {
  if (p === 'library' || p === 'room' || p === 'new') refreshMovies()
  if (p !== 'new') { selection.value = ''; choosingMovie.value = false; createError.value = '' }
}, { immediate:true })
const removedRoom = ref('')
function roomDeleted() {
  removedRoom.value = '该房间已删除，你已返回大厅。'
  location.hash = 'rooms'
}
function route() { closeMenu(); hash.value = location.hash; if (page.value !== 'lobby') removedRoom.value = ''; window.scrollTo(0, 0) }
onMounted(() => {
  window.addEventListener('hashchange', route)
  document.addEventListener('pointerdown', outsideMenu)
  document.addEventListener('keydown', escapeMenu)
})
onBeforeUnmount(() => {
  window.removeEventListener('hashchange', route)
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
      <summary :aria-label="'账号菜单，' + user.username"><span class="avatar">{{ Array.from(user.username)[0]?.toUpperCase() }}</span><span class="nav-username">{{ user.username }}</span><ChevronDown :size="14" aria-hidden="true"/></summary>
      <div class="account-popover">
        <a href="#account" @click="closeMenu"><KeyRound :size="16"/>修改密码</a>
        <a v-if="canManage" href="#users" @click="closeMenu"><UsersRound :size="16"/>用户管理</a>
        <button :disabled="signingOut" @click="logout"><LogOut :size="16"/>退出登录</button>
      </div>
    </details>
  </div></header>
  <main :class="'page-' + page">
    <p v-if="accountError" class="error" role="alert">{{ accountError }}</p>
    <p v-if="removedRoom && page === 'lobby'" role="status">{{ removedRoom }}</p>
    <Lobby v-if="page === 'lobby'" :can-manage="canManage" :username="user.username"/>
    <Users v-else-if="page === 'users'" :super-admin="user.role === 'admin'"/>
    <template v-else-if="page === 'account'">
      <div class="page-heading"><h1>修改密码</h1><p>当前账号 · {{ user.username }}</p></div>
      <PasswordForm class="panel room-form"/>
    </template>
    <template v-else-if="page === 'new'">
      <div class="page-heading"><a class="back-link" href="#rooms"><ArrowLeft :size="15"/>放映室大厅</a><h1>创建房间</h1></div>
      <form class="panel account-form room-form" @submit.prevent="createRoom">
        <label>房间名称<input v-model="name" required maxlength="80" placeholder="例如，周五晚场"></label>
        <section class="catalog-field" aria-label="影片（选填）">
          <div>影片 <span>选填</span></div>
          <div class="catalog-choice">
            <div><strong>{{ selectedFilm?.title || (selection ? '影片暂不可用' : '进房后选片') }}</strong>
              <p v-if="selectedFilm">{{ [selectedFilm.year, selectedFilm.version].filter(Boolean).join(' · ') }}</p>
            </div>
            <button type="button" class="catalog-link" aria-haspopup="dialog" @click="browseMovies">{{ selection ? '换片' : '从片库选片' }} <span aria-hidden="true">→</span></button>
          </div>
          <button v-if="selection" type="button" class="catalog-link" @click="chooseForRoom('')">移除影片</button>
        </section>
        <p class="sync-note">所有已登录用户都可以进入这个房间。</p>
        <p v-if="createError" class="error" role="alert">{{ createError }}</p>
        <div class="form-actions"><button class="primary" :disabled="creating || !name.trim() || (!!selection && !selectedFilm)">创建并进入</button><a class="secondary" href="#rooms">返回大厅</a></div>
      </form>
      <MoviePicker v-if="choosingMovie" :movies="movies" :selected-id="selection" :loading="loadingMovies" :library-error="libraryError"
        @dismiss="choosingMovie = false" @choose="chooseForRoom" @retry="refreshMovies"/>
    </template>
    <MovieLibrary v-else-if="page === 'library'" :movies="movies" :loading="loadingMovies" :error="libraryError" :can-manage="canManage"
      @create="newWithFilm" @update="updateMovie" @delete="removeMovie" @retry="refreshMovies"/>
    <template v-else>
      <Room v-if="currentRoom" :key="currentRoom.id" :room="currentRoom" :movies="movies" :loading-movies="loadingMovies" :library-error="libraryError" :username="user.username" @deleted="roomDeleted" @updated-movie="updateMovie" @refresh-library="refreshMovies"/>
      <p v-else-if="!roomError" class="empty">正在打开放映室…</p>
      <div v-else class="empty panel"><h2>{{ roomError }}</h2><button class="secondary" @click="attempt++">重试</button><a href="#rooms">返回大厅</a></div>
    </template>
    <p v-if="['new', 'room'].includes(page) && libraryError" class="error">{{ libraryError }} <button class="secondary" @click="refreshMovies">重新读取片库</button></p>
  </main>
</template>
