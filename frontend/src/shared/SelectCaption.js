import { h } from 'vue'

// The browser mirrors the selected option here, including programmatic changes.
export default function SelectCaption() {
  return h('button', { type: 'button' }, [h('selectedcontent')])
}
