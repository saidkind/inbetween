import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useAudioDevices } from './useAudioDevices.js'
import { createMeter, speaking, playFrame } from './audio.js'
import captureURL from './voice-capture.js?url&no-inline'

export function useVoiceSession(base, getPlayer) {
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
  const devices = useAudioDevices(getPlayer, voiceSink, id => call && attachMicrophone(call, id))
  const { inputId, inputBusy, canOutput, refresh, routeOutput } = devices
  const inRoom = computed(() => ['waiting', 'connected', 'peer-muted'].includes(state.value))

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

  function connect(session) {
    state.value = 'connecting'
    const url = new URL(base + '/voice', location.origin)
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
      } else if (!peer.value?.muted) {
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

  function resume() { return call?.context.resume() }
  return { state, muted, self, peer, selfSpeaking, peerSpeaking, volume, error, interrupted, inRoom,
    devices, join, exitRoom, resume, toggleMic, adjustVolume, saveVolume }
}
