// Colours of networks (6.21, D-83, D-97). The server picks the colours; the browser needs only
// the text colour on a colour, for the preview of the colour picker. Same rule as the server
// (internal/server/netview/palette.go): white or dark, whichever has more contrast.

export const TEXT_LIGHT = '#ffffff'
export const TEXT_DARK = '#1b1f27'

const HEX = /^#[0-9a-fA-F]{6}$/

/** isColor accepts #rrggbb. */
export function isColor(s: string): boolean {
  return HEX.test(s)
}

function channel(v: number): number {
  const c = v / 255
  return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
}

/** luminance is the relative luminance of WCAG 2. */
export function luminance(hex: string): number {
  const n = parseInt(hex.slice(1), 16)
  return 0.2126 * channel((n >> 16) & 255) + 0.7152 * channel((n >> 8) & 255) + 0.0722 * channel(n & 255)
}

/** contrast is the contrast ratio of WCAG 2, 1 to 21. */
export function contrast(a: string, b: string): number {
  const [x, y] = [luminance(a), luminance(b)]
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
}

/** textOn picks the text colour with more contrast on a background. */
export function textOn(bg: string): string {
  if (!isColor(bg)) {
    return TEXT_LIGHT
  }
  return contrast(bg, TEXT_LIGHT) >= contrast(bg, TEXT_DARK) ? TEXT_LIGHT : TEXT_DARK
}
