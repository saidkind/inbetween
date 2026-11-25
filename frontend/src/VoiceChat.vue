<script setup>
import SelectCaption from './SelectCaption.js'
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { AudioLines, Mic, MicOff, Phone, PhoneOff, Volume2 } from 'lucide-vue-next'
import captureURL from './voice-capture.js?url&no-inline'
import { useAudioDevices } from './useAudioDevices.js'

const props = defineProps({ base: { type: String, required: true }, player: HTMLMediaElement })
const state = ref('idle')
const muted = ref(false)
const self = ref(null)
const peer = ref(null)
const selfSpeaking = ref(false)
const peerSpeaking = ref(false)
const volume = ref(100)
const error = ref('')
const interrupted = ref(false)
let call = null
const voiceSink = shallowRef(null)
const { canList, canOutput, canPickOutput, devices, inputs, outputs, inputId, outputId,
  inputBusy, outputBusy, inputError, outputError, refresh, authorize, selectInput, selectOutput, routeOutput }
  = useAudioDevices(() => props.player, voiceSink, id => call && attachMicrophone(call, id))
function defaultDevice(kind, fallback) {
  return devices.value.find(d => d.kind === kind && d.deviceId === 'default')?.label || fallback
}
const hasMicLabels = computed(() => inputs.value.some(d => d.label))
const labels = {
  idle: '加入后可以和朋友边看边聊。',
  permission: '等待麦克风授权…',
  connecting: '正在连接语音…',
  waiting: '已加入，等待朋友加入语音。',
  connected: '通话中',
  'peer-muted': '通话中 · 对方已静音',
}
const inRoom = computed(() => ['waiting', 'connected', 'peer-muted'].includes(state.value))
const status = computed(() => labels[state.value] + (muted.value ? ' · 自己已静音' : ''))

const members = computed(() => {
  if (!self.value) return []
  const list = [{ user: self.value, own: true, active: selfSpeaking.value, micOff: muted.value }]
  if (peer.value) list.push({ user: peer.value, own: false, active: peerSpeaking.value, micOff: peer.value.muted })
  return list
})

function createMeter(ctx) {
  const node = ctx.createAnalyser()
  node.fftSize = 2048
  return { node, samples: new Float32Array(node.fftSize), lastSound: -Infinity }
}

function speaking(meter, enabled, now) {
  if (!meter) return false
  if (!enabled) {
    meter.lastSound = -Infinity
    return false
  }
  meter.node.getFloatTimeDomainData(meter.samples)
  let energy = 0
  for (const sample of meter.samples) energy += sample * sample
  // Roughly -38 dBFS, with a short hold between syllables.
  if (energy / meter.samples.length > 0.0125 ** 2) meter.lastSound = now
  return now - meter.lastSound < 280
}

function volumeKey(listener, speaker) {
  return 'inbetween.voice.volume.' + listener.id + '.' + speaker.id
}

function storedVolume(listener, speaker) {
  try {
    const raw = localStorage.getItem(volumeKey(listener, speaker))
    if (raw !== null && raw !== '') {
      const n = Number(raw)
      if (Number.isFinite(n) && n >= 0 && n <= 200) return n
    }
  } catch { /* Storage is optional. */ }
  return 100
}

function adjustVolume(e) {
  if (!call?.gain) return
  volume.value = Number(e.target.value)
  const gain = call.gain.gain
  const now = call.context.currentTime
  gain.cancelScheduledValues(now)
  gain.setValueAtTime(gain.value, now)
  gain.linearRampToValueAtTime(volume.value / 100, now + 0.015)
}

function saveVolume() {
  if (!self.value || !peer.value) return
  try { localStorage.setItem(volumeKey(self.value, peer.value), String(volume.value)) } catch { /* Storage is optional. */ }
}

function applyRoster(session, roster) {
  if (peer.value?.id !== roster.peer?.id) {
    session.peerMeter?.node.disconnect()
    session.gain?.disconnect()
    session.peerMeter = session.gain = null
    session.nextPlay = 0
    peerSpeaking.value = false
    if (roster.peer) {
      volume.value = storedVolume(roster.self, roster.peer)
      session.peerMeter = createMeter(session.context)
      session.gain = session.context.createGain()
      session.gain.gain.value = volume.value / 100
      session.peerMeter.node.connect(session.gain).connect(session.playback)
    }
  }
  self.value = roster.self
  peer.value = roster.peer
  if (roster.peer?.muted) {
    peerSpeaking.value = false
    session.peerMeter.lastSound = -Infinity
  }
  state.value = !roster.peer ? 'waiting' : roster.peer.muted ? 'peer-muted' : 'connected'
  updateCapture()
}

function leave(message = '') {
  const session = call
  call = null
  voiceSink.value = null
  if (session) {
    clearTimeout(session.timer)
    clearInterval(session.meterTimer)
    session.socket?.close()
    session.stream?.getTracks().forEach(track => track.stop())
    if (session.speaker) {
      session.speaker.pause()
      session.speaker.srcObject = null
    }
    session.capture?.port.close()
    session.context?.close().catch(() => {})
  }
  self.value = peer.value = null
  selfSpeaking.value = peerSpeaking.value = false
  state.value = 'idle'
  muted.value = false
  interrupted.value = false
  error.value = message
}

function updateCapture() {
  const hasPartner = state.value === 'connected' || state.value === 'peer-muted'
  call.capture.port.postMessage(hasPartner && !muted.value)
}

function toggleMic() {
  if (!call || call.socket.readyState !== WebSocket.OPEN) return
  muted.value = !muted.value
  if (muted.value) {
    selfSpeaking.value = false
    call.selfMeter.lastSound = -Infinity
  }
  call.stream.getAudioTracks()[0].enabled = !muted.value
  updateCapture()
  call.socket.send(muted.value ? 'mute' : 'unmute')
}

function playFrame(session, data) {
  const ctx = session.context
  if (!session.peerMeter || peer.value?.muted || ctx.state !== 'running' || data.byteLength !== 640) return
  const now = ctx.currentTime
  // Leave a small jitter buffer, and discard late bursts instead of building up delay.
  if (session.nextPlay > now + 0.18) return
  const pcm = new Int16Array(data)
  const buffer = ctx.createBuffer(1, pcm.length, 16000)
  const samples = buffer.getChannelData(0)
  for (let i = 0; i < pcm.length; i++) samples[i] = pcm[i] / 32768
  const output = ctx.createBufferSource()
  output.buffer = buffer
  output.connect(session.peerMeter.node)
  const start = session.nextPlay > now ? session.nextPlay : now + 0.06
  output.start(start)
  session.nextPlay = start + buffer.duration
}

function connect(session) {
  state.value = 'connecting'
  const url = new URL(props.base + '/voice', location.origin)
  url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
  const socket = new WebSocket(url, 'inbetween.voice.v2')
  session.socket = socket
  socket.binaryType = 'arraybuffer'
  session.timer = setTimeout(() => {
    if (call === session) leave('语音连接超时，请重新加入。')
  }, 15000)
  socket.onmessage = ({ data }) => {
    if (call !== session) return
    if (typeof data === 'string') {
      clearTimeout(session.timer)
      applyRoster(session, JSON.parse(data))
    } else {
      playFrame(session, data)
    }
  }
  socket.onclose = ({ code }) => {
    if (call === session) leave(code === 4001 ? '两位语音席位都有人了，请稍后再加入。' : '语音连接已断开，可以重新加入。')
  }
  session.capture.port.onmessage = ({ data }) => {
    if (call === session && !muted.value && state.value !== 'waiting' &&
        socket.readyState === WebSocket.OPEN && socket.bufferedAmount < 3840) socket.send(data)
  }
}

async function attachMicrophone(session, id) {
  const audio = { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true }
  if (id) audio.deviceId = { exact: id }
  const stream = await navigator.mediaDevices.getUserMedia({ audio })
  if (call !== session) {
    stream.getTracks().forEach(t => t.stop())
    return
  }
  const track = stream.getAudioTracks()[0]
  track.enabled = !muted.value
  try {
    const source = session.context.createMediaStreamSource(stream)
    source.connect(session.selfMeter.node)
    session.source?.disconnect()
    session.stream?.getTracks().forEach(t => t.stop())
    session.source = source
    session.stream = stream
    track.onended = () => {
      if (call === session && session.stream === stream) leave('麦克风连接已中断，请选择设备后重新加入。')
    }
    refresh()
  } catch (e) {
    stream.getTracks().forEach(t => t.stop())
    throw e
  }
}

// Some browsers can route a media element but cannot route an AudioContext.
function preparePlayback(session) {
  const ctx = session.context
  session.playback = ctx.destination
  if (!canOutput) return
  if (typeof ctx.setSinkId === 'function') {
    voiceSink.value = ctx
  } else {
    session.playback = ctx.createMediaStreamDestination()
    session.speaker = new Audio()
    session.speaker.srcObject = session.playback.stream
    voiceSink.value = session.speaker
    return session.speaker.play()
  }
}

async function join() {
  if (call || inputBusy.value) return
  error.value = ''
  if (!window.isSecureContext) {
    error.value = '请通过 HTTPS 房间链接或本机 localhost 打开，以使用麦克风。'
    return
  }
  if (!navigator.mediaDevices?.getUserMedia || !window.AudioContext || !window.AudioWorkletNode) {
    error.value = '当前浏览器无法使用实时语音，请用支持麦克风和 Web Audio 的浏览器打开。'
    return
  }
  const session = { nextPlay: 0 }
  call = session
  state.value = 'permission'
  try {
    const ctx = new AudioContext({ latencyHint: 'interactive' })
    session.context = ctx
    session.selfMeter = createMeter(ctx)
    await Promise.all([ctx.resume(), preparePlayback(session), routeOutput(),
      attachMicrophone(session, inputId.value), ctx.audioWorklet.addModule(captureURL)])
    if (call !== session) return
    session.capture = new AudioWorkletNode(ctx, 'voice-capture', { channelCount: 1, channelCountMode: 'explicit' })
    session.capture.onprocessorerror = () => {
      if (call === session) leave('麦克风音频处理已中断，请重新加入。')
    }
    session.selfMeter.node.connect(session.capture)
    session.meterTimer = setInterval(() => {
      const now = performance.now()
      const running = ctx.state === 'running'
      selfSpeaking.value = speaking(session.selfMeter, running && inRoom.value && !muted.value, now)
      peerSpeaking.value = speaking(session.peerMeter, running && peer.value && !peer.value.muted, now)
    }, 65)
    // The worklet emits frames through its port and renders silence locally.
    session.capture.connect(ctx.destination)
    ctx.onstatechange = () => {
      if (call === session) interrupted.value = ctx.state !== 'running'
    }
    connect(session)
  } catch (e) {
    if (call !== session) return
    const messages = {
      NotAllowedError: '麦克风未获授权，请在浏览器的网站权限中允许麦克风后重新加入。',
      NotFoundError: '未找到麦克风，请连接设备后重新加入。',
      OverconstrainedError: '上次选择的麦克风不可用，请在音频设备中重新选择。',
      NotReadableError: '无法读取麦克风，请检查系统权限或设备占用。',
    }
    leave(messages[e.name] || '无法启动语音，请检查麦克风和网络后重试。')
  }
}

function exitRoom() { leave() }
onMounted(() => window.addEventListener('pagehide', exitRoom))
onBeforeUnmount(() => {
  window.removeEventListener('pagehide', exitRoom)
  exitRoom()
})
</script>

<template>
  <section class="panel sync-panel voice-panel" aria-labelledby="voice-heading">
    <div class="panel-heading"><h2 id="voice-heading"><AudioLines :size="20" aria-hidden="true"/>实时语音</h2></div>
    <p class="voice-status" role="status" aria-atomic="true">{{ error || status }}</p>
    <ul v-if="self" class="voice-members" aria-label="语音成员">
      <li v-for="member in members" :key="member.own ? 'self' : member.user.id">
        <div class="voice-member-row" :class="{ speaking: member.active }">
          <span class="voice-member-icon" aria-hidden="true"><component :is="member.micOff ? MicOff : member.active ? AudioLines : Mic" :size="16"/></span>
          <strong>{{ member.user.username }}<small v-if="member.own">（你）</small></strong>
          <span>{{ member.micOff ? '已静音' : member.active ? '正在说话' : '未说话' }}</span>
        </div>
        <div v-if="!member.own" class="voice-volume">
          <label for="voice-listen-volume"><Volume2 :size="14" aria-hidden="true"/>本机收听音量</label><output for="voice-listen-volume">{{ volume }}%</output>
          <input id="voice-listen-volume" type="range" min="0" max="200" step="1" :value="volume" :aria-label="member.user.username + ' 的收听音量'" :aria-valuetext="volume + '%'" @input="adjustVolume" @change="saveVolume">
        </div>
      </li>
    </ul>
    <div class="voice-actions">
      <button v-if="state === 'idle'" class="secondary" :disabled="inputBusy" @click="join"><Phone :size="16" aria-hidden="true"/>加入语音</button>
      <button v-if="inRoom" class="secondary" @click="toggleMic"><component :is="muted ? MicOff : Mic" :size="16" aria-hidden="true"/>{{ muted ? '打开麦克风' : '静音麦克风' }}</button>
      <button v-if="state !== 'idle'" class="secondary" @click="exitRoom"><PhoneOff :size="16" aria-hidden="true"/>{{ inRoom ? '退出语音' : '取消' }}</button>
      <button v-if="inRoom && interrupted" class="secondary" @click="call?.context.resume()">恢复语音</button>
    </div>
    <details class="audio-devices">
      <summary>音频设备</summary>
      <label for="voice-input">麦克风</label>
      <select id="voice-input" :value="inputId" :disabled="!canList || inputBusy || ['permission','connecting'].includes(state)" @change="selectInput">
        <SelectCaption/>
        <option value="">{{ defaultDevice('audioinput', '浏览器默认麦克风') }}</option>
        <option v-if="inputId && !inputs.some(d => d.deviceId === inputId)" :value="inputId">上次选择的麦克风（暂未列出）</option>
        <option v-for="(d, i) in inputs" :key="d.deviceId" :value="d.deviceId">{{ d.label || '麦克风 ' + (i + 1) }}</option>
      </select>
      <button v-if="canList && !hasMicLabels && state === 'idle'" class="secondary" :disabled="inputBusy" @click="authorize">{{ inputBusy ? '正在读取设备…' : '授权麦克风以列出设备' }}</button>
      <p v-if="!canList">此页面无法列出设备，请使用支持设备选择的浏览器，并通过 HTTPS 或本机 localhost 打开。</p>
      <p v-if="inputError" class="error" role="alert">{{ inputError }}</p>
      <label for="room-output">输出设备</label>
      <select id="room-output" :value="outputId" :disabled="!canOutput || outputBusy" aria-describedby="room-output-help" @change="selectOutput">
        <SelectCaption/>
        <option value="">{{ defaultDevice('audiooutput', '系统默认输出') }}</option>
        <option v-if="outputId && !outputs.some(d => d.deviceId === outputId)" :value="outputId">上次选择的输出设备</option>
        <option v-for="(d, i) in outputs" :key="d.deviceId" :value="d.deviceId">{{ d.label || '输出设备 ' + (i + 1) }}</option>
        <option v-if="canPickOutput" value=":choose">选择其他输出设备…</option>
      </select>
      <p id="room-output-help">{{ canOutput ? '用于本机的电影和语音播放。' : '此浏览器跟随系统输出，可在系统声音设置中更换。' }}</p>
    </details>
    <p v-if="outputError" class="voice-status" role="status">{{ outputError }}</p>
  </section>
</template>
