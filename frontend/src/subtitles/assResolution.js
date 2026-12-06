// A script without PlayRes is treated by ASS.js as if its coordinate system were
// the video resolution, so a Fontsize of 18 becomes 18 real pixels. Desktop
// players (libass, VSFilter) fall back to the classic 384x288 canvas instead,
// which is what the subtitle author assumed. Adopt the same default so the file
// looks the same here as in a normal player.
export function withScriptResolution(script) {
  if (typeof script !== 'string' || !script.trim()) return script
  if (/^[ \t]*(PlayResX|PlayResY)[ \t]*:/im.test(script)) return script
  const header = /^[ \t]*\[Script Info\][ \t]*$/im
  if (!header.test(script)) return script
  return script.replace(header, match => match + '\nPlayResX: 384\nPlayResY: 288')
}
