// Builds public/india-states.json: India's 36 states and union territories as
// simplified GeoJSON with `properties.name` set to Callout's canonical names.
//
// Source: DataMeet India community, https://github.com/datameet/maps
// (States/Admin2, updated to the Survey of India depiction with Ladakh and the
// merged Dadra and Nagar Haveli and Daman and Diu). Licence: CC BY 4.0.
//
//   node scripts/build-states.mjs
//
// Exits non-zero unless every canonical name appears exactly once and the file
// is under 400 KB.
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import mapshaper from 'mapshaper'

// Pinned so the output is reproducible.
const DATAMEET_COMMIT = 'b3fbbde595310b397a55d718e0958ce249a4fa1f'
const SOURCE = `https://raw.githubusercontent.com/datameet/maps/${DATAMEET_COMMIT}/States/Admin2`
const PARTS = ['shp', 'shx', 'dbf', 'prj', 'cpg']

const OUT = fileURLToPath(new URL('../public/india-states.json', import.meta.url))
const MAX_BYTES = 400 * 1024

// Must match server/internal/geo/states.go.
const CANONICAL = [
  'Andhra Pradesh', 'Arunachal Pradesh', 'Assam', 'Bihar', 'Chhattisgarh', 'Goa', 'Gujarat',
  'Haryana', 'Himachal Pradesh', 'Jharkhand', 'Karnataka', 'Kerala', 'Madhya Pradesh',
  'Maharashtra', 'Manipur', 'Meghalaya', 'Mizoram', 'Nagaland', 'Odisha', 'Punjab',
  'Rajasthan', 'Sikkim', 'Tamil Nadu', 'Telangana', 'Tripura', 'Uttar Pradesh', 'Uttarakhand',
  'West Bengal', 'Andaman and Nicobar Islands', 'Chandigarh',
  'Dadra and Nagar Haveli and Daman and Diu', 'Delhi', 'Jammu and Kashmir', 'Ladakh',
  'Lakshadweep', 'Puducherry',
]

// DataMeet's ST_NM spellings that differ from ours.
const ALIASES = {
  'Andaman & Nicobar': 'Andaman and Nicobar Islands',
  'Jammu & Kashmir': 'Jammu and Kashmir',
}

async function download(dir) {
  for (const ext of PARTS) {
    const url = `${SOURCE}.${ext}`
    const res = await fetch(url)
    if (!res.ok) throw new Error(`download ${url}: HTTP ${res.status}`)
    await writeFile(path.join(dir, `Admin2.${ext}`), Buffer.from(await res.arrayBuffer()))
  }
}

async function simplify(dir) {
  const shp = path.join(dir, 'Admin2.shp').replaceAll('\\', '/')
  const out = await mapshaper.applyCommands(
    // keep-shapes protects only one ring per feature, so explode first to keep
    // every island and enclave, then dissolve back to one feature per state.
    `-i "${shp}" -explode -simplify 1% keep-shapes -dissolve ST_NM -o states.json format=geojson precision=0.001`,
  )
  return JSON.parse(out['states.json'])
}

// Small, scattered units that simplification has lost before: their extent
// must survive, not just their name.
const EXTENTS = {
  Lakshadweep: (b) => b.maxLat >= 11.5, // northern atolls, not only Minicoy
  Puducherry: (b) => b.minLon <= 75.55 && b.maxLon >= 82.3, // Mahe and Yanam enclaves
}

function bbox(geometry) {
  const b = { minLon: Infinity, minLat: Infinity, maxLon: -Infinity, maxLat: -Infinity }
  const polys = geometry.type === 'Polygon' ? [geometry.coordinates] : geometry.coordinates
  for (const poly of polys) {
    for (const ring of poly) {
      for (const [lon, lat] of ring) {
        b.minLon = Math.min(b.minLon, lon)
        b.maxLon = Math.max(b.maxLon, lon)
        b.minLat = Math.min(b.minLat, lat)
        b.maxLat = Math.max(b.maxLat, lat)
      }
    }
  }
  return b
}

function canonicalise(fc) {
  const problems = []
  const features = fc.features.map((f) => {
    const raw = String(f.properties?.ST_NM ?? '').trim()
    const name = ALIASES[raw] ?? raw
    if (!CANONICAL.includes(name)) problems.push(`unknown state name ${JSON.stringify(raw)}`)
    return { type: 'Feature', properties: { name }, geometry: f.geometry }
  })
  for (const name of CANONICAL) {
    const n = features.filter((f) => f.properties.name === name).length
    if (n !== 1) problems.push(`${name}: ${n} features (want 1)`)
  }
  for (const [name, ok] of Object.entries(EXTENTS)) {
    const f = features.find((x) => x.properties.name === name)
    if (f && !ok(bbox(f.geometry))) problems.push(`${name}: extent ${JSON.stringify(bbox(f.geometry))} lost parts`)
  }
  features.sort((a, b) => a.properties.name.localeCompare(b.properties.name))
  return { features, problems }
}

// One feature per line keeps diffs readable.
function serialise(features) {
  return `{"type":"FeatureCollection","features":[\n${features.map((f) => JSON.stringify(f)).join(',\n')}\n]}\n`
}

async function main() {
  const dir = await mkdtemp(path.join(tmpdir(), 'callout-states-'))
  try {
    await download(dir)
    const { features, problems } = canonicalise(await simplify(dir))
    if (problems.length) {
      throw new Error(`states do not match the canonical list:\n  ${problems.join('\n  ')}`)
    }
    const json = serialise(features)
    const bytes = Buffer.byteLength(json)
    if (bytes >= MAX_BYTES) throw new Error(`output is ${bytes} bytes (limit ${MAX_BYTES})`)
    await writeFile(OUT, json)
    console.log(`${features.length} states, ${Math.round(bytes / 1024)} KB -> ${path.relative(process.cwd(), OUT)}`)
  } finally {
    await rm(dir, { recursive: true, force: true })
  }
}

main().catch((err) => {
  console.error(`build-states: ${err.message}`)
  process.exit(1)
})
