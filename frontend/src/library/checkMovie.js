// Read the ID and size of an EBML element. An all-ones size is open-ended.
function element(bytes) {
  function width(first) {
    return first ? Math.clz32(first) - 23 : 0
  }
  const idWidth = width(bytes[0])
  if (!idWidth || idWidth > 4) return null
  const sizeWidth = width(bytes[idWidth])
  if (!sizeWidth || bytes.length < idWidth + sizeWidth) return null

  let id = 0
  for (const byte of bytes.subarray(0, idWidth)) id = id * 256 + byte
  const mask = 0xff >> sizeWidth
  let size = bytes[idWidth] & mask
  let open = size === mask
  for (const byte of bytes.subarray(idWidth + 1, idWidth + sizeWidth)) {
    size = size * 256 + byte
    open = open && byte === 0xff
  }
  return { id, size: open ? null : size, header: idWidth + sizeWidth }
}

const incomplete = '电影文件缺少数据，可能仍在下载或复制。请等待完成后，重新选择电影文件。'

export async function checkMovie(file, signal) {
  if (!/\.(mkv|webm)$/i.test(file.name)) return ''
  try {
    // Follow declared element boundaries, skipping payloads (including valid zero padding).
    // Bound local I/O. FFmpeg reads the media streams during the import itself.
    let pos = 0
    let end = file.size
    for (let i = 0; i < 64 && pos < end && !signal?.aborted; i++) {
      const bytes = new Uint8Array(await file.slice(pos, pos + 12).arrayBuffer())
      if (bytes.length && bytes.every(b => b === 0)) return incomplete
      const item = element(bytes)
      if (!item || (pos === 0 && item.id !== 0x1a45dfa3)) return ''
      pos += item.header
      if (item.size !== null && item.size > end - pos) return incomplete
      if (item.id === 0x18538067) {
        // Descend into Segment. For other elements only the next sibling matters.
        if (item.size !== null) end = pos + item.size
      } else {
        if (item.size === null) break
        pos += item.size
      }
    }
    return ''
  } catch {
    return '无法读取所选电影，文件可能已更改。请等待下载或复制完成，再重新选择。'
  }
}
