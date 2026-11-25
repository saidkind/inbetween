<script setup>
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { Plus, Pause, ArrowRight, Armchair, Play } from 'lucide-vue-next'
import { apiFetch } from '../shared/session.js'
import DeleteItem from '../shared/DeleteItem.vue'
import RoomViewers from './RoomViewers.vue'
import { filmTitle } from '../library/filmTitle.js'

defineProps({ canManage: Boolean, username: {type:String,required:true} })
const rooms = ref([])
const stateLabels = { playing: '正在放映', ready: '待放映', empty: '空房间' }
const roomCards = computed(() => rooms.value.map(room => ({
  room,
  state: !room.movie ? 'empty' : room.playing ? 'playing' : 'ready',
})))
let revision = 0
function removeRoom(id) {
  revision++
  rooms.value = rooms.value.filter(room => room.id !== id)
}
const quickRoom = computed(() => rooms.value.length === 1 ? rooms.value[0] : rooms.value.find(room => room.playing))
const loading = ref(true)
const error = ref('')
const controller = new AbortController()
let timer
let inFlight = false
async function refresh() {
  if (inFlight) return
  inFlight = true
  const started = revision
  clearTimeout(timer)
  try {
    const res = await apiFetch('/api/rooms', {signal:controller.signal})
    if (!res.ok) throw new Error()
    const list = await res.json()
    if (started === revision) rooms.value = list
    error.value = ''
  } catch { error.value = '房间列表暂时无法加载。' }
  finally {
    inFlight = false
    loading.value = false
    if (!controller.signal.aborted) timer = setTimeout(refresh, 5000)
  }
}
onMounted(refresh)
onBeforeUnmount(() => {controller.abort(); clearTimeout(timer)})
</script>
<template>
  <section class="lobby-hero" aria-labelledby="lobby-title">
    <div class="hero-copy">
      <h1 id="lobby-title">放映室大厅</h1>
      <div class="hero-actions">
        <a v-if="quickRoom" class="primary" :href="'#room/' + quickRoom.id"><Play :size="15" fill="currentColor"/>进入房间</a>
        <a :class="quickRoom ? 'hero-secondary' : 'primary'" href="#new"><Plus :size="17"/>创建房间</a>
      </div>
    </div>
  </section>
  <section class="room-board" aria-labelledby="rooms-title">
    <div class="board-head">
      <h2 id="rooms-title">全部房间 <small v-if="!loading && !error">{{ rooms.length }}</small></h2>
      <span v-if="!loading && !error" class="board-status"><i class="lamp on"></i>实时更新</span>
    </div>
    <p v-if="error" class="error" role="alert">{{ error }} <button class="secondary" @click="refresh">重试</button></p>
    <p v-if="loading" class="empty" role="status">正在读取房间…</p>
    <div v-else-if="rooms.length" class="room-grid">
      <div v-for="{ room, state } in roomCards" :key="room.id" class="room-record">
        <a class="room-card" :data-state="state" :href="'#room/' + room.id">
          <span class="ticket-icon" aria-hidden="true">
            <Armchair v-if="state === 'empty'" :size="25"/>
            <span v-else class="film-gate">
              <component :is="state === 'playing' ? Play : Pause" :size="14" fill="currentColor"/>
            </span>
          </span>
          <div class="ticket-main">
            <span class="room-state">{{ stateLabels[state] }}</span>
            <h3>{{ room.name }}</h3>
            <p v-if="room.movie" class="ticket-film" :title="room.movie.videoName">当前影片 · {{ filmTitle(room.movie.videoName) }}</p>
            <RoomViewers :names="room.viewerNames" :username="username"/>
          </div>
          <span class="ticket-entry"><span>进入房间</span><ArrowRight :size="17"/></span>
        </a>
        <DeleteItem v-if="canManage" :endpoint="'/api/rooms/' + room.id" label="删除房间" :name="room.name" consequence="房间和邀请链接将永久失效，在线成员会离开房间。影片仍可在片库中观看。" @deleted="removeRoom(room.id)"/>
      </div>
    </div>
    <div v-else-if="!error" class="empty empty-list"><Armchair :size="28"/><h3>还没有放映室</h3><a class="empty-create" href="#new">创建第一个房间 <ArrowRight :size="15"/></a></div>
  </section>
</template>
