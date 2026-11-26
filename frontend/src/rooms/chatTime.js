// Chat timestamps: the time alone is enough for today's messages.
export function formatChatTime(iso, now = new Date()) {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return ''
  const clock = String(date.getHours()).padStart(2, '0') + ':' + String(date.getMinutes()).padStart(2, '0')
  if (date.toDateString() === now.toDateString()) return clock
  return date.getMonth() + 1 + '/' + date.getDate() + ' ' + clock
}
