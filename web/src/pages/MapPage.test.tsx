import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { MapCell } from '../lib/api'
import { BAND_COLORS, METRIC_LEGEND } from '../lib/bands'
import { maps } from '../test/maplibreMock'
import MapPage from './MapPage'

vi.mock('maplibre-gl', () => import('../test/maplibreMock'))

const mocks = vi.hoisted(() => ({ getMap: vi.fn(), getHeatmap: vi.fn() }))
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  getMap: mocks.getMap,
  getHeatmap: mocks.getHeatmap,
}))

function cell(state: string, isp: string, c: Partial<MapCell> = {}): MapCell {
  return {
    state, isp, tests: 30, testers: 12, enough: true, lossPct: 0.2, medianMs: 14,
    jitterMs: 3, loadTests: 10, bloatEnough: true, bloatMs: 45, ...c,
  }
}

const cells: MapCell[] = [
  cell('Maharashtra', '', { lossPct: 0.2 }),
  cell('Maharashtra', 'Jio', { lossPct: 4 }),
  cell('Maharashtra', 'Airtel', { lossPct: 0.1 }),
  cell('Goa', '', { enough: false, lossPct: 0, medianMs: 0, jitterMs: 0, tests: 3 }),
]

function respond(c: MapCell[]) {
  mocks.getMap.mockResolvedValue({ window: '24h', generatedAt: '2026-12-14T10:00:00Z', cells: c })
}

function renderPage() {
  return render(
    <MemoryRouter>
      <MapPage />
    </MemoryRouter>,
  )
}

// lastFill returns the most recent fill-color expression given to the map.
function lastFill(): unknown[] {
  const calls = maps[maps.length - 1].setPaintProperty.mock.calls.filter((c) => c[1] === 'fill-color')
  return calls[calls.length - 1][2] as unknown[]
}

function colourOf(state: string): unknown {
  const expr = lastFill()
  const i = expr.indexOf(state)
  return i < 0 ? BAND_COLORS.nodata : expr[i + 1]
}

beforeEach(() => {
  maps.length = 0
  mocks.getMap.mockReset()
  mocks.getHeatmap.mockReset()
  mocks.getHeatmap.mockResolvedValue({ state: '', rows: [] })
})

describe('MapPage', () => {
  it('shows an empty state when nobody has tested yet', async () => {
    respond([])
    renderPage()
    expect(await screen.findByText(/no tests yet/i)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /run a test/i })).toHaveAttribute('href', '/')
  })

  it('metric toggle changes legend', async () => {
    respond(cells)
    renderPage()
    const legend = screen.getByRole('list', { name: /legend/i })
    expect(within(legend).getByText(METRIC_LEGEND.loss[0])).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Ping' }))
    expect(within(legend).getByText(METRIC_LEGEND.ping[0])).toBeInTheDocument()
    expect(within(legend).queryByText(METRIC_LEGEND.loss[0])).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Ping' })).toHaveAttribute('aria-pressed', 'true')
    await userEvent.click(screen.getByRole('button', { name: 'Lag under load' }))
    expect(within(legend).getByText(METRIC_LEGEND.bloat[3])).toBeInTheDocument()
    expect(within(legend).getByText(/not enough data/i)).toBeInTheDocument()
  })

  it('colours states from the whole-state totals, or from one ISP when picked', async () => {
    respond(cells)
    renderPage()
    await screen.findByRole('option', { name: 'Jio' })
    maps[0].fire('load')
    expect(colourOf('Maharashtra')).toBe(BAND_COLORS.clean)
    expect(colourOf('Goa')).toBe(BAND_COLORS.nodata)

    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'ISP' }), 'Jio')
    expect(colourOf('Maharashtra')).toBe(BAND_COLORS.severe)
  })

  it('refetches when the window or connection type changes', async () => {
    respond(cells)
    renderPage()
    await waitFor(() => expect(mocks.getMap).toHaveBeenCalledWith({ window: '24h', conn: '' }, undefined, undefined, expect.any(AbortSignal)))
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Time window' }), '7d')
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Connection' }), 'mobile')
    await waitFor(() => expect(mocks.getMap).toHaveBeenLastCalledWith({ window: '7d', conn: 'mobile' }, undefined, undefined, expect.any(AbortSignal)))
  })

  it('opens the state panel for a chosen state', async () => {
    respond(cells)
    renderPage()
    await screen.findByRole('option', { name: 'Jio' })
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'State' }), 'Maharashtra')
    expect(screen.getByRole('heading', { name: 'Maharashtra' })).toBeInTheDocument()
    await waitFor(() => expect(mocks.getHeatmap).toHaveBeenCalledWith('Maharashtra', { window: '24h', conn: '' }, undefined, undefined, expect.any(AbortSignal)))
  })

  it('reports a failed load', async () => {
    mocks.getMap.mockRejectedValue(new TypeError('Failed to fetch'))
    renderPage()
    expect(await screen.findByRole('alert')).toHaveTextContent(/couldn't load the map/i)
  })
})
