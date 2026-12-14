// Builds public/og.png, the 1200×630 Open Graph image shown when a Callout
// link is shared. It authors an SVG (text turned into outlines from the
// self-hosted Chakra Petch files, India drawn from public/india-states.json)
// and renders it with resvg, so the output doesn't depend on system fonts.
//
//   node scripts/build-og.mjs
import { readFile, writeFile } from 'node:fs/promises'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { Resvg } from '@resvg/resvg-js'
import opentype from 'opentype.js'

const require = createRequire(import.meta.url)
const W = 1200
const H = 630

// Band and surface colours come from the same file as the site's.
const palette = JSON.parse(await readFile(new URL('../src/lib/bandPalette.json', import.meta.url), 'utf8'))

const C = {
  bg: palette.surface.bg,
  grid: 'rgba(132, 160, 210, 0.07)',
  panel: '#172540',
  line: '#3f5682',
  text: '#e8edf6',
  muted: '#8f9cb6',
  accent: '#ff4d9d',
  ink: '#0b1322',
}

// One grade from each band: clean, minor, bad, severe.
const BANDS = [
  ['A+', palette.fill.clean],
  ['B', palette.fill.minor],
  ['C', palette.fill.bad],
  ['F', palette.fill.severe],
]

async function font(weight) {
  const file = require.resolve(`@fontsource/chakra-petch/files/chakra-petch-latin-${weight}-normal.woff`)
  const buf = await readFile(file)
  return opentype.parse(buf.buffer.slice(buf.byteOffset, buf.byteOffset + buf.byteLength))
}

// wrap breaks text into lines no wider than max at the given size.
function wrap(f, text, size, max) {
  const lines = []
  let line = ''
  for (const word of text.split(' ')) {
    const next = line ? `${line} ${word}` : word
    if (line && f.getAdvanceWidth(next, size) > max) {
      lines.push(line)
      line = word
    } else {
      line = next
    }
  }
  lines.push(line)
  return lines
}

// pathData serialises outline commands. opentype.js 2.0's own toPathData
// prints NaN for some coordinates, so it isn't used.
function pathData(commands) {
  const n = (v) => {
    if (!Number.isFinite(v)) throw new Error(`bad outline coordinate ${v}`)
    return Number(v.toFixed(2))
  }
  return commands
    .map((c) => {
      if (c.type === 'Z') return 'Z'
      if (c.type === 'Q') return `Q${n(c.x1)} ${n(c.y1)} ${n(c.x)} ${n(c.y)}`
      if (c.type === 'C') return `C${n(c.x1)} ${n(c.y1)} ${n(c.x2)} ${n(c.y2)} ${n(c.x)} ${n(c.y)}`
      return `${c.type}${n(c.x)} ${n(c.y)}`
    })
    .join('')
}

function textPath(f, text, x, y, size, fill) {
  return `<path fill="${fill}" d="${pathData(f.getPath(text, x, y, size).commands)}"/>`
}

// India, fitted into a box with a simple equirectangular projection.
function indiaPaths(geo, box) {
  const lon0 = 68
  const lat1 = 37.2
  const kx = Math.cos((22 * Math.PI) / 180)
  const k = Math.min(box.w / ((97.5 - lon0) * kx), box.h / (lat1 - 6.5))
  const pt = ([lon, lat]) => [box.x + (lon - lon0) * kx * k, box.y + (lat1 - lat) * k]
  const ring = (r) => 'M' + r.map((c) => pt(c).map((v) => v.toFixed(1)).join(',')).join('L') + 'Z'
  const paths = geo.features.map((feat) => {
    const g = feat.geometry
    const polys = g.type === 'Polygon' ? [g.coordinates] : g.coordinates
    const d = polys.flatMap((poly) => poly.map(ring)).join('')
    return `<path d="${d}" fill-rule="evenodd"/>`
  })
  return { paths: paths.join(''), pt }
}

function chamfer(x, y, s, cut) {
  return `M${x + cut},${y}H${x + s}V${y + s - cut}L${x + s - cut},${y + s}H${x}V${y + cut}Z`
}

async function main() {
  const [regular, bold] = await Promise.all([font(400), font(700)])
  const geo = JSON.parse(await readFile(new URL('../public/india-states.json', import.meta.url), 'utf8'))

  const out = []
  out.push(`<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">`)
  out.push(`<rect width="${W}" height="${H}" fill="${C.bg}"/>`)

  // Minimap grid.
  const grid = []
  for (let x = 40; x < W; x += 40) grid.push(`M${x},0V${H}`)
  for (let y = 30; y < H; y += 40) grid.push(`M0,${y}H${W}`)
  out.push(`<path d="${grid.join('')}" stroke="${C.grid}" stroke-width="1"/>`)

  // Corner brackets.
  out.push(
    `<path d="M40,72V40H72M1160,558V590H1128" fill="none" stroke="${C.line}" stroke-width="3"/>`,
  )

  // India with a ping marker on Mumbai.
  const { paths, pt } = indiaPaths(geo, { x: 724, y: 48, w: 420, h: 534 })
  out.push(`<g fill="${C.panel}" stroke="${C.bg}" stroke-width="1.2" stroke-linejoin="round">${paths}</g>`)
  const [mx, my] = pt([72.88, 19.08])
  out.push(`<g fill="none" stroke="${C.accent}">`)
  out.push(`<circle cx="${mx}" cy="${my}" r="46" stroke-width="2" opacity="0.25"/>`)
  out.push(`<circle cx="${mx}" cy="${my}" r="28" stroke-width="2" opacity="0.55"/>`)
  out.push(`<path d="M${mx},${my - 15}L${mx + 15},${my}L${mx},${my + 15}L${mx - 15},${my}Z" stroke-width="3"/>`)
  out.push(`</g>`)
  out.push(`<path d="M${mx},${my - 6}L${mx + 6},${my}L${mx},${my + 6}L${mx - 6},${my}Z" fill="${C.accent}"/>`)

  // Wordmark.
  const left = 80
  out.push(
    `<g transform="translate(${left},76)" fill="none" stroke="${C.accent}" stroke-width="3.5">` +
      `<path d="M20 0 40 20 20 40 0 20Z"/></g>` +
      `<path d="M${left + 20},${76 + 11}l9,9-9,9-9-9Z" fill="${C.accent}"/>`,
  )
  out.push(textPath(bold, 'Callout', left + 58, 111, 40, C.text))

  // Headline.
  const size = 50
  const lead = size * 1.1
  const lines = wrap(bold, "How's your connection to Mumbai, where Indian game servers are?", size, 615)
  lines.forEach((l, i) => out.push(textPath(bold, l, left, 210 + i * lead, size, C.text)))

  // Subline.
  const subY = 210 + (lines.length - 1) * lead + 54
  wrap(regular, 'Ping, jitter, packet loss and lag under load, over UDP like a game.', 24, 560).forEach((l, i) =>
    out.push(textPath(regular, l, left, subY + i * 34, 24, C.muted)),
  )

  // The grade scale in band colours.
  BANDS.forEach(([g, colour], i) => {
    const s = 64
    const x = left + i * (s + 14)
    const y = 486
    out.push(`<path d="${chamfer(x, y, s, 9)}" fill="${colour}"/>`)
    const gw = bold.getAdvanceWidth(g, 34)
    out.push(textPath(bold, g, x + (s - gw) / 2, y + 44, 34, C.ink))
  })

  out.push('</svg>')

  const png = new Resvg(out.join(''), { font: { loadSystemFonts: false } }).render().asPng()
  const dest = fileURLToPath(new URL('../public/og.png', import.meta.url))
  await writeFile(dest, png)
  console.log(`wrote ${dest} (${(png.length / 1024).toFixed(0)} KB)`)
}

main().catch((err) => {
  console.error(err)
  process.exit(1)
})
