const stages = {
  queued: '等待处理', probing: '分析中', remuxing: '封装中', transcoding: '转码中',
  verifying: '校验中', waiting_space: '等待空间', retry: '等待重试', failed: '处理失败', ready: '处理完成',
}

export function conversionLabel(task) {
  const title = stages[task?.stage] || '处理中'
  if (!['transcoding', 'remuxing'].includes(task?.stage) || !Number.isFinite(task.progress)) return title
  return title + ' ' + Math.min(99, Math.max(0, Math.floor(task.progress))) + '%'
}
export function remaining(seconds) {
  if (!Number.isFinite(seconds) || seconds <= 0) return ''
  if (seconds < 60) return '约剩 ' + Math.ceil(seconds) + ' 秒'
  const minutes = Math.ceil(seconds / 60)
  if (minutes % 60 === 0) return '约剩 ' + minutes / 60 + ' 小时'
  return '约剩 ' + (minutes >= 60 ? Math.floor(minutes / 60) + ' 小时 ' : '') +
    (minutes % 60 ? minutes % 60 + ' 分钟' : '')
}
export function encoderName(encoder) {
  return ({ copy: '保留视频编码', h264_amf: 'AMD AMF 硬件编码', h264_nvenc: 'NVIDIA NVENC 硬件编码',
    h264_qsv: 'Intel QSV 硬件编码', libx264: 'H.264 软件编码' })[encoder] || encoder
}
