<script setup>
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { HardDrive, RefreshCw, Eraser, Check, ChevronDown, Trash2 } from 'lucide-vue-next'
import { formatBytes, bytesToGiB, gibToBytes } from '../shared/bytes.js'
import { apiFetch } from '../shared/session.js'
import { filmTitle } from '../library/filmTitle.js'

const data = ref(null)
const reserve = ref('')
const message = ref('')
const error = ref('')
const busy = ref(false)
const plan = ref(null)
const categories = ref([])
const newest = ref(false)
const duplicates = ref(false)
const expanded = ref('')
const details = ref({})
const deleting = ref('')
const limit = ref(8)
const lifetime = new AbortController()
let timer
const current = ref(false)
const groups = computed(() => {
  const d = data.value
  if (!d) return []
  const list = [
    ['影片', d.videoBytes, 'var(--press)'], ['字幕', d.subtitleBytes, '#967035'],
    ['处理中', d.processingBytes, 'var(--oxblood)'], ['播放缓存', d.cacheBytes, '#608078'],
    ['其他项目文件', d.otherBytes, '#77654e'],
  ]
  return list
})
const sum = computed(() => groups.value.reduce((n, [, size]) => n + size, 0))
const used = computed(() => Math.max(0, data.value.totalBytes - data.value.freeBytes))
const usage = computed(() => data.value.totalBytes ? used.value / data.value.totalBytes * 100 : 0)
const total = row => row.videoBytes + row.subtitleBytes + row.processingBytes
const rows = computed(() => {
  const list = data.value.movies.filter(row => !duplicates.value || row.duplicateOf)
  return newest.value ? list.sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt)) : list
})
const estimate = computed(() => categories.value.reduce((n, key) => n + plan.value[key + 'Bytes'], 0))

async function request(path, method = 'GET', body) {
  const res = await apiFetch(path, { method, signal: AbortSignal.any([lifetime.signal, AbortSignal.timeout(30000)]),
    ...(body && { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }) })
  const result = res.status !== 204 ? await res.json() : null
  if (!res.ok) throw new Error(result?.error || '操作失败，请重试。')
  return result
}
function showError(e) {
  if (lifetime.signal.aborted) return
  error.value = e instanceof TypeError || e.name === 'TimeoutError' ? '无法连接服务器，请稍后重试。' : e.message
}
async function refresh(force = false) {
  if (current.value || lifetime.signal.aborted) return
  if (!force && busy.value) { timer = setTimeout(() => refresh(), 5000); return }
  clearTimeout(timer)
  current.value = true
  try {
    const result = await request('/api/admin/storage' + (force ? '?refresh=1' : ''))
    if (!data.value || reserve.value === String(bytesToGiB(data.value.reserveBytes))) reserve.value = String(bytesToGiB(result.reserveBytes))
    data.value = result
    if (force || !busy.value) error.value = ''
  } catch (e) { showError(e) }
  finally {
    current.value = false
    if (!lifetime.signal.aborted) timer = setTimeout(() => refresh(), 60000)
  }
}
onMounted(() => refresh())
onBeforeUnmount(() => { clearTimeout(timer); lifetime.abort() })
async function perform(action) {
  if (busy.value || current.value) return
  busy.value = true
  error.value = message.value = ''
  try { await action() } catch (e) { showError(e) }
  finally { busy.value = false }
}
function save() {
  perform(async () => {
    if (!/^\d+$/.test(reserve.value.trim()) || Number(reserve.value) > 1048576) throw new Error('请填写非负整数 GiB。')
    const result = await request('/api/admin/storage', 'PUT', { reserveBytes: gibToBytes(reserve.value) })
    Object.assign(data.value, result)
    reserve.value = String(bytesToGiB(result.reserveBytes))
    message.value = '已将系统保留空间设为 ' + formatBytes(result.reserveBytes) + '。'
  })
}
function preview() {
  perform(async () => {
    plan.value = await request('/api/admin/storage/cleanup/preview', 'POST')
    categories.value = ['cache', 'upload'].filter(k => plan.value[k + 'Count'])
  })
}
function cleanup() {
  perform(async () => {
    const id = plan.value.id
    plan.value = null
    const result = await request('/api/admin/storage/cleanup', 'POST', {
      id, cache: categories.value.includes('cache'), uploads: categories.value.includes('upload'),
    })
    message.value = '清理 ' + result.cleaned + ' 项，共 ' + formatBytes(result.removedBytes) + '。跳过 ' + result.skipped + ' 项，失败 ' + result.failed + ' 项。'
    await refresh(true)
  })
}
async function toggleRow(row) {
  deleting.value = ''
  expanded.value = expanded.value === row.id ? '' : row.id
  if (!expanded.value || !row.videoBytes || details.value[row.id]?.codec) return
  try {
    details.value[row.id] = await request('/api/admin/storage/movies/' + row.id)
  } catch { details.value[row.id] = { unavailable: true } }
}
function remove(row) {
  perform(async () => {
    await request('/api/movies/' + row.id, 'DELETE')
    deleting.value = expanded.value = ''
    message.value = '已删除「' + filmTitle(row.name) + '」及其字幕。'
    await refresh(true)
  })
}
</script>

<template>
  <section class="storage" aria-labelledby="disk-title">
    <header>
      <h2 id="disk-title"><HardDrive :size="20"/>磁盘空间</h2>
      <span v-if="data">统计于 {{ new Date(data.scannedAt).toLocaleTimeString() }}</span>
      <button :disabled="busy || current" @click="refresh(true)"><RefreshCw :size="14" :class="{spin:current}"/>刷新</button>
    </header>
    <p v-if="!data && !error" role="status">正在统计数据目录…</p>
    <template v-if="data">
      <p v-if="data.unknown" class="error">暂时无法读取数据盘容量，请检查目录挂载和权限后刷新。</p>
      <template v-else>
        <div class="balance">
          <div>可供新任务使用 <strong>{{ formatBytes(data.availableBytes) }}</strong></div>
          <div>数据盘可用 <b>{{ formatBytes(data.freeBytes) }}</b> / {{ formatBytes(data.totalBytes) }}</div>
        </div>
        <div class="capacity" role="meter" aria-label="磁盘已用百分比" :aria-valuenow="Math.round(usage)" aria-valuemin="0" aria-valuemax="100">
          <i :style="{width:usage+'%'}"></i>
          <i class="reserved" :style="{width:(100-usage)*Math.min(1,(data.reserveBytes+data.pendingBytes)/(data.freeBytes||1))+'%'}"></i>
        </div>
        <div class="caption">
          <span>已用 {{ formatBytes(used) }} · {{ usage.toFixed(1) }}%</span>
          <span>系统保留 {{ formatBytes(data.reserveBytes) }}　任务预留 {{ formatBytes(data.pendingBytes) }}</span>
        </div>
        <p v-if="!data.availableBytes" class="error">已无可用预算。请释放空间或调整系统保留值，再上传影片。</p>
      </template>
      <form @submit.prevent="save">
        <label for="reserve">系统保留</label>
        <input id="reserve" v-model="reserve" inputmode="numeric" autocomplete="off" :disabled="busy"/> GiB
        <button :disabled="busy || current || reserve === String(bytesToGiB(data.reserveBytes))"><Check :size="15"/>保存</button>
        <button class="preview" type="button" :disabled="busy || current" @click="preview"><Eraser :size="15"/>预览可清理内容</button>
      </form>
      <div class="breakdown">
        <div class="label"><h3>数据目录</h3><span>文件合计 {{ formatBytes(sum) }}</span></div>
        <div v-if="sum" class="segments" aria-hidden="true">
          <i v-for="[label, size, color] in groups" :key="label" :style="{width:size/sum*100+'%',background:color}"></i>
        </div>
        <div class="legend">
          <div v-for="[label, size, color] in groups" :key="label">
            <span><i :style="{background:color}"></i>{{ label }}</span>
            <b>{{ formatBytes(size) }}</b>
          </div>
        </div>
        <p v-if="data.partial" class="error">有文件无法读取，本次统计不完整。</p>
      </div>
      <div v-if="plan" class="cleanup">
        <h3>清理预览</h3>
        <p v-if="!plan.cacheCount && !plan.uploadCount">没有可清理的闲置缓存或超时上传残件。</p>
        <template v-for="key in ['cache','upload']" :key="key">
          <button v-if="plan[key+'Count']" class="choice" :aria-pressed="categories.includes(key)"
            @click="categories = categories.includes(key) ? categories.filter(v=>v!==key) : [...categories,key]">
            <span class="box"><Check v-if="categories.includes(key)" :size="14"/></span>
            {{ key === 'cache' ? '已结束的闲置转码缓存' : '超过 24 小时的中断上传' }} · {{ plan[key+'Count'] }} 项
            <b>{{ formatBytes(plan[key+'Bytes']) }}</b>
          </button>
        </template>
        <p>仅清理选中的临时文件，执行时会跳过已恢复使用的项目。影片、字幕和待处理源文件会保留。</p>
        <div class="actions"><button @click="plan = null">关闭</button>
          <button v-if="categories.length" class="primary" :disabled="busy || current" @click="cleanup">确认清理 {{ formatBytes(estimate) }}</button>
        </div>
      </div>
    </template>
    <p v-if="message" role="status" class="result">{{ message }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <template v-if="data">
      <div class="list-head">
        <h3>影片占用 <small>{{ rows.length }} 部</small></h3>
        <button :aria-pressed="duplicates" @click="duplicates = !duplicates; limit = 8">仅看重复</button>
        <button @click="newest = !newest">{{ newest ? '最近上传 ↓' : '占用最大 ↓' }}</button>
      </div>
      <p v-if="!rows.length" class="empty-list">{{ duplicates ? '没有检测到源文件相同的影片。' : '片库暂无影片。' }}</p>
      <article v-for="row in rows.slice(0,limit)" :key="row.id">
        <button class="row" :aria-expanded="expanded === row.id" @click="toggleRow(row)">
          <span>{{ filmTitle(row.name) }} <small v-if="row.duplicateOf">源文件重复</small></span>
          <span>{{ row.processingBytes ? '处理中' : row.rooms?.length ? row.rooms.length+' 个房间选用' : '未选用' }}</span>
          <b>{{ formatBytes(total(row)) }}</b><ChevronDown :size="15"/>
        </button>
        <div v-if="expanded === row.id" class="details">
          <strong>{{ row.name }}</strong>
          <p>{{ new Date(row.createdAt).toLocaleDateString() }} 入库 · 影片 {{ formatBytes(row.videoBytes) }}
            <template v-if="details[row.id]?.codec"> · {{ details[row.id].codec.toUpperCase() }} · {{ details[row.id].width }} × {{ details[row.id].height }} · {{ details[row.id].audioTracks }} 条音轨</template>
            <template v-else-if="details[row.id] && !details[row.id].unavailable"> · 首次选入放映室时读取编码和音轨</template>
            <template v-else-if="row.videoBytes"> · {{ details[row.id]?.unavailable ? '暂时无法读取编码信息' : '正在读取编码信息…' }}</template>
            · {{ row.subtitles }} 份字幕 {{ formatBytes(row.subtitleBytes) }}
            <template v-if="row.processingBytes"> · 处理中 {{ formatBytes(row.processingBytes) }}</template>
          </p>
          <p v-if="row.rooms?.length">选用房间　{{ row.rooms.join('、') }}</p>
          <p v-if="row.duplicateOf">相同源文件　{{ data.movies.find(m => m.id === row.duplicateOf)?.name }} · 请核对编码版本和字幕</p>
          <a v-if="row.processingBytes" href="#library">到片库查看处理进度</a>
          <template v-else-if="deleting === row.id">
            <p class="error">永久删除此影片、字幕和相关进度？预计释放 {{ formatBytes(total(row)) }}。所有选用它的房间将停止播放。</p>
            <div class="actions"><button :disabled="busy" @click="deleting = ''">取消</button><button class="primary" :disabled="busy || current" @click="remove(row)">确认永久删除</button></div>
          </template>
          <button v-else class="danger" @click="deleting = row.id"><Trash2 :size="14"/>删除影片</button>
        </div>
      </article>
      <button v-if="rows.length>limit" class="more" @click="limit+=16">显示更多影片</button>
    </template>
  </section>
</template>

<style scoped>
.storage { margin: 22px 0; padding: 22px 26px; border:1px solid var(--edge); background:var(--grain) var(--panel); background-blend-mode:soft-light; box-shadow:2px 3px 0 #58472c22; font-size:13px; }
header, h2, .balance, .caption, form, .label, .legend, .list-head, .actions, button { display:flex; align-items:center; gap:9px; }
header, .list-head { padding-bottom:9px; border-bottom:3px double var(--edge); }
h2, h3 { margin-right:auto; color:var(--press); }
header span, small, .caption, .balance, .legend, .details, .cleanup p, .empty-list { color:var(--muted); }
button:not(.primary) { background:none; color:var(--press); border:1px solid transparent; padding:5px 8px; font-size:13px; }
button:not(.primary):enabled:hover, button[aria-pressed=true]:not(.choice) { background:var(--raised); border-color:var(--line); }
button:disabled { opacity:.5; }
.balance, .caption { justify-content:space-between; align-items:baseline; }
.balance { margin:17px 0 10px; }
.balance strong { font:700 28px var(--mono); color:var(--press); margin-left:8px; }
.capacity, .segments { display:flex; background:var(--raised); overflow:hidden; }
.capacity { height:18px; position:relative; border:1px solid var(--edge); }
.capacity i { background:var(--press); }
.capacity .reserved { background:repeating-linear-gradient(-45deg,#b18550 0 3px,var(--raised) 3px 6px); }
.capacity::after { content:''; position:absolute; inset:0; background:repeating-linear-gradient(90deg,transparent 0 calc(5% - 1px),#fff8dc88 calc(5% - 1px) 5%); }
.caption { font-size:12px; margin:7px 0 16px; }
form { border-top:1px dotted var(--line); padding:14px 0; }
form input { text-align:right; padding:5px 8px; width:88px; font:15px var(--mono); background:var(--field); border:1px solid var(--line); }
form .preview { margin-left:auto; border-color:var(--edge); }
.breakdown, .cleanup, .details { padding:14px 16px; background:#e9dcb668; }
.segments { margin:10px 0; height:7px; }
.legend { display:grid; grid-template-columns:repeat(5,1fr); margin-top:10px; }
.legend i { display:inline-block; width:8px; height:8px; margin-right:6px; }
.legend b { display:block; margin:2px 0 0 14px; }
b { font:600 14px var(--mono); color:var(--ink); }
.list-head { margin-top:17px; }
.row { display:grid; grid-template-columns:1fr 120px 104px 16px; align-items:center; width:100%; min-height:42px; text-align:left; }
.row span:first-child { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; font-weight:600; font-size:14px; }
.row span:nth-child(2), .row b { text-align:right; }
.row span:nth-child(2) { color:var(--muted); }
.row small, button.danger { color:var(--danger); }
.row[aria-expanded=true] svg { transform:rotate(180deg); }
article { border-bottom:1px solid var(--line); }
.details { overflow-wrap:anywhere; line-height:1.9; }
.details a { text-decoration:underline; }
.actions { justify-content:flex-end; }
.cleanup, .result, .error, .empty-list { margin-top:12px; }
.cleanup { border-left:3px solid var(--oxblood); }
.cleanup p { margin:6px 0; }
.choice { width:100%; }
.choice b { margin-left:auto; }
.box { width:16px; height:16px; border:1px solid var(--edge); }
.choice[aria-pressed=true] .box { background:var(--press); color:var(--cream); }
.result { color:var(--live); }
.more { margin:10px auto 0; }
</style>
