<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import UserAvatar from '../shared/UserAvatar.vue'
import { apiFetch } from '../shared/session.js'

const props = defineProps({ user: { type: Object, required: true } })
const emit = defineEmits(['saved'])
const nickname = ref(props.user.nickname || '')
const thumbnail = ref(null)
const preview = ref('')
const remove = ref(false)
const busy = ref(false)
const preparing = ref(false)
const error = ref('')
const saved = ref(false)
const avatar = computed(() => remove.value ? '' : preview.value || props.user.avatarUrl)
const changed = computed(() => nickname.value.trim() !== props.user.nickname || !!thumbnail.value || remove.value)
let selection = 0

function clearPreview() {
  if (preview.value) URL.revokeObjectURL(preview.value)
  preview.value = ''
  thumbnail.value = null
}
async function choose(event) {
  const file = event.target.files[0]
  event.target.value = ''
  if (!file) return
  const current = ++selection
  saved.value = false
  error.value = ''
  preparing.value = true
  let source
  try {
    if (!['image/png', 'image/jpeg', 'image/webp'].includes(file.type) || file.size > 12 * 1024 * 1024) {
      throw new Error('请选择 12 MiB 以内的 JPG、PNG 或 WebP 图片。')
    }
    source = URL.createObjectURL(file)
    const photo = new Image()
    photo.src = source
    await photo.decode()
    const side = Math.min(photo.naturalWidth, photo.naturalHeight)
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = Math.min(side, 256)
    const ctx = canvas.getContext('2d')
    ctx.imageSmoothingQuality = 'high'
    ctx.drawImage(photo, (photo.naturalWidth - side) / 2, (photo.naturalHeight - side) / 2, side, side, 0, 0, canvas.width, canvas.height)
    const blob = await new Promise(resolve => canvas.toBlob(resolve, 'image/png'))
    if (current !== selection) return
    if (!blob) throw new Error('无法生成头像。')
    clearPreview()
    thumbnail.value = blob
    preview.value = URL.createObjectURL(blob)
    remove.value = false
  } catch (e) {
    if (current === selection) error.value = e instanceof DOMException ? '图片无法读取，请重新选择。' : e.message
  } finally {
    if (source) URL.revokeObjectURL(source)
    if (current === selection) preparing.value = false
  }
}
function resetAvatar() {
  clearPreview()
  remove.value = !!props.user.avatarUrl
  saved.value = false
  error.value = ''
}
async function save() {
  if (busy.value || preparing.value || !changed.value) return
  saved.value = false
  error.value = ''
  const name = nickname.value.trim()
  if ([...name].length > 32) { error.value = '昵称最多 32 个字符。'; return }
  const form = new FormData()
  form.set('nickname', name)
  if (thumbnail.value) form.set('avatar', thumbnail.value, 'avatar.png')
  if (remove.value) form.set('removeAvatar', 'true')
  busy.value = true
  try {
    const res = await apiFetch('/api/auth/profile', { method: 'PUT', body: form })
    const data = await res.json()
    if (!res.ok) throw new Error(data.error)
    emit('saved', data)
    nickname.value = data.nickname
    clearPreview()
    remove.value = false
    saved.value = true
  } catch (e) { error.value = e instanceof TypeError ? '连接失败，请重试。' : e.message }
  finally { busy.value = false }
}
onBeforeUnmount(() => { selection++; clearPreview() })
</script>

<template>
  <form class="account-form panel room-form" aria-label="个人资料" @submit.prevent="save">
    <div class="profile-photo">
      <UserAvatar :name="nickname.trim() || user.username" :src="avatar"/>
      <div>
        <label class="secondary profile-upload">
          {{ avatar ? '更换头像' : '上传头像' }}
          <input type="file" aria-label="选择头像图片" accept="image/jpeg,image/png,image/webp" :disabled="busy" @change="choose">
        </label>
        <button v-if="avatar" type="button" class="catalog-link" :disabled="busy || preparing" @click="resetAvatar">移除头像</button>
        <p class="sync-note">JPG、PNG、WebP · 最大 12 MiB</p>
      </div>
    </div>
    <label>昵称<input v-model="nickname" :placeholder="user.username" autocomplete="nickname" :disabled="busy" @input="saved = false"></label>
    <small class="sync-note">最多 32 个字符，留空时显示登录名。</small>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <div class="form-actions">
      <button class="primary" :disabled="busy || preparing || !changed">{{ preparing ? '正在处理头像…' : busy ? '正在保存…' : '保存资料' }}</button>
      <span v-if="saved" role="status">已保存</span>
    </div>
  </form>
</template>

<style scoped>
.profile-photo { display: flex; align-items: center; gap: 18px; }
.profile-photo .avatar { width: 72px; height: 72px; font: 600 30px var(--display); }
.account-form .profile-upload { display: inline-flex; position: relative; overflow: hidden; cursor: pointer; }
.profile-upload:focus-within { outline: 2px solid var(--accent); outline-offset: 3px; }
.profile-upload input { position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; }
.profile-photo .catalog-link { margin-left: 12px; }
.profile-photo .sync-note { margin: 6px 0 0; }
</style>
