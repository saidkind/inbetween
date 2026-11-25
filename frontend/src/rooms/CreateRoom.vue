<script setup>
import { computed, ref } from 'vue'
import { ArrowLeft } from 'lucide-vue-next'
import MoviePicker from '../library/MoviePicker.vue'
import { catalogEntry } from '../library/filmTitle.js'

const props = defineProps({ movies: { type: Array, required: true }, loadingMovies: Boolean, libraryError: String, creating: Boolean, createError: String })
const emit = defineEmits(['refresh', 'create'])
const name = defineModel('name', { type: String, required: true })
const selection = defineModel('selection', { type: String, required: true })
const choosingMovie = ref(false)
const selectedFilm = computed(() => {
  const item = props.movies.find(m => m.id === selection.value)
  return item && catalogEntry(item)
})
function chooseForRoom(id) {
  selection.value = id
  choosingMovie.value = false
}
function browseMovies() {
  choosingMovie.value = true
  emit('refresh')
}
</script>
<template>
  <div class="page-heading"><a class="back-link" href="#rooms"><ArrowLeft :size="15"/>放映室大厅</a><h1>创建房间</h1></div>
  <form class="panel account-form room-form" @submit.prevent="emit('create')">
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
    @dismiss="choosingMovie = false" @choose="chooseForRoom" @retry="emit('refresh')"/>
</template>
