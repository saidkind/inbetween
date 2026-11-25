// Some SRT authors use ASS numpad alignment at the start of a cue.
export function applySrtAlignment(cue) {
  const tag = /^([ \t]*)\{\\an([1-9])\}/.exec(cue.text)
  if (!tag) return

  const position = Number(tag[2])
  cue.text = tag[1] + cue.text.slice(tag[0].length)
  cue.align = ['left', 'center', 'right'][(position - 1) % 3]
  if (position >= 7) {
    cue.line = 0
  } else if (position >= 4) {
    cue.snapToLines = false
    cue.line = 50
    cue.lineAlign = 'center'
  }
  // The native automatic line already places bottom-row cues above the controls.
}
