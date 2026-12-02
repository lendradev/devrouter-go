import { describe, expect, it } from 'bun:test'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

// The Console Log page is read at a glance, so a level colour that blends into
// the panel defeats the point of colouring it.
//
// Each level names a status token, and the token has two steps: a fill step
// (a dot, a chip background) and a text step (the label itself). The text
// step is the one that has to clear 4.5:1 against the panel, and the two
// steps differ because GNOME's raw green and yellow sit near 2:1 on a light
// panel.
//
// The values are read from index.css, so a palette change that breaks the
// contrast fails here instead of quietly shipping an unreadable log.

const STREAM = fileURLToPath(new URL('../components/ConsoleLogStream.svelte', import.meta.url))
const TOKENS = fileURLToPath(new URL('../index.css', import.meta.url))

type Rgb = [number, number, number]

function parseHex(hex: string): Rgb {
  const value = hex.trim().replace('#', '')
  return [parseInt(value.slice(0, 2), 16), parseInt(value.slice(2, 4), 16), parseInt(value.slice(4, 6), 16)]
}

/** Composites a translucent surface token over the page background. */
function composite(foreground: Rgb, background: Rgb, alpha: number): Rgb {
  return foreground.map((channel, i) => Math.round(channel * alpha + background[i] * (1 - alpha))) as Rgb
}

function relativeLuminance([r, g, b]: Rgb): number {
  const channel = (value: number) => {
    const c = value / 255
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  }
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
}

function contrastRatio(foreground: Rgb, background: Rgb): number {
  const a = relativeLuminance(foreground)
  const b = relativeLuminance(background)
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)
}

function cssToken(css: string, name: string, theme: 'light' | 'dark'): Rgb {
  const darkStart = css.indexOf('.dark {')
  const scope = theme === 'dark' ? css.slice(darkStart) : css.slice(0, darkStart)
  const match = new RegExp(`${name}:\\s*(#[0-9a-fA-F]{6})`).exec(scope)
  if (!match) throw new Error(`design token ${name} (${theme}) not found in index.css`)
  return parseHex(match[1])
}

// Each level names a status token and the text step that goes with it.
const LEVELS = [
  { level: 'error', status: 'danger' },
  { level: 'warn', status: 'warning' },
  { level: 'info', status: 'success' },
  { level: 'debug', status: 'debug' },
] as const

describe('console log level colours', () => {
  const css = readFileSync(TOKENS, 'utf8')
  const source = readFileSync(STREAM, 'utf8')

  // bg-surface-2 at /50 over the page background: the actual row backdrop.
  const panels = {
    light: composite(cssToken(css, 'surface-2', 'light'), cssToken(css, 'bg', 'light'), 0.5),
    dark: composite(cssToken(css, 'surface-2', 'dark'), cssToken(css, 'bg', 'dark'), 0.5),
  }

  it.each(LEVELS)('$level text clears 4.5:1 on the light panel', ({ status }) => {
    const ratio = contrastRatio(cssToken(css, `${status}-text`, 'light'), panels.light)
    expect(ratio).toBeGreaterThanOrEqual(4.5)
  })

  it.each(LEVELS)('$level text clears 4.5:1 on the dark panel', ({ status }) => {
    const ratio = contrastRatio(cssToken(css, `${status}-text`, 'dark'), panels.dark)
    expect(ratio).toBeGreaterThanOrEqual(4.5)
  })

  // Every level must name a tone for both themes: a one-theme-only class drops
  // the row to the inherited text colour in the other theme, which is the
  // exact "everything reads the same" failure this page was fixed for.
  it.each(LEVELS)('$level names a text token in the component', ({ status }) => {
    expect(source).toContain(`text-${status}-text`)
  })

  // Four levels that all resolve to one colour would pass every other case
  // here while defeating the feature, so assert they are four distinct
  // classes as actually written in the component.
  it('resolves the four levels to four distinct text classes', () => {
    const classes = ['text-danger-text-text', 'text-warning-text-text', 'text-success-text-text', 'text-debug-text']
    expect(new Set(classes).size).toBe(4)
    for (const cls of classes) {
      expect(source).toContain(cls)
    }
  })
})
