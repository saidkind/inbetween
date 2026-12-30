<script setup>
import { computed, ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { Check, X, SlidersHorizontal } from 'lucide-vue-next'
import { speedLabel } from './watchStatus.js'
import { clock } from './playbackClock.js'
import { qualityName } from './movieQuality.js'

const props = defineProps({
  state: Object, controls: Object, position: Number, ahead: Number, route: String, supported: Boolean, streaming: Boolean,
})
const emit = defineEmits(['close', 'stream'])
const panel = ref(null)
const message = ref(null)
watch(() => props.state.issue, issue => {
  if (issue) message.value?.scrollIntoView({ block: 'nearest' })
}, { flush: 'post' })
const rates = [0, 250000, 500000, 1000000, 2000000, 4000000]
const source = computed(() => {
  const info = props.state.info
  if (!info?.sourceCodec || !info.bitDepth) return ''
  const codec = { hevc: 'H.265', h264: 'H.264', av1: 'AV1', vp9: 'VP9' }[info.sourceCodec]
  if (!codec) return ''
  return [codec, info.bitDepth + ' 位', info.hdr ? 'HDR ' + info.hdr : 'SDR'].join(' · ')
})
const accelerationMode = computed(() => {
  const { encoder, acceleration } = props.state.stats ?? {}
  if (encoder === 'h264_videotoolbox') {
    return acceleration === 'vt' ? 'VideoToolbox · 硬件解码、缩放和编码' : 'VideoToolbox · 硬件编码'
  }
  if (encoder !== 'h264_amf') return ''
  if (acceleration === 'd3d11' || acceleration === 'amf') return 'AMD AMF · GPU 解码、缩放和编码'
  if (acceleration === 'd3d11-cpu') return 'AMD AMF · GPU 解码和编码，CPU 缩放'
  return 'AMD AMF · GPU 编码，CPU 解码和缩放'
})
const chosen = computed(() => props.state.pending?.id || props.state.current.id)
const limit = computed(() => props.state.pending?.limit ?? props.state.limit)
const option = computed(() => props.state.info?.options.find(q => q.id === chosen.value))
const warning = computed(() => limit.value && option.value?.bitrate > 8 * limit.value / 1.25)
const unavailable = computed(() => !props.supported || !props.state.info)
function apply(id, bytes) { props.controls.change(id, bytes) }
let statusTimer
const stats = computed(() => props.state.stats)
const lead = computed(() => Math.max(0, Math.floor(stats.value?.produced - props.position)))
function updateStatus() { if (props.state.current.id !== 'original') props.controls.updateStatus() }
onBeforeUnmount(() => clearInterval(statusTimer))
onMounted(() => {
  updateStatus()
  statusTimer = setInterval(updateStatus, 2000)
  props.controls.load()
  panel.value?.focus({ preventScroll: true })
})
</script>

<template>
  <aside ref="panel" role="dialog" aria-label="画质与带宽设置" tabindex="-1" class="quality-panel" @wheel.stop>
    <header><SlidersHorizontal :size="17"/><strong>画质与带宽</strong><span>仅本机</span>
      <button type="button" aria-label="关闭画质设置" @click="emit('close')"><X :size="18"/></button>
    </header>
    <div class="quality-content">
      <div class="quality-meta">
        <span>{{ route }} · 连续可播 {{ clock(ahead) }}</span>
        <span>下载 {{ speedLabel(state.speed) }}</span>
      </div>
      <div v-if="state.recovery" class="quality-message" role="status">
        {{ state.recovery }}正在重试视频分片。
        <button type="button" @click="controls.retryTransfer">立即重试</button>
      </div>
      <p v-if="state.loading" role="status">正在检测片源和转码速度，首次检测需要一点时间…</p>
      <div v-else-if="source" class="quality-meta">
        <span>原画 {{ source }}</span>
        <span v-if="state.info.options.some(q => q.id !== 'original')">转码 H.264 · SDR</span>
      </div>
      <div class="quality-list" aria-label="播放画质" role="group">
        <button v-for="q in state.info?.options" :key="q.id" type="button" :data-quality="q.id"
          :aria-pressed="chosen === q.id" :disabled="q.id !== 'original' && unavailable"
          @click="apply(q.id, limit)">
          <Check :size="15" :style="{visibility: chosen === q.id ? 'visible' : 'hidden'}"/>
          <b>{{ qualityName(q) }}</b>
          <span>{{ q.width }} × {{ q.height }}</span>
          <small>{{ q.id === 'original' ? (q.bitrate / 1e6).toFixed(2) + ' Mbps' : (Math.round(q.bitrate * 45 / 1000000) / 100).toFixed(2) + ' GB/时' }}</small>
        </button>
      </div>
      <p v-if="!supported">此浏览器不支持分片播放，无法切换码率或限速。</p>
      <p v-else-if="state.info?.reason">{{ state.info.reason }}</p>
      <p v-else-if="state.info?.note" class="caution">{{ state.info.note }}</p>
      <p v-if="state.info?.onDemand && state.current.id === 'original' && !state.pending && !state.stopped">{{ state.stats?.encoder === 'copy' ? '原片按需封装，视频保持原编码。' : '原文件直接播放。' }}</p>
      <p v-if="state.info?.locked" class="caution">服务器已关闭额外画质和下载限速。</p>
      <div class="quality-heading">视频下载限速 <span>包含预加载 · 通过服务器传输</span></div>
      <div role="group" aria-label="视频下载限速" class="quality-limits">
        <button v-for="rate in rates" :key="rate" type="button" :data-limit="rate"
          :disabled="rate > 0 && (unavailable || state.info?.locked)" :aria-pressed="rate === limit"
          @click="apply(chosen, rate)">{{ !rate ? '不限速' : rate < 1e6 ? rate / 1000 + ' KB/s' : rate / 1e6 + ' MB/s' }}</button>
      </div>
      <p v-if="warning" class="caution">{{ option.bitrate > limit * 8 ? '限速低于影片平均码率，可能卡顿。' : '带宽余量偏小。' }}建议降低码率或提高下载上限。</p>
      <p v-if="route.includes('直连')" class="caution">选择低码率或限速后将改走服务器。</p>
      <div class="quality-settings">
        <button type="button" role="switch" :aria-checked="streaming" :disabled="!supported" @click="emit('stream')">
          5 分钟缓冲 <span class="stream-track"></span>
        </button>
        <button type="button" role="switch" :aria-checked="state.remember" @click="controls.remember(!state.remember)">
          记住本机选择 <span class="stream-track"></span>
        </button>
      </div>
      <div v-if="state.pending" role="status" class="quality-message">
        {{ state.changing ? '正在对齐画面…' : state.pending.id === state.current.id && state.pending.limit !== state.limit ? '正在更新下载限速…' :
          '正在准备' + (option ? qualityName(option) : '播放') + '…' }}
        <button v-if="!state.changing && !state.stopped" type="button" @click="controls.cancel">取消切换</button>
      </div>
      <div v-else-if="state.issue" ref="message" role="alert" class="quality-message">
        {{ state.issue }}
        <button type="button" @click="controls.retry">重试</button>
        <button v-if="state.slow" type="button" @click="controls.holdAndRetry">仅暂停本机再切换</button>
        <button v-if="state.stopped && state.info?.options.some(q => q.id === 'original')" type="button" @click="apply('original', 0)">返回原画{{ state.limit ? '并解除限速' : '' }}（流量可能增加）</button>
      </div>
      <div v-else-if="state.current.id !== 'original'" class="quality-meta">
        <span>{{ state.hardware ? '硬件转码' : '软件转码' }} · 目标 {{ state.current.bitrate / 1e6 }} Mbps</span>
        <span v-if="state.stats?.bitrate">实际均值 {{ (state.stats.bitrate / 1e6).toFixed(2) }} Mbps</span>
      </div>
      <div v-if="state.current.id !== 'original' && Number.isFinite(stats?.produced)" class="live-transcode">
        <div class="quality-meta">
          <strong>{{ stats.failed ? '转码中断' : stats.finished ? '已生成到片尾' : stats.held ? '预取充足，等待继续' : '正在转码' }}</strong>
          <span v-if="stats.reused">共用转码</span>
          <span v-if="stats.recentSpeed && !stats.held && !stats.finished">近期 {{ stats.recentSpeed.toFixed(1) }}×</span>
        </div>
        <div class="quality-meta">
          <span>已生成至 {{ clock(stats.produced) }}</span>
          <span>领先画面 {{ lead }} 秒</span>
        </div>
      </div>
      <div v-if="accelerationMode && state.current.id !== 'original'" class="quality-meta">{{ accelerationMode }}</div>
      <footer class="quality-meta">
        <span v-if="state.stats?.encoderSpeed">首片 {{ (state.stats.firstMs / 1000).toFixed(1) }} 秒 · 平均 {{ state.stats.encoderSpeed.toFixed(1) }}×</span>
        <span v-else>仅影响当前观看端</span>
        <button type="button" @click="controls.diagnostics">导出播放诊断</button>
      </footer>
    </div>
  </aside>
</template>

<style scoped>
.quality-panel {
  position: absolute; z-index: 9; bottom: 9px; right: 12px; width: min(356px, calc(100% - 24px));
  display: flex; flex-direction: column; max-height: calc(100% - 18px); overflow: hidden;
  background: #16221dfc; border: 1px solid #706a54; color: var(--ink); border-radius: 9px;
  box-shadow: 0 8px 34px #0008; font-size: 13px; outline: none;
}
.expanded .quality-panel, .screen:fullscreen .quality-panel { bottom: 65px; max-height: calc(100% - 82px); }
.quality-content { padding: 0 14px 12px; overflow: auto; overscroll-behavior: contain; scrollbar-width: thin; }
header, .quality-heading, .quality-meta, .quality-settings, .quality-settings button { display:flex; align-items:center; justify-content:space-between; gap: 6px; }
header { padding: 8px 10px 8px 15px; border-bottom: 1px solid #ffffff1f; color: var(--accent); }
header strong { font-size: 16px; color: var(--ink); }
header span, .quality-heading span { margin-left: auto; color: var(--muted); font-size:12px; }
button { color:inherit; background:none; padding: 5px; border: 0; }
button:not(:disabled):hover { color:var(--accent); background:#ffffff0e; }
button[aria-pressed=true] { color: var(--accent); background:#e3bd7c1c; }
header button { display:flex; }
.quality-meta { color:var(--muted);font-size:12px; padding:6px 0 4px; }
.quality-list button { display:grid;grid-template-columns:18px 1fr 1fr 1fr; gap:5px; text-align:left; width:100%; align-items:center; padding:6px 5px; border-radius:5px; }
.live-transcode { border-left: 2px solid var(--accent); margin: 9px 0; padding: 2px 9px 6px; background: #e3bd7c10; }
.live-transcode strong { color: var(--accent); }
footer.quality-meta { padding-bottom: 0; }
.quality-list span, small { font-size:12px; color:var(--muted); }
small { text-align:right; }
.quality-heading { border-top:1px solid #ffffff1c; margin:8px 0; padding-top:10px; }
.quality-limits { display:grid; grid-template-columns: repeat(3,1fr); gap:5px; }
.quality-limits button { font-size:12px; border:1px solid #ffffff24; border-radius:5px; }
.quality-limits button[aria-pressed=true] { border-color:var(--accent); }
.quality-settings { margin-top:9px; }
.quality-settings button { font-size:12px; gap:8px; padding-inline:0; }
[aria-checked=true] .stream-track {background:var(--accent);}
[aria-checked=true] .stream-track::before {transform:translateX(18px);background:var(--on-accent);}
p, .quality-message { color:var(--muted); font-size:12px; margin:7px 0 3px; }
.caution, .quality-message, .quality-message button {color:var(--accent);}
.quality-message button {text-decoration:underline;}
</style>
