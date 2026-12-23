const clamp = (value: number) => Math.max(0, Math.min(255, Math.round(value)))

/** Approximates the colour of white light at a colour temperature. */
export function kelvinToRgb(kelvin: number): [number, number, number] {
  const t = kelvin / 100
  if (t <= 66) {
    const g = 99.4708025861 * Math.log(t) - 161.1195681661
    const b = t <= 19 ? 0 : 138.5177312231 * Math.log(t - 10) - 305.0447927307
    return [255, clamp(g), clamp(b)]
  }
  return [clamp(329.698727446 * Math.pow(t - 60, -0.1332047592)), clamp(288.1221695283 * Math.pow(t - 60, -0.0755148492)), 255]
}
