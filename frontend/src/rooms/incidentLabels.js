import { speedLabel } from './watchStatus.js'
import { causes } from './diagnosis.js'

export const wallTime = at => new Date(at).toLocaleTimeString('zh-CN', { hour12: false })
export const reason = event => causes[event.cause] || causes.unknown
export const mbps = bytes => (bytes * 8 / 1e6).toFixed(2) + ' Mbps'
export const eventId = event => (event.id || '') + '-' + event.key
export function incidentTitle(e) {
  if (e.kind === 'manual') return '手动标记'
  if (e.kind === 'failure') return '播放异常'
  if (e.kind === 'offline' && !e.open) return '连接已恢复 · 中断 ' + (e.duration / 1000).toFixed(1) + ' 秒'
  const title = { stall: '播放停顿', offline: '房间重连中', switch: '切换画质', seek: '跳转等待' }[e.kind]
  if (e.open) return title
  return (e.synced ? '转入同步等待' : e.kind === 'stall' ? '卡顿' : title) + ' · ' + (e.duration / 1000).toFixed(1) + ' 秒'
}

export function evidence(e) {
  const s = e.sample
  if (e.cause === 'limit') return '近期码率 ' + mbps(s.rate / 8) + '，下载上限 ' + speedLabel(s.limit)
  if (e.cause === 'encoding') return '近期转码速度 ' + s.encode + '×，所需分片尚未生成'
  if (e.cause === 'frames') return '连续可播 ' + s.ahead + ' 秒，' + (s.dropped ? '近期掉帧 ' + s.dropped + ' 帧' : '画面未及时更新')
  if (e.cause === 'append') return '分片写入已等待 ' + s.append + ' 毫秒'
  if (s.pending > 0) return '连续可播 ' + s.ahead + ' 秒，分片已请求 ' + (s.pending / 1000).toFixed(1) + ' 秒'
  return '连续可播 ' + s.ahead + ' 秒，另有预载 ' + s.queued + ' 秒'
}
