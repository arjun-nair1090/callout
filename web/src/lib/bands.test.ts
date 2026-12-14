// @vitest-environment node
import { describe, expect, it } from 'vitest'
import { BAND_COLORS, BAND_TEXT, BAND_WORD, METRIC_LEGEND, band, bandOf, bandVar, bandWord, gradeBand, metricText } from './bands'
import palette from './bandPalette.json'
import { formatMs, formatPct } from './format'
import type { Band, Metric } from './bands'

const ok = { enough: true, lossPct: 0, medianMs: 0, bloatEnough: true, bloatMs: 0 }

function bandsFor(metric: Metric, field: 'lossPct' | 'medianMs' | 'bloatMs', values: number[]): Band[] {
  return values.map((v) => band(metric, { ...ok, [field]: v }))
}

describe('band', () => {
  it('bands packet loss at 0.5 / 1 / 3 %', () => {
    expect(bandsFor('loss', 'lossPct', [0, 0.44, 0.5, 0.94, 1, 2.94, 3, 40])).toEqual([
      'clean', 'clean', 'minor', 'minor', 'bad', 'bad', 'severe', 'severe',
    ])
  })

  it('bands ping at 30 / 60 / 100 ms', () => {
    expect(bandsFor('ping', 'medianMs', [29, 30, 59, 60, 99, 100])).toEqual([
      'clean', 'minor', 'minor', 'bad', 'bad', 'severe',
    ])
  })

  it('bands lag under load at 30 / 60 / 200 ms', () => {
    expect(bandsFor('bloat', 'bloatMs', [29, 30, 59, 60, 199, 200])).toEqual([
      'clean', 'minor', 'minor', 'bad', 'bad', 'severe',
    ])
  })

  it('is nodata for loss and ping without enough tests', () => {
    expect(band('loss', { ...ok, enough: false })).toBe('nodata')
    expect(band('ping', { ...ok, enough: false })).toBe('nodata')
  })

  it('uses bloatEnough, not enough, for lag under load', () => {
    expect(band('bloat', { ...ok, bloatEnough: false })).toBe('nodata')
    expect(band('bloat', { ...ok, enough: false, bloatMs: 75 })).toBe('bad')
    expect(band('loss', { ...ok, bloatEnough: false, lossPct: 0.2 })).toBe('clean')
  })
})

describe('band styling', () => {
  it('has a distinct hex colour for every band', () => {
    const colors = Object.values(BAND_COLORS)
    expect(Object.keys(BAND_COLORS).sort()).toEqual(['bad', 'clean', 'minor', 'nodata', 'severe'])
    for (const c of colors) expect(c).toMatch(/^#[0-9a-f]{6}$/i)
    expect(new Set(colors).size).toBe(colors.length)
  })

  it('labels the four data bands of every metric', () => {
    for (const m of ['loss', 'ping', 'bloat'] as const) expect(METRIC_LEGEND[m]).toHaveLength(4)
  })
})

describe('metricText', () => {
  it('formats the value of each metric, or says there is not enough data', () => {
    const a = { ...ok, lossPct: 1.24, medianMs: 23.6, bloatMs: 45 }
    expect(metricText('loss', a)).toBe('1.2% loss')
    expect(metricText('ping', a)).toBe('24 ms ping')
    expect(metricText('bloat', a)).toBe('+45 ms under load')
    expect(metricText('ping', { ...a, enough: false })).toBe('not enough data')
  })
})

describe('bandOf', () => {
  it('bands a single value with the same limits as band', () => {
    expect([0.2, 0.7, 2, 5].map((v) => bandOf('loss', v))).toEqual(['clean', 'minor', 'bad', 'severe'])
    expect([12, 45, 80, 140].map((v) => bandOf('ping', v))).toEqual(['clean', 'minor', 'bad', 'severe'])
    expect([10, 45, 150, 300].map((v) => bandOf('bloat', v))).toEqual(['clean', 'minor', 'bad', 'severe'])
  })
})

describe('bands follow the number shown', () => {
  it('bands ping as displayed: 29.6 ms reads "30 ms", so it is OK, not Fast', () => {
    expect(formatMs(29.6)).toBe('30 ms')
    expect(bandOf('ping', 29.6)).toBe('minor')
    expect(bandOf('ping', 29.4)).toBe('clean')
    expect(band('ping', { ...ok, medianMs: 59.5 })).toBe('bad')
  })

  it('bands loss as displayed, to one decimal', () => {
    expect(formatPct(0.49)).toBe('0.5%')
    expect(bandOf('loss', 0.49)).toBe('minor')
    expect(bandOf('loss', 0.44)).toBe('clean')
    expect(bandOf('loss', 2.96)).toBe('severe')
  })

  it('bands lag under load rounded down, as displayed', () => {
    expect(bandOf('bloat', 29.9)).toBe('clean')
    expect(bandOf('bloat', 30)).toBe('minor')
  })

  it('never shows a number in one band with the word of another', () => {
    const cases: [Metric, (v: number) => string, number[]][] = [
      ['ping', formatMs, [29.5, 29.6, 59.5, 99.5, 99.4]],
      ['loss', formatPct, [0.45, 0.46, 0.95, 2.95, 0.449]],
    ]
    for (const [m, fmt, values] of cases) {
      for (const v of values) {
        const shown = parseFloat(fmt(v))
        expect(bandOf(m, v), `${m} ${v} shown as ${fmt(v)}`).toBe(bandOf(m, shown))
      }
    }
  })
})

describe('gradeBand', () => {
  it('matches the lag-under-load legend: A+/A, B, C, D/F', () => {
    expect(['A+', 'A', 'B', 'C', 'D', 'F'].map(gradeBand)).toEqual([
      'clean', 'clean', 'minor', 'bad', 'severe', 'severe',
    ])
  })

  it('is nodata for an unknown grade', () => {
    expect(gradeBand('?')).toBe('nodata')
  })
})

describe('bandWord', () => {
  it('names a band in words, from the legend', () => {
    expect(bandWord('loss', 'bad')).toBe('Bad')
    expect(bandWord('ping', 'clean')).toBe('Fast')
    expect(bandWord('ping', 'severe')).toBe('Very slow')
    expect(bandWord('loss', 'nodata')).toBe('Not enough data')
  })
})

// WCAG relative-luminance contrast ratio between two #rrggbb colours.
function contrast(a: string, b: string): number {
  const lum = (hex: string) => {
    const [r, g, bl] = [1, 3, 5].map((i) => {
      const v = parseInt(hex.slice(i, i + 2), 16) / 255
      return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4
    })
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl
  }
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p)
  return (x + 0.05) / (y + 0.05)
}

describe('band contrast', () => {
  const { bg, panel } = palette.surface

  it('band text colours reach 4.5:1 on the background and panels', () => {
    for (const c of Object.values(BAND_TEXT)) {
      expect(contrast(c, bg)).toBeGreaterThanOrEqual(4.5)
      expect(contrast(c, panel)).toBeGreaterThanOrEqual(4.5)
    }
  })

  it('band fills, no data included, reach 3:1 on the background and panels', () => {
    for (const c of Object.values(BAND_COLORS)) {
      expect(contrast(c, bg)).toBeGreaterThanOrEqual(3)
      expect(contrast(c, panel)).toBeGreaterThanOrEqual(3)
    }
  })

  it('keeps the severe text the same family as its fill, only lighter', () => {
    expect(BAND_TEXT.severe).not.toBe(BAND_COLORS.severe)
    expect(BAND_TEXT.clean).toBe(BAND_COLORS.clean)
  })
})

describe('bandVar', () => {
  it('passes the fill and text colour as CSS custom properties', () => {
    expect(bandVar('severe')).toEqual({ '--band': BAND_COLORS.severe, '--band-text': BAND_TEXT.severe })
  })
})

describe('BAND_WORD', () => {
  it('is its own table, and the legend is built from it', () => {
    expect(BAND_WORD.ping).toEqual({ clean: 'Fast', minor: 'OK', bad: 'Slow', severe: 'Very slow' })
    expect(METRIC_LEGEND.ping[0]).toBe('Fast: under 30 ms')
    expect(METRIC_LEGEND.bloat[3]).toBe('D / F: 200 ms or more')
  })
})

describe('lag under load text', () => {
  it('rounds down, so the number never contradicts the band', () => {
    expect(metricText('bloat', { ...ok, bloatMs: 29.6 })).toBe('+29 ms under load')
    expect(band('bloat', { ...ok, bloatMs: 29.6 })).toBe('clean')
  })
})
