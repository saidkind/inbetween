import { mediaProblem, transientRequest } from '../shared/mediaErrors.js'
import { transferRetry } from './transferRetry.js'
import { createPartTrace } from './diagnosis.js'
import { apiFetch } from '../shared/session.js'
import { bufferedRanges, bufferedAhead, longBufferSeconds } from './playbackBuffer.js'
import { transferMeter } from './watchStatus.js'
import { updateBuffer } from './useStreamPlayback.js'

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))
const maxPartBytes = 128 * 1024 * 1024

async function json(url, signal, method, data) {
  const response = await apiFetch(url, {
    signal: AbortSignal.any([signal, AbortSignal.timeout(url.endsWith('/qualities') ? 50000 : 20000)]), method,
    ...(data && { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data) }),
  })
  if (!response.ok) {
    const body = await response.json().catch(() => null)
    // The manifest API uses 503 for a failed encoder. A proxy can also
    // return 503 without an application error while the same run is fine.
    const encoderFailed = url.includes('/manifest') && response.status === 503 && body?.error
    throw Object.assign(new Error(body?.error || '无法读取画质设置。'), {
      status: response.status, detail: body?.error,
      videoFailure: response.headers.get('X-Video-Failure') || (encoderFailed ? 'encoder' : null),
    })
  }
  if (response.status !== 204) return response.json()
}

export function fetchQualities(base, signal) {
  return json(base + '/qualities', signal)
}

// Original ranges use the embedded index. An encoder run has an independent
// initialization segment, numbering and clock. Never combine their bytes.
export function verifyPart(part, header, length) {
  if (length !== part.size || !Number.isSafeInteger(length) || length <= 0) throw new Error('分片长度不正确。')
  if (part.seq === 0) return
  const view = new DataView(header)
  if (view.byteLength < 24 || view.getUint32(4) !== 0x6d6f6f66 || view.getUint32(12) !== 0x6d666864 ||
      view.getUint32(20) !== part.seq) throw new Error('收到重复或乱序分片，已阻止写入。')
}

export function checkNext(previous, part) {
  if (!Number.isSafeInteger(part.seq) || part.seq < 1 || !Number.isFinite(part.start) || !Number.isFinite(part.end) ||
      part.start < 0 || part.end <= part.start || (previous && (part.seq !== previous.seq + 1 ||
      Math.abs(previous.end - part.start) > 0.0001))) throw new Error('视频时间轴不连续，已停止追加。')
}

async function readPart(path, part, run, size, signal, timing) {
  const range = run ? null : 'bytes=' + part.offset + '-' + (part.offset + part.size - 1)
  const controller = new AbortController()
  const reset = () => { clearTimeout(timer); timer = setTimeout(() => controller.abort(), 20000) }
  let timer
  reset()
  try {
    const url = path + (range ? '/source' : part.seq ? '/segments/' + part.seq : '/init')
    const r = await apiFetch(url, { signal: AbortSignal.any([signal, controller.signal]), headers: range ? { Range: range } : {} })
    if (!r.ok) throw Object.assign(new Error('服务器无法提供视频分片。'), {
      status: r.status, videoFailure: r.headers.get('X-Video-Failure'),
    })
    if (range ? r.status !== 206 || r.headers.get('Content-Range') !== range.replace('=', ' ') + '/' + size :
      r.status !== 200 || r.headers.get('X-Playback-Run') !== run || r.headers.get('X-Playback-Seq') !== String(part.seq)) {
      throw new Error('分片来源或范围已改变。')
    }
    const reader = r.body.getReader()
    const chunks = []
    let received = 0
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      reset()
      if (!received) timing?.first(r.headers)
      received += value.byteLength
      if (received > part.size) throw new Error('分片超过预期长度。')
      chunks.push(value)
    }
    if (received < part.size) throw new DOMException('incomplete movie range', 'NetworkError')
    const blob = new Blob(chunks)
    verifyPart(part, await blob.slice(0, 24).arrayBuffer(), received)
    return blob
  } finally {
    clearTimeout(timer)
    controller.abort()
  }
}

function until(target, event, signal, ms = 12000) {
  return new Promise((resolve, reject) => {
    const abort = () => { cleanup(); reject(new Error('画质切换中断，请重试。')) }
    const done = () => { cleanup(); resolve() }
    const timer = setTimeout(abort, ms)
    function cleanup() {
      clearTimeout(timer)
      target.removeEventListener(event, done)
      target.removeEventListener('error', abort)
      signal.removeEventListener('abort', abort)
    }
    signal.addEventListener('abort', abort, { once: true })
    target.addEventListener(event, done)
    target.addEventListener('error', abort)
  })
}

export function qualitySession(video, base, info, request, hooks) {
  const controller = new AbortController()
  const signal = controller.signal
  const trace = createPartTrace()
  const controlled = info.onDemand || request.profile !== 'original'
  let meter = transferMeter()
  let appliedRevision = request.revision
  const queue = []
  let creating, path, run, hardware, init, codecs, index, cursor, manifest = [], finished = false, origin = 0
  let previous, queuedBytes = 0, url, source, buffer, interval, renew, working, active, suspended = false
  let long = hooks.long()
  // At 8 Mbps five minutes is about 286 MiB. Some browsers only accept
  // about half of that in SourceBuffer. Allocate overflow blobs as needed.
  const queueLimit = () => (long ? 256 : 128) * 1024 * 1024
  let quotaRetryAt = 0
  let downloadedTo = request.position
  let initBlob, firstMs, encoder, acceleration, encoderSpeed, bytes = 0, seconds = 0
  const recovery = transferRetry(signal, pump, hooks.recovery)
  let renewing = false
  async function retryDownload(operation) {
    for (let i = 0; ; i++) {
      signal.throwIfAborted()
      try { return await operation() }
      catch (e) {
        if (signal.aborted || (active && transientRequest(e)) || i === 2 || (e.status >= 400 && e.status < 500)) throw e
        await sleep(350 * (i + 1))
      }
    }
  }
  const patch = data => json(path, signal, 'PATCH', data)
  async function release() {
    // Keep the lease until its creation response has arrived. Otherwise
    // a third rapid selection could temporarily exceed two sessions.
    try {
      if (creating) await creating
      if (path) await fetch(path, { method: 'DELETE', keepalive: true, signal: AbortSignal.timeout(4000) })
    } catch { /* Disconnected viewers also have a short server lease. */ }
  }
  function dispose() {
    if (signal.aborted) return
    controller.abort()
    clearInterval(interval)
    clearInterval(renew)
    if (url) URL.revokeObjectURL(url)
    queue.length = 0
    return release()
  }
  function fail(error) {
    if (!signal.aborted) hooks.failed(error)
  }
  function piece(part) {
    return retryDownload(async () => {
      const start = performance.now(), sample = meter
      const timing = trace.begin(part)
      try {
        const blob = await readPart(path, part, run, index?.size, signal, timing)
        timing?.finish()
        sample.add(blob.size, start, performance.now())
        return blob
      } catch (err) {
        if (!signal.aborted) timing?.fail(err)
        throw err
      }
    })
  }
  let live = {}, lastUpdate = -Infinity, checking = false
  function recordStatus(sample) {
    live = { produced: sample.produced, recentSpeed: sample.recentSpeed, held: sample.held,
      reused: sample.reused, finished: sample.finished, failed: sample.failed }
    lastUpdate = performance.now()
  }
  async function updateStatus() {
    if (!active || !controlled || checking || signal.aborted || performance.now() - lastUpdate < 1500) return
    checking = true
    const before = lastUpdate
    try {
      const sample = await json(path + '/status', signal)
      if (!signal.aborted && sample.run === run && before === lastUpdate) recordStatus(sample)
    } catch { /* The manifest and playback retries remain authoritative. */ }
    finally { checking = false }
  }
  async function refresh() {
    const suffix = previous ? '?from=' + (previous.seq + 1) : ''
    const m = await retryDownload(() => json(path + '/manifest' + suffix, signal))
    if (!m?.run || !m.init || !Number.isFinite(m.origin) || m.origin < 0 || !Array.isArray(m.segments) ||
        (m.segments.length && (m.init.seq !== 0 || !m.init.codecs || !m.init.size)) ||
        (previous && (m.run !== run || m.origin !== origin || m.init.codecs !== codecs))) throw new Error('转码来源已失效。')
    run = m.run
    hardware = m.hardware
    encoder = m.encoder
    acceleration = m.acceleration
    firstMs = m.firstMs
    encoderSpeed = m.speed
    trace.manifest(m)
    recordStatus(m)
    origin = m.origin
    manifest = m.segments
    finished = m.finished
    init = m.init
    codecs = init.codecs
  }
  function end() {
    return controlled ? finished && !manifest.length : cursor >= index.segments.length
  }
  async function download() {
    let part
    if (controlled) {
      if (!manifest.length) {
        await refresh()
        if (!manifest.length) return false
      }
      part = manifest[0]
    } else {
      const original = index.segments[cursor]
      if (!Number.isSafeInteger(original.offset) || original.offset < index.initSize || !Number.isSafeInteger(original.size) ||
          original.size < 24 || original.offset + original.size > index.size ||
          (previous && original.offset !== previous.offset + previous.size)) throw new Error('原片索引范围异常。')
      const start = previous?.end ?? origin
      part = { ...original, seq: cursor + 1, start, end: start + original.d }
    }
    checkNext(previous, part)
    if (!Number.isSafeInteger(part.size) || part.size <= 0 || part.size > maxPartBytes) throw new Error('视频分片大小超出缓冲区限制。')
    if (queuedBytes + part.size > queueLimit()) return false
    const blob = await piece(part)
    signal.throwIfAborted()
    bytes += blob.size
    seconds += part.end - part.start
    if (controlled) manifest.shift()
    else cursor++
    previous = part
    downloadedTo = part.end
    queue.push({ part, blob })
    queuedBytes += blob.size
    return true
  }
  async function prepare() {
    // If cancellation races POST, still read the id and release the lease.
    creating = json(base + '/playbacks', AbortSignal.timeout(20000), 'POST', request).then(result => {
      path = base + '/playbacks/' + result.id
    })
    await creating
    signal.throwIfAborted()
    renew = setInterval(async () => {
      if (renewing || globalThis.navigator?.onLine === false) return
      renewing = true
      try {
        await retryDownload(() => patch({ position: active ? video.currentTime : request.position }))
      } catch (err) {
        // A lost heartbeat is not proof the lease expired. A 410 still ends it.
        if (!active || !transientRequest(err)) fail(err)
      } finally { renewing = false }
    }, 15000)
    if (controlled) {
      const deadline = performance.now() + 15000
      do {
        await refresh()
        if (manifest.length) break
        if (finished) throw new Error('当前进度已到片尾。')
        if (performance.now() > deadline) throw new Error('服务器未能及时生成首片，请稍后重试。')
        await sleep(150)
      } while (!signal.aborted)
    } else {
      index = await json(base + '/stream' + (request.audioId ? '?audio=' + request.audioId : ''), signal)
      if (!index.segments?.length || !Number.isSafeInteger(index.size) || !Number.isSafeInteger(index.initSize) ||
          index.initSize <= 0 || index.initSize > index.size) throw new Error('原画分片不可用。')
      codecs = index.codecs
      init = { offset: 0, size: index.initSize, seq: 0 }
      cursor = 0
      while (cursor + 1 < index.segments.length && origin + index.segments[cursor].d < request.position - .25) {
        origin += index.segments[cursor++].d
      }
    }
    if (!codecs || !MediaSource.isTypeSupported('video/mp4; codecs="' + codecs + '"')) {
      throw Object.assign(new Error('浏览器不支持该分片格式。'), { incompatible: true })
    }
    initBlob = await piece(init)
    const deadline = performance.now() + 10000
    const target = hooks.position()
    do {
      if (!await download()) {
        if (queue.length && (!controlled || manifest.length)) break
        await sleep(150)
      }
      if (!end() && performance.now() > deadline && hooks.position() > target + .5) {
        if (downloadedTo >= hooks.position() + 1) break
        throw Object.assign(new Error('下载速度跟不上当前进度，可先暂停本机画面再切换。'), { slow: true })
      }
    } while (!end() && downloadedTo < hooks.position() + (info.onDemand ? 2 : 8) && queuedBytes < queueLimit())
    if (!queue.length || downloadedTo + .1 < hooks.position() || (!end() && downloadedTo < hooks.position() + .25)) throw new Error('当前进度已变化，请重试。')
  }

  function report() {
    if (!active) return
    const queued = queue.length ? [{ start: queue[0].part.start, end: queue.at(-1).part.end }] : []
    hooks.buffer({ buffered: bufferedRanges(video.buffered), queued })
  }
  async function append() {
    const item = queue[0]
    const bytes = await item.blob.arrayBuffer()
    signal.throwIfAborted()
    trace.append(item.part.seq, 'start')
    try {
      await updateBuffer(buffer, () => buffer.appendBuffer(bytes), signal)
    } catch (err) {
      trace.append(item.part.seq, 'error', err)
      throw err
    }
    trace.append(item.part.seq, 'end')
    signal.throwIfAborted()
    queue.shift()
    queuedBytes -= item.blob.size
    report()
  }
  async function pump() {
    if (!active || working || signal.aborted || video.seeking) return
    working = true
    let trimmed = false
    try {
      while (!signal.aborted) {
        const now = video.currentTime
        const ahead = bufferedAhead(bufferedRanges(video.buffered), now, info.duration)
        if (video.seeking) break
        // Keep filling the same five-minute window when the playhead is
        // stationary. Only a handoff to another source suspends prefetch.
        const appendLimit = long ? longBufferSeconds : 75
        if (queue.length && ahead < appendLimit && now >= quotaRetryAt) {
          if (buffer.buffered.length && now - buffer.buffered.start(0) > 65) {
            await updateBuffer(buffer, () => buffer.remove(0, now - 45), signal)
          }
          try {
            await append()
            quotaRetryAt = 0
            continue
          } catch (err) {
            if (err.name !== 'QuotaExceededError') throw err
            if (!trimmed && buffer.buffered.length && now > buffer.buffered.start(0) + 16) {
              trimmed = true
              await updateBuffer(buffer, () => buffer.remove(0, now - 12), signal)
              continue
            }
            // The browser is full. Keep downloading into the bounded queue
            // without retrying the same rejected append on every paused tick.
            quotaRetryAt = now + 1
            report()
          }
        }
        if (end()) {
          if (!queue.length && source.readyState === 'open') source.endOfStream()
          break
        }
        const target = suspended ? 8 : long ? longBufferSeconds : info.onDemand ? 60 : 20
        if (queuedBytes >= queueLimit() || downloadedTo >= now + target) break
        if (recovery.waiting) break
        try {
          const added = await download()
          recovery.reset()
          if (!added) break
        } catch (err) {
          if (recovery.schedule(err)) break
          throw err
        }
        if (now < quotaRetryAt || ahead >= appendLimit) report()
      }
    } catch (err) { fail(err) }
    finally { working = false }
  }
  async function mount(at) {
    signal.throwIfAborted()
    source = new MediaSource()
    url = URL.createObjectURL(source)
    const opened = until(source, 'sourceopen', signal)
    video.src = url
    await opened
    signal.throwIfAborted()
    source.duration = info.duration
    // Establish the default playback start while HAVE_NOTHING still holds.
    // Otherwise Chrome may decode and present the preroll keyframe between
    // two append callbacks, even while the new video is paused and hidden.
    video.currentTime = at
    buffer = source.addSourceBuffer('video/mp4; codecs="' + codecs + '"')
    if (controlled) buffer.timestampOffset = origin
    const bytes = await initBlob.arrayBuffer()
    signal.throwIfAborted()
    await updateBuffer(buffer, () => buffer.appendBuffer(bytes), signal)
    while (queue.length) await append()
    signal.throwIfAborted()
    if (end()) source.endOfStream()
    const ranges = bufferedRanges(video.buffered)
    if (!ranges.some(r => r.start <= at + .12 && r.end >= at - .1)) throw new Error('新分片未覆盖当前画面，请重试。')
    const target = Math.min(at, video.duration)
    if (Math.abs(video.currentTime - target) > .001) video.currentTime = target
    if (video.seeking) await until(video, 'seeked', signal)
    if (video.readyState < 2) await until(video, 'loadeddata', signal)
    signal.throwIfAborted()
    if (info.onDemand && video.videoWidth === 0) throw new Error('浏览器无法解码该视频轨道。')
    if (video.currentTime + .001 < Math.min(at, video.duration)) throw new Error('检测到进度回退，已中止切换。')
    active = true
    video.addEventListener('error', () => fail(new Error(mediaProblem(video.error?.code))), { signal })
    video.addEventListener('seeking', () => {
      quotaRetryAt = 0
      if (!bufferedRanges(video.buffered).some(r => r.start <= video.currentTime && video.currentTime < r.end) &&
          video.currentTime < info.duration - .05) hooks.seek(video.currentTime)
    }, { signal })
    video.addEventListener('timeupdate', report, { signal })
    video.addEventListener('pause', pump, { signal })
    video.addEventListener('seeked', pump, { signal })
    interval = setInterval(pump, 300)
    report()
    pump()
  }
  return { prepare, mount, dispose, updateStatus, retryTransfer: recovery.retry, observe: trace.snapshot, get hardware() { return hardware },
    async limit(limit, revision) {
      await patch({ limit, revision })
      // A request already in flight can contain bytes sent at the old
      // rate. Only show measurements initiated under the new ceiling.
      if (revision > appliedRevision) {
        appliedRevision = revision
        meter = transferMeter()
      }
    },
    setStreaming(value) {
      long = value
      if (long) pump()
    },
    suspend(value) { suspended = value },
    stats: () => ({ ...(performance.now() - lastUpdate < 6000 ? live : {}), firstMs, encoder, acceleration, encoderSpeed, bytes, seconds, bitrate: seconds ? Math.round(bytes * 8 / seconds) : null }),
    speed: () => meter.speed(performance.now()) }
}
