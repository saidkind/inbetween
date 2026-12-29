<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { ArrowUpRight, Captions, ChevronDown, Plus, Search, X } from 'lucide-vue-next'
import { useMovieSearch } from './useMovieSearch.js'
import DeleteItem from '../shared/DeleteItem.vue'
import ConversionDetail from './ConversionDetail.vue'
import { remaining } from './conversion.js'
import MovieUpload from './MovieUpload.vue'
import ConversionStamp from './ConversionStamp.vue'
import SubtitleForm from '../subtitles/SubtitleForm.vue'

const props = defineProps({ movies: { type: Array, required: true }, loading: Boolean, error: String, canManage: Boolean })
const emit = defineEmits(['create', 'update', 'delete', 'retry'])
const { query, alphabetical, matches } = useMovieSearch(() => props.movies)
const searching = computed(() => !!query.value.trim())
const pageSize = 16
const limit = ref(pageSize)
const visible = computed(() => matches.value.slice(0, limit.value))
const search = ref(null)
const list = ref(null)
const showUpload = ref(false)
const expanded = ref('')
const subtitleTarget = ref(null)
const subtitleDialog = ref(null)
const savingSubtitle = ref(false)

watch([query, alphabetical], () => { limit.value = pageSize; expanded.value = '' })
function clearSearch() {
  query.value = ''
  search.value.focus()
}
async function showMore() {
  const firstNew = visible.value.length
  limit.value += pageSize
  await nextTick()
  list.value?.querySelectorAll('.library-info')[firstNew]?.focus()
}
async function attachSubtitle(entry) {
  subtitleTarget.value = entry
  await nextTick()
  subtitleDialog.value.showModal()
}
function closeSubtitle() {
  subtitleDialog.value.close()
  subtitleTarget.value = null
}
</script>

<template>
  <header class="library-cover">
    <h1>片库</h1>
    <div class="library-tools">
      <div class="library-search" role="search">
        <Search :size="18" aria-hidden="true"/>
        <input ref="search" v-model="query" type="search" aria-label="搜索片名或文件名" placeholder="搜索片名或文件名" autocomplete="off">
        <button v-if="query" type="button" aria-label="清除搜索" @click="clearSearch"><X :size="16"/></button>
      </div>
      <button type="button" class="primary" :aria-expanded="showUpload" aria-controls="library-upload" @click="showUpload = !showUpload">
        <component :is="showUpload ? X : Plus" :size="16" aria-hidden="true"/>{{ showUpload ? '收起上传' : '上传影片' }}
      </button>
    </div>
  </header>
  <MovieUpload id="library-upload" v-show="showUpload" @uploaded="emit('update', $event)" @subtitled="emit('update', $event)" @complete="showUpload = false"/>
  <section class="library-ledger" aria-labelledby="library-heading">
    <div class="ledger-heading">
      <div><h2 id="library-heading">{{ searching ? '搜索结果' : '全部影片' }}</h2>
        <span role="status">{{ loading ? '正在读取…' : error ? '' : searching ? matches.length + ' / ' + movies.length + ' 部' : movies.length + ' 部' }}</span>
      </div>
      <button type="button" class="ledger-sort" :aria-label="'更改排序，当前' + (alphabetical ? '按片名' : '最近入库')" @click="alphabetical = !alphabetical">
        {{ alphabetical ? '按片名 ↑' : '最近入库 ↓' }}
      </button>
    </div>
    <p v-if="error" role="alert" class="error">{{ error }} <button class="secondary" type="button" @click="emit('retry')">重新读取片库</button></p>
    <div v-if="!loading && !error && !matches.length" class="empty library-empty">
      <p>{{ movies.length ? '没有找到匹配的影片' : '片库里还没有影片' }}</p>
      <button v-if="movies.length" type="button" class="catalog-link" @click="clearSearch">清除搜索</button>
    </div>
    <div ref="list">
      <article v-for="entry in visible" :key="entry.id" class="library-item">
        <div class="library-row">
          <span class="library-year" :aria-label="entry.year ? entry.year + ' 年' : '年份未标注'">{{ entry.year || '—' }}</span>
          <div class="library-identity">
            <h3>{{ entry.title }}</h3>
            <p><span>{{ entry.version }}</span><ConversionStamp :status="entry.status" :task="entry.conversion"/>
              <span v-if="entry.conversion?.etaSec">{{ remaining(entry.conversion.etaSec) }}</span>
              <span v-if="entry.duplicateOf" class="same-source">源文件重复</span>
            </p>
            <div v-if="entry.conversion?.progress != null" class="import-track" role="progressbar" aria-label="入库进度" :aria-valuenow="entry.conversion.progress">
              <i :style="{ width: entry.conversion.progress + '%' }"></i>
            </div>
          </div>
          <button type="button" class="library-sub library-sub-action" @click="attachSubtitle(entry)"><Captions :size="15" aria-hidden="true"/>{{ entry.tracks.length ? '字幕（' + entry.tracks.length + '）' : '添加字幕' }}</button>
          <button type="button" class="library-info" :aria-expanded="expanded === entry.id" :aria-controls="'file-' + entry.id" @click="expanded = expanded === entry.id ? '' : entry.id">
            文件信息 <ChevronDown :size="14" aria-hidden="true"/>
          </button>
          <button type="button" class="library-create" :disabled="!entry.playable" @click="emit('create', entry.id)">用这部电影建房 <ArrowUpRight :size="15" aria-hidden="true"/></button>
        </div>
        <div v-show="expanded === entry.id" :id="'file-' + entry.id" class="library-file">
          <dl><dt>原始文件名</dt><dd>{{ entry.filename }}</dd>
            <template v-if="entry.tracks.length"><dt>字幕文件</dt><dd v-for="track in entry.tracks" :key="track.id">{{ track.label }}</dd></template>
            <template v-if="entry.status === 'processing'"><dt>状态</dt><dd>
              <ConversionDetail :id="entry.id" :task="entry.conversion" :can-manage="canManage" @refresh="emit('retry')"/>
            </dd></template>
            <template v-if="entry.duplicateOf"><dt>相同源文件</dt><dd>{{ movies.find(m => m.id === entry.duplicateOf)?.videoName || '片库已有相同来源的影片' }} · 可保留不同版本</dd></template>
            <template v-if="entry.status === 'failed'"><dt>状态</dt><dd>处理失败：{{ entry.error }}</dd></template>
          </dl>
          <DeleteItem v-if="canManage && (entry.status !== 'processing' || entry.conversion?.canRetry)" :endpoint="'/api/movies/' + entry.id" label="删除影片" :name="entry.filename" consequence="影片和外挂字幕将永久删除，正在放映它的房间会停止播放并可重新选电影。" @deleted="emit('delete', entry.id)"/>
        </div>
      </article>
    </div>
    <button v-if="visible.length < matches.length" class="library-more" type="button" @click="showMore">显示更多影片（余 {{ matches.length - visible.length }} 部）</button>
  </section>
  <dialog v-if="subtitleTarget" ref="subtitleDialog" class="library-sub-dialog" aria-labelledby="library-sub-heading" @cancel.prevent="!savingSubtitle && closeSubtitle()">
    <div class="panel-heading"><h2 id="library-sub-heading">添加字幕</h2>
      <button class="library-close" type="button" aria-label="关闭" :disabled="savingSubtitle" @click="closeSubtitle"><X :size="18"/></button>
    </div>
    <p class="subtitle-target">{{ subtitleTarget.title }}</p>
    <p class="subtitle-version">{{ subtitleTarget.filename }}</p>
    <SubtitleForm :key="subtitleTarget.id" :movie-id="subtitleTarget.id" @busy="savingSubtitle = $event" @added="emit('update', $event)" @complete="closeSubtitle" />
  </dialog>
</template>

<style src="./movie-library.css"></style>
