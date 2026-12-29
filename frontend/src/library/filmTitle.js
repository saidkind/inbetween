import { subtitleTracks } from '../subtitles/subtitleTracks.js'

// Keep ordinary filenames intact. Only strip a release suffix that begins with a known format.
export function filmTitle(filename) {
  const stem = filename.replace(/\.[a-z0-9]{2,5}$/i, '')
  const suffix = /[ ._(\[]+(?:2160p|1080[pi]|720p|480p|web[ .-]?(?:dl|rip)|bluray|b[rd]rip|remux|x26[45])(?=$|[ ._()\[\]-])/i.exec(stem)
  return suffix && suffix.index > 0 ? stem.slice(0, suffix.index).replace(/[._]+/g, ' ').trim() || stem : stem
}

const sourceNames = { webdl: 'WEB-DL', webrip: 'WEBRip', bluray: 'BluRay', remux: 'REMUX', bdrip: 'BDRip', brrip: 'BRRip' }

// Catalog metadata describes the uploaded file. Keep the original name for version checks.
export function catalogEntry(movie) {
  const filename = movie.videoName
  const displayName = filmTitle(filename)
  const stem = filename.replace(/\.[a-z\d]{2,5}$/i, '')
  // A bare title such as "Class of 1984" can end in a year-shaped number.
  const dated = displayName === stem
    ? /^(.+?)[._(\[]+((?:18|19|20)\d{2})[)\]]?$/.exec(displayName)
    : /^(.+?)[\s._(\[]+((?:18|19|20)\d{2})[)\]]?$/.exec(displayName)
  const title = dated ? dated[1].trim() : displayName
  const year = dated?.[2] || ''
  const extension = filename.match(/\.([a-z\d]+)$/i)?.[1].toUpperCase()
  const resolution = filename.match(/(?:^|[\s._(\[-])(\d{3,4}[pi])(?=$|[\s._)\]-])/i)?.[1].toLowerCase()
  const source = filename.match(/(?:^|[\s._(\[-])(WEB[. -]?DL|WEBRip|Blu[. -]?Ray|REMUX|BDRip|BRRip|修复版)(?=$|[\s._)\]-])/i)?.[1]
  const version = [resolution, source && (sourceNames[source.toLowerCase().replace(/[. -]/g, '')] || source), extension].filter(Boolean).join(' · ')
  const tracks = subtitleTracks(movie)
  const subtitle = tracks.length > 1 ? tracks.length + ' 份字幕' : movie.subtitleName?.match(/\.([a-z\d]+)$/i)?.[1].toUpperCase() || (movie.subtitleName ? '已配字幕' : '暂无')
  const status = movie.status || ''
  return { id: movie.id, filename, title, year, version, subtitle, tracks, added: Date.parse(movie.createdAt) || 0,
    status, conversion: movie.conversion, duplicateOf: movie.duplicateOf, error: movie.error || '', playable: status !== 'processing' && status !== 'failed' }
}
