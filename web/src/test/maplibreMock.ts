// Stand-in for maplibre-gl in tests: `vi.mock('maplibre-gl', () => import('../test/maplibreMock'))`.
import { vi } from 'vitest'

type Handler = (e?: unknown) => void

export const maps: Map[] = []

export const setWorkerUrl = vi.fn()

export class Map {
  readonly options: Record<string, unknown>
  private handlers: { type: string; layer?: string; fn: Handler }[] = []
  readonly setPaintProperty = vi.fn()
  readonly setFeatureState = vi.fn()
  readonly removeFeatureState = vi.fn()
  readonly remove = vi.fn()
  readonly touchZoomRotate = { disableRotation: vi.fn() }
  readonly keyboard = { disableRotation: vi.fn() }
  private readonly canvas = { style: { cursor: '' } }

  constructor(options: Record<string, unknown>) {
    this.options = options
    maps.push(this)
  }

  on(type: string, layerOrFn: string | Handler, fn?: Handler): this {
    if (typeof layerOrFn === 'function') this.handlers.push({ type, fn: layerOrFn })
    else if (fn) this.handlers.push({ type, layer: layerOrFn, fn })
    return this
  }

  getCanvas() {
    return this.canvas
  }

  // fire calls the handlers registered for type (and layer, when given).
  fire(type: string, layer?: string, e?: unknown) {
    for (const h of this.handlers) if (h.type === type && h.layer === layer) h.fn(e)
  }
}
