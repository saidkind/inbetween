// A diagnosis describes observations, never a playback instruction.
export const causes = {
  limit: ['下载限速可能偏低', '可能', '可以提高下载上限，或选择更低的码率。'],
  encoding: ['转码可能跟不上播放', '可能', '可以降低输出分辨率，检查服务器的硬件加速。'],
  busy: ['服务器转码繁忙', '已确认', '稍后再试，或检查其他转码任务。'],
  expired: ['播放会话或分片已过期', '已确认', '请在画质面板重新选择当前档位。'],
  cache: ['转码缓存读写失败', '已确认', '请管理员检查缓存容量和磁盘。'],
  pressure: ['服务器上行可能拥塞', '可能', '多个远端同时缺数据，视频发送量持续接近参考值。可减少并发预载。'],
  network: ['传输可能不稳定', '可能', '检查本机网络和中转线路，或尝试降低码率。'],
  timeout: ['视频分片请求超时', '已确认', '检查本机网络和传输线路，单次超时无法确定是哪一端变慢。'],
  offline: ['连接中断', '已确认', '检查网络或房间服务。重连后会补报此次记录。'],
  append: ['缓冲写入受阻', '可能', '数据已到达，但播放器还不能使用。可检查浏览器资源占用。'],
  quota: ['浏览器缓冲空间不足', '已确认', '可以关闭五分钟缓冲或降低码率。'],
  sequence: ['分片时间或内容校验失败', '已确认', '异常分片已阻止写入。请检查片源和中转缓存。'],
  decode: ['浏览器解码失败', '已确认', '检查浏览器支持的格式，或选择 H.264 转码画质。'],
  frames: ['画面解码或渲染可能吃紧', '可能', '音视频时钟仍在推进。可降低分辨率或关闭占用显卡的程序。'],
  seek: ['拖动后等待时间较长', '已确认', '新位置还没有准备好，检查对应分片是否可用。'],
  switch: ['画质切换等待时间较长', '已确认', '检查新档位的首片耗时和下载速度。'],
  interrupted: ['视频传输中断', '已确认', '查看分片请求和线路变化，检查网络与中转服务。'],
  waiting: ['房间同步等待', '已确认', '同步恢复后继续播放。'],
  unknown: ['原因待确认', '证据不足', '当前采样不足以区分片源、网络和播放器问题。可导出诊断进一步检查。'],
}

export function diagnose(s) {
  if (s.offline) return 'offline'
  if (s.problem && s.problem !== 'network' && causes[s.problem]) return s.problem
  if (s.frameStall && s.ahead >= 1) return 'frames'
  if (s.ahead > .6) return 'unknown'
  if (s.appending && s.append > 900) return 'append'
  if (s.missing && s.encode > 0 && s.encode < 1) return 'encoding'
  if (s.limit && s.wait >= 700 && s.rate > s.limit * 8 && s.pending > 0) return 'limit'
  if (s.pressure && !s.limit && s.pending > 0) return 'pressure'
  if (s.problem === 'network' || s.retries || (s.fallback && s.pending) || (s.pending > 2500 && !s.limit) ||
      (s.pending > 1500 && s.download != null && s.rate && s.download * 8 < s.rate && !s.limit)) return 'network'
  return 'unknown'
}

export function failureCode(error) {
  if (error?.videoFailure === 'cache') return 'cache'
  if (/浏览器无法解码|影片解码失败/.test(error?.message)) return 'decode'
  if (error?.name === 'NetworkError') return 'network'
  if (error?.status === 429) return 'busy'
  if (error?.status === 410) return 'expired'
  if (error?.name === 'QuotaExceededError') return 'quota'
  if (error?.name === 'TimeoutError' || error?.name === 'AbortError' || error?.status === 408 || error?.status === 504) return 'timeout'
  if (/分片来源|时间轴不连续|乱序|分片长度|分片超过预期|原片索引范围|oversized movie range|MP4 fragment sequence|incorrect movie range|incomplete movie range/.test(error?.message)) return 'sequence'
  return ''
}

// Per playback source. A switch candidate must never supply evidence for
// the active stream, and failed lookahead requests are irrelevant to a
// healthy fragment playing minutes earlier.
export function createPartTrace(now = () => performance.now()) {
  const parts = new Map()
  let recent = 0, produced = 0, missing = false, held = false, reused = false
  function begin(part) {
    const seq = part.seq
    if (!seq) return
    const old = parts.get(seq)
    // A 300s queue can hold over 600 half-second fragments. Keep the
    // current segment and recent history while the lookahead fills.
    if (parts.size >= 2048 && !old) parts.delete(parts.keys().next().value)
    const row = { seq, start: part.start, end: part.end, size: part.size, offset: part.offset,
      request: now(), retries: old && old.received == null ? old.retries + 1 : 0 }
    parts.set(seq, row)
    return {
      first(headers) {
        row.first = now()
        if (headers?.has?.('X-Video-Encode-Ms')) {
          row.generated = Number(headers.get('X-Video-Encode-Ms'))
          row.ready = Number(headers.get('X-Video-Ready-Ms'))
        }
      },
      finish() { row.received = now() },
      fail(error) { row.problem = failureCode(error) || 'network' },
    }
  }
  function append(seq, step, error) {
    const row = parts.get(seq)
    if (!row) return
    if (step === 'start') row.appending = now()
    if (step === 'end') { row.appended = now(); row.problem = '' }
    if (step === 'error') row.problem = failureCode(error) || 'append'
  }
  function manifest(m) {
    recent = m.recentSpeed || 0
    produced = m.produced ?? 0
    missing = !m.finished && !m.segments.length
    held = !!m.held
    reused = !!m.reused
  }
  function snapshot(at) {
    const t = now()
    let current
    const near = []
    for (const p of parts.values()) {
      if (p.start > at + .12 || p.end < at - .04) continue
      if (!current || p.start > current.start) current = p
    }
    if (current) {
      for (let i = current.seq; i > current.seq - 3; i--) {
        const p = parts.get(i)
        if (p?.end > p?.start) near.push(p)
      }
    }
    const p = current
    const seconds = near.reduce((s, item) => s + item.end - item.start, 0)
    const rate = seconds ? Math.round(near.reduce((s, item) => s + item.size, 0) * 8 / seconds) : 0
    return {
      rate, reused, held, offset: p?.offset, bytes: p?.size, request: p ? Math.round(t - p.request) : -1,
      encode: Math.round(recent * 100) / 100, missing: missing && !held && produced <= at + .4,
      seq: p?.seq || 0, pending: p && p.received == null ? Math.max(1, Math.round(t - p.request)) : 0,
      retries: p?.retries || 0, problem: p?.problem, appending: p?.appending != null && p.appended == null,
      first: p?.first != null ? Math.round(p.first - p.request) : -1,
      received: p?.received != null ? Math.round(p.received - p.request) : -1,
      append: p?.appending != null ? Math.round((p.appended ?? t) - p.appending) : -1,
      generated: p?.generated ?? -1, ready: p?.ready ?? -1,
    }
  }
  return { begin, append, manifest, snapshot }
}

// This state machine observes the player. It has no reference to the
// HTMLMediaElement, SourceBuffer, seek handlers or control channel.
export function createStallDetector() {
  let last, started = false, stoppedAt, resumedAt, active = false
  return function observe(s) {
    const previous = last
    last = s
    const dt = s.at - (previous?.at ?? s.at)
    const delta = s.position - (previous?.position ?? s.position)
    const jump = delta < -.06 || delta > dt / 1000 * 2 + .45
    const excluded = !s.expected || s.action || s.ended || s.hidden || s.sync || s.paused || jump
    if (excluded || !previous || dt > 2500) {
      const finish = active
      stoppedAt = resumedAt = undefined
      active = started = false
      return finish ? { end: s.at, interrupted: true, synced: !!s.sync } : null
    }
    if (delta > .005 && !s.frameStall) {
      started = true
      if (active) {
        resumedAt ??= previous.at
        if (s.at - resumedAt >= 1000) {
          active = false
          const end = resumedAt
          stoppedAt = resumedAt = undefined
          return { end }
        }
      } else stoppedAt = undefined
    } else if (started) {
      resumedAt = undefined
      stoppedAt ??= previous.at
      if (!active && s.at - stoppedAt >= 1000) {
        active = true
        return { start: stoppedAt }
      }
    }
    return null
  }
}
