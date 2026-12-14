// @vitest-environment node
import { describe, expect, it } from 'vitest'
import geo from '../../public/india-states.json'
import { STATES } from './states'

// Copy of server/internal/geo/states.go.
const CANONICAL = [
  'Andhra Pradesh', 'Arunachal Pradesh', 'Assam', 'Bihar', 'Chhattisgarh', 'Goa', 'Gujarat',
  'Haryana', 'Himachal Pradesh', 'Jharkhand', 'Karnataka', 'Kerala', 'Madhya Pradesh',
  'Maharashtra', 'Manipur', 'Meghalaya', 'Mizoram', 'Nagaland', 'Odisha', 'Punjab',
  'Rajasthan', 'Sikkim', 'Tamil Nadu', 'Telangana', 'Tripura', 'Uttar Pradesh', 'Uttarakhand',
  'West Bengal', 'Andaman and Nicobar Islands', 'Chandigarh',
  'Dadra and Nagar Haveli and Daman and Diu', 'Delhi', 'Jammu and Kashmir', 'Ladakh',
  'Lakshadweep', 'Puducherry',
]

type Geometry = { type: string; coordinates: unknown }

function bbox(g: Geometry) {
  const polys = (g.type === 'Polygon' ? [g.coordinates] : g.coordinates) as number[][][][]
  const pts = polys.flat(2)
  const lons = pts.map((p) => p[0])
  const lats = pts.map((p) => p[1])
  return { minLon: Math.min(...lons), maxLon: Math.max(...lons), minLat: Math.min(...lats), maxLat: Math.max(...lats) }
}

function extentOf(name: string) {
  const f = geo.features.find((x) => x.properties.name === name)
  if (!f) throw new Error(`${name} missing`)
  return bbox(f.geometry as Geometry)
}

describe('india-states.json', () => {
  it('has the 36 canonical names, each once', () => {
    const names = geo.features.map((f) => f.properties.name)
    expect(names).toHaveLength(36)
    expect([...names].sort()).toEqual([...CANONICAL].sort())
  })

  it('matches the web app state list', () => {
    expect([...STATES].sort()).toEqual([...CANONICAL].sort())
  })

  it('keeps all of Lakshadweep, not only Minicoy', () => {
    expect(extentOf('Lakshadweep').maxLat).toBeGreaterThanOrEqual(11.5)
  })

  it("keeps Puducherry's Mahe and Yanam enclaves", () => {
    const b = extentOf('Puducherry')
    expect(b.minLon).toBeLessThanOrEqual(75.55)
    expect(b.maxLon).toBeGreaterThanOrEqual(82.3)
  })

  it('has polygon geometry for every state', () => {
    for (const f of geo.features) expect(['Polygon', 'MultiPolygon']).toContain(f.geometry.type)
  })
})
