// Keep ordinary filenames intact. Only strip a release suffix that begins with a known format.
export function filmTitle(filename) {
  const stem = filename.replace(/\.[a-z0-9]{2,5}$/i, '')
  const suffix = /[ ._(\[]+(?:2160p|1080[pi]|720p|480p|web[ .-]?(?:dl|rip)|bluray|b[rd]rip|remux|x26[45])(?=$|[ ._()\[\]-])/i.exec(stem)
  return suffix && suffix.index > 0 ? stem.slice(0, suffix.index).replace(/[._]+/g, ' ').trim() || stem : stem
}
