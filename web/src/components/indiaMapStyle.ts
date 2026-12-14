import type { ExpressionSpecification, LngLatBoundsLike, StyleSpecification } from 'maplibre-gl'
import palette from '../lib/bandPalette.json'
import { BAND_COLORS } from '../lib/bands'
import type { Band } from '../lib/bands'

// India's extent, used to fit the map.
export const INDIA: LngLatBoundsLike = [
  [68, 6.5],
  [97.5, 37.2],
]

// State borders in the page background colour, so states read as tiles.
const BORDER = palette.surface.bg

const ATTRIBUTION =
  '<a href="https://github.com/datameet/maps/tree/b3fbbde595310b397a55d718e0958ce249a4fa1f/States">DataMeet India community</a> (<a href="https://creativecommons.org/licenses/by/4.0/">CC BY 4.0</a>)'

// fillColor builds the fill-color expression: each state's band colour, grey
// for anything not listed.
export function fillColor(bands: Record<string, Band>): ExpressionSpecification | string {
  const pairs = Object.entries(bands).flatMap(([state, b]) => [state, BAND_COLORS[b]])
  if (pairs.length === 0) return BAND_COLORS.nodata
  return ['match', ['get', 'name'], ...pairs, BAND_COLORS.nodata] as unknown as ExpressionSpecification
}

function statesURL(): string {
  // Absolute, because MapLibre fetches GeoJSON from a worker.
  return new URL(`${import.meta.env.BASE_URL}india-states.json`, window.location.href).href
}

export function mapStyle(): StyleSpecification {
  return {
    version: 8,
    sources: {
      states: { type: 'geojson', data: statesURL(), promoteId: 'name', attribution: ATTRIBUTION },
    },
    layers: [
      // Transparent, so the frame's grid shows through like a minimap.
      { id: 'background', type: 'background', paint: { 'background-color': 'rgba(0, 0, 0, 0)' } },
      { id: 'states-fill', type: 'fill', source: 'states', paint: { 'fill-color': BAND_COLORS.nodata } },
      {
        id: 'states-line',
        type: 'line',
        source: 'states',
        paint: {
          'line-color': [
            'case',
            ['boolean', ['feature-state', 'selected'], false],
            '#ffffff',
            ['boolean', ['feature-state', 'hover'], false],
            '#e8edf6',
            BORDER,
          ],
          'line-width': [
            'case',
            ['boolean', ['feature-state', 'selected'], false],
            2.5,
            ['boolean', ['feature-state', 'hover'], false],
            2,
            0.6,
          ],
        },
      },
    ],
  }
}
