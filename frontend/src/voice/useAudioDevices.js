import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'

function preference(key) {
  try { return localStorage.getItem('inbetween.audio.' + key) || '' } catch { return '' }
}

function remember(key, id) {
  try { localStorage.setItem('inbetween.audio.' + key, id) } catch { /* Storage is optional. */ }
}

function options(devices, kind) {
  return devices.filter(d => d.kind === kind && d.deviceId && d.deviceId !== 'default')
}

export function useAudioDevices(getPlayer, voiceSink, replaceMic) {
  const media = navigator.mediaDevices
  const canList = Boolean(media?.enumerateDevices)
  const canOutput = window.isSecureContext && typeof HTMLMediaElement.prototype.setSinkId === 'function'
  const canPickOutput = canOutput && typeof media?.selectAudioOutput === 'function'
  const devices = shallowRef([])
  const inputs = computed(() => options(devices.value, 'audioinput'))
  const outputs = computed(() => options(devices.value, 'audiooutput'))
  const inputId = ref(preference('microphone'))
  const outputId = ref(canOutput ? preference('output') : '')
  const inputBusy = ref(false)
  const outputBusy = ref(false)
  const inputError = ref('')
  const outputError = ref('')
  // A new film element or a new call can arrive while a device change is pending.
  let outputQueue = Promise.resolve()
  let refreshVersion = 0
  let disposed = false
  let permissionStream

  function releasePermissionStream() {
    permissionStream?.getTracks().forEach(track => track.stop())
    permissionStream = null
  }

  function routeOutput(requested) {
    const run = async () => {
      if (!canOutput || disposed) return
      const previous = outputId.value
      const id = requested ?? previous
      const targets = [getPlayer(), voiceSink.value].filter(Boolean)
      async function apply(targetId) {
        for (const target of targets) {
          if (target !== getPlayer() && target !== voiceSink.value) continue
          if (target.sinkId !== targetId) {
            try { await target.setSinkId(targetId) } catch (e) {
              if (target === getPlayer() || target === voiceSink.value) throw e
            }
          }
        }
      }
      try {
        await apply(id)
        if (disposed) return
        outputId.value = id
        if (requested !== undefined) {
          remember('output', id)
          outputError.value = ''
        }
      } catch {
        if (disposed) return
        // Restore both outputs together, including the target that already switched.
        if (id !== previous) {
          try {
            await apply(previous)
            outputError.value = '未能切换输出设备，请检查连接和网站权限。'
            return
          } catch { /* The previous device may have disconnected too. */ }
        }
        try {
          await apply('')
          outputId.value = ''
          remember('output', '')
          outputError.value = '输出设备不可用，已切回系统默认输出。'
        } catch { outputError.value = '输出设备不可用，请重新选择。' }
      }
    }
    outputQueue = outputQueue.then(run)
    return outputQueue
  }

  async function refresh() {
    if (!canList || disposed) return
    const version = ++refreshVersion
    try {
      const list = await media.enumerateDevices()
      if (disposed || version !== refreshVersion) return
      const removedOutput = outputs.value.some(d => d.deviceId === outputId.value) &&
        !list.some(d => d.kind === 'audiooutput' && d.deviceId === outputId.value)
      devices.value = list
      if (removedOutput) {
        const removed = outputId.value
        await routeOutput('')
        if (outputId.value === '' && removed) outputError.value = '输出设备已断开，当前使用系统默认输出。'
      }
    } catch { inputError.value = '未能读取设备列表，请检查网站权限后重试。' }
  }

  async function authorize() {
    if (inputBusy.value) return
    inputBusy.value = true
    inputError.value = ''
    try {
      permissionStream = await media.getUserMedia({ audio: true })
      if (!disposed && document.visibilityState === 'visible') await refresh()
    } catch {
      inputError.value = '无法读取麦克风。请在网站设置中允许访问，并确认设备已连接。'
    } finally {
      releasePermissionStream()
      inputBusy.value = false
    }
  }

  async function selectInput(event) {
    const id = event.target.value
    event.target.value = inputId.value
    if (inputBusy.value) return
    inputBusy.value = true
    inputError.value = ''
    try {
      await replaceMic(id)
      if (!disposed) {
        inputId.value = id
        remember('microphone', id)
      }
    } catch { inputError.value = '无法使用所选麦克风，请检查设备连接或麦克风权限。' }
    finally { inputBusy.value = false }
  }

  async function selectOutput(event) {
    let id = event.target.value
    event.target.value = outputId.value
    outputBusy.value = true
    outputError.value = ''
    try {
      if (id === ':choose') {
        const device = await media.selectAudioOutput()
        id = device.deviceId === 'default' ? '' : device.deviceId
        await refresh()
      }
      await routeOutput(id)
    } catch (e) {
      outputError.value = e.name === 'NotAllowedError' ? '未获得输出设备授权，可重新选择。' : '无法选择输出设备，请检查设备连接。'
    } finally { outputBusy.value = false }
  }

  watch([getPlayer, voiceSink], () => routeOutput(), { flush: 'post', immediate: true })
  function visibilityChanged() {
    if (document.visibilityState === 'hidden') releasePermissionStream()
    else refresh()
  }
  onMounted(() => {
    refresh()
    document.addEventListener('visibilitychange', visibilityChanged)
    media?.addEventListener('devicechange', refresh)
  })
  onBeforeUnmount(() => {
    disposed = true
    releasePermissionStream()
    document.removeEventListener('visibilitychange', visibilityChanged)
    media?.removeEventListener('devicechange', refresh)
  })
  return { canList, canOutput, canPickOutput, devices, inputs, outputs, inputId, outputId,
    inputBusy, outputBusy, inputError, outputError, refresh, authorize, selectInput, selectOutput, routeOutput }
}
