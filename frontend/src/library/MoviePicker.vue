<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowRight, Check, Search, X } from 'lucide-vue-next'
import { useMovieSearch } from './useMovieSearch.js'
import ConversionStamp from './ConversionStamp.vue'

const props = defineProps({
  movies: { type: Array, required: true },
  selectedId: { type: String, default: '' },
  inRoom: Boolean, loading: Boolean, busy: Boolean, libraryError: String, actionError: String,
})
const emit = defineEmits(['choose', 'dismiss', 'retry', 'upload'])
const dialog = ref(null)
const search = ref(null)
const closeButton = ref(null)
const list = ref(null)
const { query, alphabetical, matches } = useMovieSearch(() => props.movies)
const draft = ref(props.selectedId)
const pageSize = 16
const start = ref(0)
const limit = ref(pageSize)
const detailsOpen = ref(false)
const selected = computed(() => matches.value.find(entry => entry.id === draft.value))
const visible = computed(() => matches.value.slice(start.value, limit.value))
watch([matches, query, alphabetical], ([rows, term, order], [, oldTerm, oldOrder] = []) => {
  const next = rows.find(row => row.playable && row.id === draft.value)
    || rows.find(row => row.playable && row.id === props.selectedId)
    || rows.find(row => row.playable)
  const sameView = term === oldTerm && order === oldOrder
  if (sameView && (next?.id || '') === draft.value && (!next || visible.value.includes(next))) return
  draft.value = next?.id || ''
  const selectedIndex = Math.max(0, rows.findIndex(row => row.id === draft.value))
  start.value = Math.floor(selectedIndex / pageSize) * pageSize
  limit.value = start.value + pageSize
  detailsOpen.value = false
  nextTick(() => {
    if (list.value) {
      list.value.scrollTop = 0
      list.value.querySelector('[aria-pressed="true"]')?.scrollIntoView({ block: 'nearest' })
    }
  })
}, { immediate: true })

async function showMore(before = false) {
  const firstNew = before ? 0 : visible.value.length
  if (before) start.value = Math.max(0, start.value - pageSize)
  else limit.value += pageSize
  await nextTick()
  if (!list.value) return
  const newRows = [...list.value.querySelectorAll('.index-row')].slice(firstNew, before ? pageSize : undefined)
  newRows.find(row => !row.disabled)?.focus()
}
function navigate(event, entry) {
  const available = visible.value.filter(row => row.playable)
  const index = available.indexOf(entry)
  const last = available.length - 1
  const target = { ArrowDown: Math.min(last, index + 1), ArrowUp: Math.max(0, index - 1), Home: 0, End: last }[event.key]
  if (target === undefined) return
  event.preventDefault()
  draft.value = available[target].id
  list.value.querySelectorAll('.index-row:enabled')[target].focus()
}
function dismiss() {
  if (!props.busy) emit('dismiss')
}
function backdrop(event) {
  const rect = dialog.value.getBoundingClientRect()
  if (event.clientX < rect.left || event.clientX > rect.right || event.clientY < rect.top || event.clientY > rect.bottom) dismiss()
}
function clearSearch() {
  query.value = ''
  search.value.focus()
}
onMounted(() => {
  dialog.value.showModal()
  const focusTarget = matchMedia('(max-width:660px)').matches ? closeButton : search
  focusTarget.value.focus({ preventScroll: true })
})
onBeforeUnmount(() => dialog.value?.close())
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" class="film-index" aria-labelledby="index-title" @cancel.prevent="dismiss" @click.self="backdrop">
      <header class="index-head">
        <h2 id="index-title">从片库选电影</h2>
        <button ref="closeButton" class="index-close" type="button" aria-label="关闭电影选择窗口" :disabled="busy" @click="dismiss"><X :size="19"/></button>
      </header>
      <div class="index-finder" :inert="busy">
        <label class="index-search"><Search :size="17" aria-hidden="true"/><input ref="search" v-model="query" type="search" aria-label="搜索片名或文件名" placeholder="搜索片名或文件名" autocomplete="off"></label>
        <button class="index-link" type="button" :aria-label="'更改排序，当前' + (alphabetical ? '按片名' : '最近入库')" @click="alphabetical = !alphabetical">{{ alphabetical ? '按片名 ↑' : '最近入库 ↓' }}</button>
      </div>
      <div class="index-spread" :inert="busy" :class="{ 'details-open': detailsOpen && selected }">
        <section class="index-files" aria-label="影片列表">
          <div class="index-list-head"><span role="status">{{ loading ? '正在读取片库…' : (query.trim() ? '找到 ' : '共 ') + matches.length + ' 部影片' }}</span>
            <button v-if="inRoom" type="button" class="index-link" :disabled="busy" @click="emit('upload')">上传新影片</button>
          </div>
          <div ref="list" class="index-results">
            <div v-if="libraryError" class="index-message" role="alert">{{ libraryError }} <button type="button" class="index-link" @click="emit('retry')">重试</button></div>
            <div v-else-if="!loading && !matches.length" class="index-message">{{ query.trim() ? '没有找到匹配的影片' : '片库里还没有影片' }}
              <button v-if="query.trim()" type="button" class="index-link" @click="clearSearch">清除搜索</button>
            </div>
            <button v-if="start > 0" type="button" class="index-more index-link" @click="showMore(true)">显示前面的影片（{{ start }} 部）</button>
            <button v-for="entry in visible" :key="entry.id" type="button" class="index-row" :aria-pressed="entry.id === draft" :disabled="!entry.playable" @click="draft = entry.id" @keydown="navigate($event, entry)">
              <span class="index-year">{{ entry.year || '—' }}</span>
              <span class="index-row-copy"><strong>{{ entry.title }}</strong><small>{{ entry.version }} <ConversionStamp :status="entry.status" :task="entry.conversion"/></small></span>
              <Check v-if="entry.id === draft" :size="17" aria-hidden="true"/>
            </button>
            <button v-if="limit < matches.length" type="button" class="index-more index-link" @click="showMore()">显示更多影片（余 {{ matches.length - limit }} 部）</button>
          </div>
        </section>
        <aside id="index-detail" class="index-desk" aria-label="影片档案">
          <article v-if="selected" class="index-card">
            <p class="index-card-label">影片档案</p><h3>{{ selected.title }}</h3>
            <dl class="index-facts">
              <div v-if="selected.year"><dt>年份</dt><dd>{{ selected.year }}</dd></div>
              <div v-if="selected.version"><dt>版本</dt><dd>{{ selected.version }}</dd></div>
              <div><dt>外挂字幕</dt><dd>{{ selected.subtitle }}</dd></div>
            </dl>
            <p class="index-file-label">原始文件名</p><p class="index-filename">{{ selected.filename }}</p>
          </article>
          <p v-else-if="matches.length" class="index-no-selection">当前列表中暂无可放映的电影。</p>
        </aside>
      </div>
      <p v-if="actionError" role="alert" class="index-action-error">{{ actionError }}</p>
      <footer class="index-foot">
        <button type="button" class="index-detail-toggle" aria-controls="index-detail" :aria-expanded="!!selected && detailsOpen" :disabled="!selected" @click="detailsOpen = !detailsOpen">
          <small>{{ detailsOpen ? '收起文件信息 ↓' : '查看文件信息 ↑' }}</small><strong>{{ selected?.title || '未选择影片' }}</strong>
        </button>
        <button type="button" class="index-confirm" :disabled="!selected?.playable || busy || loading || !!libraryError || (inRoom && draft === selectedId)" @click="emit('choose', draft)">
          {{ inRoom ? '放映' : '选用这部电影' }}<ArrowRight :size="17" aria-hidden="true"/>
        </button>
      </footer>
    </dialog>
  </Teleport>
</template>

<style src="./movie-picker.css"></style>
