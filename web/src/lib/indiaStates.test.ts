// @vitest-environment node
import { describe, expect, it } from 'vitest'
import geo from '../../public/india-states.json'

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

describe('india-states.json', () => {
  it('has the 36 canonical names, each once', () => {
    const names = geo.features.map((f) => f.properties.name)
    expect(names).toHaveLength(36)
    expect([...names].sort()).toEqual([...CANONICAL].sort())
  })

  it('has polygon geometry for every state', () => {
    for (const f of geo.features) expect(['Polygon', 'MultiPolygon']).toContain(f.geometry.type)
  })
})
