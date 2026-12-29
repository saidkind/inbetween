// ASS and legacy SSA are both served as normalized ASS. Keep the original
// times so that calibrating the room's subtitles doesn't rebuild the index.
const defaultFormat = 'Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text'

function eventFields(format) {
  const fields = format.split(',').map(s => s.trim().toLowerCase())
  const start = fields.indexOf('start')
  const end = fields.indexOf('end')
  if (start < 0 || end < 0 || fields.at(-1) !== 'text') return null
  return { start, end, count: fields.length }
}

function seconds(value) {
  const m = /^(\d{1,4}):([0-5]\d):([0-5]\d\.\d{1,3})$/.exec(value.trim())
  return m ? Number(m[1]) * 3600 + Number(m[2]) * 60 + Number(m[3]) : NaN
}

function dialogue(line, fields, wrap) {
  // Only the final field can contain commas (including inside override tags).
  let from = line.indexOf(':') + 1
  let startTime, endTime
  for (let i = 0; i < fields.count - 1; i++) {
    const comma = line.indexOf(',', from)
    if (comma < 0) return
    if (i === fields.start) startTime = seconds(line.slice(from, comma))
    if (i === fields.end) endTime = seconds(line.slice(from, comma))
    from = comma + 1
  }
  if (endTime > startTime) return { startTime, endTime, text: line.slice(from), wrap }
}

export async function buildAssIndex(script, signal) {
  const entries = []
  let section, fields, wrap = 0
  let sorted = true
  // Yield before starting and between batches so that rendering can proceed
  // independently. Do not allocate a second array of all the script lines.
  let index = 0
  while (index < script.length) {
    await new Promise(resolve => setTimeout(resolve, 0))
    if (signal.aborted) return
    const limit = Math.min(script.length, index + 128 * 1024)
    while (index < limit) {
      const newline = script.indexOf('\n', index)
      const line = script.slice(index, newline < 0 ? script.length : newline).trim()
      index = newline < 0 ? script.length : newline + 1
      if (!line || line.startsWith(';')) continue
      if (line.startsWith('[')) {
        section = line.toLowerCase()
        if (section === '[events]') fields = eventFields(defaultFormat)
      } else if (section === '[script info]' && /^wrapstyle\s*:/i.test(line)) {
        wrap = Number(line.slice(line.indexOf(':') + 1))
      } else if (section === '[events]') {
        if (/^format\s*:/i.test(line)) fields = eventFields(line.slice(line.indexOf(':') + 1))
        else if (fields && /^dialogue\s*:/i.test(line)) {
          const entry = dialogue(line, fields, wrap)
          if (!entry) continue
          if (entry.startTime < entries.at(-1)?.startTime) sorted = false
          entries.push(entry)
        }
      }
    }
  }
  if (!sorted) entries.sort((a, b) => a.startTime - b.startTime)
  return entries
}

export function assText({ text, wrap }, finished) {
  let drawing = false
  let result = ''
  let pos = 0
  while (pos < text.length) {
    const open = text.indexOf('{', pos)
    const close = open < 0 ? -1 : text.indexOf('}', open + 1)
    if (!drawing) {
      result += text.slice(pos, close < 0 ? text.length : open)
        .replace(/\\N/g, '\n').replace(/\\h/g, ' ').replace(/\\n/g, wrap === 2 ? '\n' : ' ')
    }
    if (close < 0) break
    const tags = text.slice(open + 1, close)
    // A karaoke line can already contain words that haven't appeared yet.
    if (!finished && /\\k[oft]?\s*\d/i.test(tags)) return ''
    // Process overrides in order. A single event can alternate between
    // vector paths and ordinary text. \pos and \pbo aren't drawing mode.
    for (const tag of tags.matchAll(/\\([pq])\s*(\d+)|\\r/gi)) {
      if (!tag[1]) drawing = false
      else if (tag[1].toLowerCase() === 'p') drawing = Number(tag[2]) > 0
      else wrap = Number(tag[2])
    }
    pos = close + 1
  }
  return result.trim()
}
