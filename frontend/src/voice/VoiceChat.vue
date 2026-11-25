<script setup>
import { computed } from 'vue'
import { AudioLines, Mic, MicOff, Phone, PhoneOff, Volume2 } from 'lucide-vue-next'
import SelectCaption from '../shared/SelectCaption.js'
import { useVoiceSession } from './useVoiceSession.js'

const props = defineProps({ base: { type: String, required: true }, player: HTMLMediaElement })
const { state, muted, self, peer, selfSpeaking, peerSpeaking, volume, error, interrupted, inRoom,
  devices: audioDevices, join, exitRoom, resume, toggleMic, adjustVolume, saveVolume } =
  useVoiceSession(props.base, () => props.player)
const { canList, canOutput, canPickOutput, devices, inputs, outputs, inputId, outputId,
  inputBusy, outputBusy, inputError, outputError, authorize, selectInput, selectOutput } = audioDevices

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
const status = computed(() => labels[state.value] + (muted.value ? ' · 自己已静音' : ''))

const members = computed(() => {
  if (!self.value) return []
  const list = [{ user: self.value, own: true, active: selfSpeaking.value, micOff: muted.value }]
  if (peer.value) list.push({ user: peer.value, own: false, active: peerSpeaking.value, micOff: peer.value.muted })
  return list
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
      <button v-if="inRoom && interrupted" class="secondary" @click="resume()">恢复语音</button>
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
