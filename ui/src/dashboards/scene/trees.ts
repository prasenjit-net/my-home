// Trees for the scenes' landscapes, as SVG paths.

/** One pine of three tiers, standing on (x, y). */
export function pine(x: number, y: number, h: number, w: number) {
  let d = `M ${x - w * 0.04} ${y} h ${w * 0.08} v ${-h * 0.12} h ${-w * 0.08} Z `
  for (let tier = 0; tier < 3; tier++) {
    const apex = y - h + tier * h * 0.25
    const base = y - h * 0.47 + tier * h * 0.21
    const half = w * (0.24 + 0.16 * tier)
    d += `M ${x} ${apex} L ${x + half} ${base} L ${x - half} ${base} Z `
  }
  return d
}

/** Snow on each tier's shoulders. */
export function pineSnow(x: number, y: number, h: number, w: number) {
  let d = ''
  for (let tier = 0; tier < 3; tier++) {
    const apex = y - h + tier * h * 0.25
    const base = y - h * 0.47 + tier * h * 0.21
    const half = w * (0.24 + 0.16 * tier)
    const t = 0.38
    d += `M ${x} ${apex} L ${x + half * t} ${apex + (base - apex) * t} Q ${x} ${apex + (base - apex) * t * 0.8} ${x - half * t} ${apex + (base - apex) * t} Z `
  }
  return d
}
