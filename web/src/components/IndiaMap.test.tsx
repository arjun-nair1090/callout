import { act, render } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { BAND_COLORS } from '../lib/bands'
import { maps } from '../test/maplibreMock'
import IndiaMap from './IndiaMap'
import { fillColor } from './indiaMapStyle'

vi.mock('maplibre-gl', () => import('../test/maplibreMock'))

beforeEach(() => {
  maps.length = 0
})

describe('fillColor', () => {
  it('matches state names to band colours with nodata as the fallback', () => {
    expect(fillColor({ Goa: 'clean', Delhi: 'severe' })).toEqual([
      'match', ['get', 'name'], 'Goa', BAND_COLORS.clean, 'Delhi', BAND_COLORS.severe, BAND_COLORS.nodata,
    ])
  })

  it('is plain nodata grey without any states', () => {
    expect(fillColor({})).toBe(BAND_COLORS.nodata)
  })
})

describe('IndiaMap', () => {
  it('uses only our GeoJSON on an empty style, with rotation and pitch off', () => {
    render(<IndiaMap bands={{}} selected={null} onSelect={() => {}} />)
    const m = maps[0]
    const style = m.options.style as { sources: Record<string, { type: string; data: string }>; glyphs?: string }
    expect(Object.keys(style.sources)).toEqual(['states'])
    expect(style.sources.states.type).toBe('geojson')
    expect(style.sources.states.data).toMatch(/\/india-states\.json$/)
    expect(style.glyphs).toBeUndefined()
    expect(m.options.dragRotate).toBe(false)
    expect(m.options.maxPitch).toBe(0)
    expect(m.touchZoomRotate.disableRotation).toHaveBeenCalled()
    expect(m.keyboard.disableRotation).toHaveBeenCalled()
  })

  it('recolours states when the bands change', () => {
    const { rerender } = render(<IndiaMap bands={{ Goa: 'clean' }} selected={null} onSelect={() => {}} />)
    const m = maps[0]
    act(() => m.fire('load'))
    expect(m.setPaintProperty).toHaveBeenLastCalledWith('states-fill', 'fill-color', fillColor({ Goa: 'clean' }))
    rerender(<IndiaMap bands={{ Goa: 'bad' }} selected={null} onSelect={() => {}} />)
    expect(m.setPaintProperty).toHaveBeenLastCalledWith('states-fill', 'fill-color', fillColor({ Goa: 'bad' }))
  })

  it('removes the map on unmount', () => {
    const { unmount } = render(<IndiaMap bands={{}} selected={null} onSelect={() => {}} />)
    unmount()
    expect(maps[0].remove).toHaveBeenCalled()
  })

  it('reports clicked states', () => {
    const onSelect = vi.fn()
    render(<IndiaMap bands={{}} selected={null} onSelect={onSelect} />)
    act(() => maps[0].fire('click', 'states-fill', { features: [{ properties: { name: 'Kerala' } }] }))
    expect(onSelect).toHaveBeenCalledWith('Kerala')
  })

  it('outlines the hovered state', () => {
    render(<IndiaMap bands={{}} selected={null} onSelect={() => {}} />)
    const m = maps[0]
    act(() => m.fire('mousemove', 'states-fill', { features: [{ id: 'Assam', properties: { name: 'Assam' } }] }))
    expect(m.setFeatureState).toHaveBeenCalledWith({ source: 'states', id: 'Assam' }, { hover: true })
    act(() => m.fire('mouseleave', 'states-fill'))
    expect(m.setFeatureState).toHaveBeenLastCalledWith({ source: 'states', id: 'Assam' }, { hover: false })
  })
})
