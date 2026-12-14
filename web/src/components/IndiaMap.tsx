import { Map as MapLibre, setWorkerUrl } from 'maplibre-gl'
import type { MapLayerMouseEvent } from 'maplibre-gl'
import 'maplibre-gl/dist/maplibre-gl.css'
import workerUrl from 'maplibre-gl/dist/maplibre-gl-worker.mjs?url'
import { useEffect, useLayoutEffect, useRef } from 'react'
import type { Band } from '../lib/bands'
import { INDIA, fillColor, mapStyle } from './indiaMapStyle'

// MapLibre finds its worker next to its own module, which bundling moves;
// point it at the bundled copy instead.
setWorkerUrl(workerUrl)

type Props = {
  bands: Record<string, Band>
  selected: string | null
  onSelect: (state: string) => void
  onHover?: (state: string | null) => void
}

// IndiaMap draws the states coloured by band on an empty MapLibre style: our
// GeoJSON is the only source, with no tiles, glyphs or rotation.
export default function IndiaMap({ bands, selected, onSelect, onHover }: Props) {
  const container = useRef<HTMLDivElement>(null)
  const map = useRef<MapLibre | null>(null)
  const loaded = useRef(false)
  const outlined = useRef<string | null>(null)
  const latest = useRef({ bands, selected, onSelect, onHover })
  useLayoutEffect(() => {
    latest.current = { bands, selected, onSelect, onHover }
  })

  // showSelected moves the selected outline to the current selection.
  function showSelected() {
    const m = map.current
    const next = latest.current.selected
    if (!m || outlined.current === next) return
    if (outlined.current) m.setFeatureState({ source: 'states', id: outlined.current }, { selected: false })
    if (next) m.setFeatureState({ source: 'states', id: next }, { selected: true })
    outlined.current = next
  }

  useEffect(() => {
    if (!container.current) return
    const m = new MapLibre({
      container: container.current,
      style: mapStyle(),
      bounds: INDIA,
      fitBoundsOptions: { padding: 12 },
      maxBounds: [
        [50, -5],
        [115, 45],
      ],
      renderWorldCopies: false,
      dragRotate: false,
      pitchWithRotate: false,
      touchPitch: false,
      maxPitch: 0,
      attributionControl: { compact: true },
    })
    m.touchZoomRotate.disableRotation()
    m.keyboard.disableRotation()
    map.current = m

    let hovered: string | null = null
    const setHover = (id: string | null) => {
      if (hovered) m.setFeatureState({ source: 'states', id: hovered }, { hover: false })
      hovered = id
      if (id) m.setFeatureState({ source: 'states', id }, { hover: true })
      m.getCanvas().style.cursor = id ? 'pointer' : ''
      latest.current.onHover?.(id)
    }

    m.on('load', () => {
      loaded.current = true
      m.setPaintProperty('states-fill', 'fill-color', fillColor(latest.current.bands))
      showSelected()
    })
    m.on('mousemove', 'states-fill', (e: MapLayerMouseEvent) => {
      const id = e.features?.[0]?.id
      const name = typeof id === 'string' ? id : null
      if (name !== hovered) setHover(name)
    })
    m.on('mouseleave', 'states-fill', () => setHover(null))
    m.on('click', 'states-fill', (e: MapLayerMouseEvent) => {
      const name = e.features?.[0]?.properties?.name
      if (typeof name === 'string') latest.current.onSelect(name)
    })

    return () => {
      loaded.current = false
      outlined.current = null
      map.current = null
      m.remove()
    }
  }, [])

  useEffect(() => {
    if (loaded.current) map.current?.setPaintProperty('states-fill', 'fill-color', fillColor(bands))
  }, [bands])

  useEffect(() => {
    if (loaded.current) showSelected()
  }, [selected])

  return <div ref={container} className="india-map" />
}
