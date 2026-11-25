<script setup>
import { computed, ref } from 'vue'
import { ArrowLeft, ArrowRight, Film, Users } from 'lucide-vue-next'
import MoviePicker from '../library/MoviePicker.vue'
import { catalogEntry } from '../library/filmTitle.js'

const props = defineProps({ movies: { type: Array, required: true }, loadingMovies: Boolean, libraryError: String, creating: Boolean, createError: String })
const emit = defineEmits(['refresh', 'create'])
const name = defineModel('name', { type: String, required: true })
const selection = defineModel('selection', { type: String, required: true })
const choosingMovie = ref(false)
const browseButton = ref(null)
const selectedFilm = computed(() => {
  const item = props.movies.find(m => m.id === selection.value)
  return item && catalogEntry(item)
})
const filmLabel = computed(() => selectedFilm.value?.title || (selection.value ? '影片暂不可用' : '进房后选电影'))
function chooseForRoom(id) {
  selection.value = id
  choosingMovie.value = false
  if (!id) browseButton.value?.focus()
}
function browseMovies() {
  choosingMovie.value = true
  emit('refresh')
}
</script>
<template>
  <a class="back-link" href="#rooms"><ArrowLeft :size="15" aria-hidden="true"/>放映室大厅</a>
  <div class="create-spread">
    <form class="create-form" @submit.prevent="emit('create')">
      <h1>创建房间</h1>
      <label class="create-label" for="room-name">房间名称</label>
      <input id="room-name" v-model="name" required maxlength="80" placeholder="例如，周五晚场">
      <section class="create-film" aria-label="影片（选填）">
        <div class="create-label">影片 <small>选填</small></div>
        <div class="catalog-choice">
          <Film class="create-film-icon" :size="24" aria-hidden="true"/>
          <div class="create-film-copy">
            <strong>{{ filmLabel }}</strong>
            <p v-if="selectedFilm">{{ [selectedFilm.year, selectedFilm.version].filter(Boolean).join(' · ') }}</p>
          </div>
          <button ref="browseButton" class="create-browse" type="button" aria-haspopup="dialog" @click="browseMovies">
            {{ selection ? '更换电影' : '从片库选电影' }} <ArrowRight :size="16" aria-hidden="true"/>
          </button>
        </div>
        <button v-if="selection" type="button" class="create-remove" @click="chooseForRoom('')">移除影片</button>
      </section>
      <p v-if="createError" class="error" role="alert">{{ createError }}</p>
      <div class="create-actions">
        <button class="primary" type="submit" :disabled="creating || !name.trim() || (!!selection && !selectedFilm)">
          创建并进入 <ArrowRight :size="17" aria-hidden="true"/>
        </button>
        <span><Users :size="15" aria-hidden="true"/>已登录用户均可进入</span>
      </div>
    </form>
    <figure class="room-ticket" aria-label="放映券预览">
      <img src="../assets/auditorium.webp" alt="">
      <span class="room-ticket-stub" aria-hidden="true"><span>放映券</span></span>
      <figcaption>
        <strong>{{ name.trim() || '未命名房间' }}</strong>
        <p>{{ selectedFilm ? '影片 · ' : '' }}{{ filmLabel }}</p>
      </figcaption>
    </figure>
  </div>
  <MoviePicker v-if="choosingMovie" :movies="movies" :selected-id="selection" :loading="loadingMovies" :library-error="libraryError"
    @dismiss="choosingMovie = false" @choose="chooseForRoom" @retry="emit('refresh')"/>
</template>

<style src="./create-room.css"></style>
