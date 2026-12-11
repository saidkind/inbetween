import assert from 'node:assert/strict'
import test from 'node:test'
import { catalogEntry } from './filmTitle.js'

test('same-title releases keep distinct IDs, raw filenames and subtitle formats', () => {
  const web = catalogEntry({ id: 'web', videoName: '1917.2019.1080p.WEB-DL.mkv', subtitleName: '中文.SSA' })
  const disc = catalogEntry({ id: 'disc', videoName: '1917.2019.2160p.BluRay.mp4' })
  assert.equal(web.title, '1917')
  assert.equal(web.year, '2019')
  assert.equal(disc.title, web.title)
  assert.notEqual(disc.id, web.id)
  assert.equal(web.version, '1080p · WEB-DL · MKV')
  assert.equal(disc.version, '2160p · BluRay · MP4')
  assert.equal(web.subtitle, 'SSA')
  assert.equal(web.filename, '1917.2019.1080p.WEB-DL.mkv')
})

test('ordinary filenames retain numeric titles and only expose known metadata', () => {
  const plain = catalogEntry({ id: 'old', videoName: 'Class of 1984.mov' })
  assert.equal(plain.title, 'Class of 1984')
  assert.equal(plain.year, '')
  assert.equal(plain.version, 'MOV')
  assert.equal(plain.subtitle, '暂无')
  const dated = catalogEntry({ videoName: '城市之光 (1931).mkv' })
  assert.equal(dated.title, '城市之光')
  assert.equal(dated.year, '1931')
})

test('conversion state survives the catalog mapping', () => {
  // The library only shows "处理中" when this field reaches the components.
  const converting = catalogEntry({ id: 'a', videoName: 'film.1080p.mkv', status: 'processing' })
  assert.equal(converting.status, 'processing')
  const failed = catalogEntry({ id: 'b', videoName: 'film.1080p.mkv', status: 'failed', error: '文件损坏' })
  assert.equal(failed.status, 'failed')
  assert.equal(failed.error, '文件损坏')
  assert.equal(catalogEntry({ id: 'c', videoName: 'old.mkv' }).status, '')
})

test('catalog lists different versions of the same subtitle filename', () => {
  const entry = catalogEntry({ videoName: 'film.mp4', subtitleTracks: [
    { id: 'a', name: '中文.srt', kind: 'vtt' },
    { id: 'b', name: 'English.ass', kind: 'ass' },
    { id: 'c', name: '中文.srt', kind: 'vtt' },
  ] })
  assert.equal(entry.subtitle, '3 份字幕')
  assert.deepEqual(entry.tracks.map(t => t.label), ['中文.srt', 'English.ass', '中文.srt（版本 2）'])
})
