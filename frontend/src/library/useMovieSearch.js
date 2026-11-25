import { computed, ref } from 'vue'
import { catalogEntry } from './filmTitle.js'

const collator = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' })
const normalize = text => text.normalize('NFKC').toLowerCase()

export function useMovieSearch(getMovies) {
  const query = ref('')
  const alphabetical = ref(false)
  const entries = computed(() => getMovies().map(movie => {
    const entry = catalogEntry(movie)
    return { ...entry, subtitleName: movie.subtitleName, searchable: normalize(entry.title + ' ' + entry.filename) }
  }))
  const matches = computed(() => {
    const words = normalize(query.value).trim().split(/\s+/).filter(Boolean)
    return entries.value.filter(entry => words.every(word => entry.searchable.includes(word))).sort((a, b) =>
      (alphabetical.value && collator.compare(a.title, b.title)) || b.added - a.added || a.id.localeCompare(b.id))
  })
  return { query, alphabetical, matches }
}
