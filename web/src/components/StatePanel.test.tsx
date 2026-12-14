import { render, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { MapCell } from '../lib/api'
import StatePanel from './StatePanel'

const mocks = vi.hoisted(() => ({ getHeatmap: vi.fn() }))
vi.mock('../lib/api', async (orig) => ({ ...(await orig<typeof import('../lib/api')>()), getHeatmap: mocks.getHeatmap }))

function cell(isp: string, c: Partial<MapCell> = {}): MapCell {
  return {
    state: 'Maharashtra', isp, tests: 30, testers: 12, enough: true, lossPct: 0.4, medianMs: 14,
    jitterMs: 3, loadTests: 10, bloatEnough: true, bloatMs: 45, ...c,
  }
}

const cells: MapCell[] = [
  cell('', { tests: 52 }),
  cell('Jio', { bloatEnough: false, bloatMs: 0, loadTests: 2 }),
  cell('Airtel', { enough: false, lossPct: 0, medianMs: 0, jitterMs: 0, tests: 4, bloatEnough: false, bloatMs: 0 }),
]

beforeEach(() => {
  mocks.getHeatmap.mockReset()
  mocks.getHeatmap.mockResolvedValue({ state: 'Maharashtra', rows: [] })
})

function cellsOf(isp: string) {
  return within(screen.getByRole('row', { name: new RegExp(`^${isp}`) })).getAllByRole('cell')
}

describe('StatePanel', () => {
  it('lists each ISP with tests, loss, ping, jitter and lag under load', async () => {
    render(<StatePanel state="Maharashtra" cells={cells} metric="loss" window="24h" conn="" onClose={() => {}} />)
    expect(screen.getByRole('heading', { name: 'Maharashtra' })).toBeInTheDocument()
    expect(cellsOf('Jio').map((c) => c.textContent)).toEqual(['30', '0.4%', '14 ms', '3 ms', expect.stringContaining('–')])
    await waitFor(() => expect(mocks.getHeatmap).toHaveBeenCalled())
  })

  it('greys thin rows per metric', async () => {
    render(<StatePanel state="Maharashtra" cells={cells} metric="loss" window="24h" conn="" onClose={() => {}} />)
    const [jioTests, jioLoss, jioPing, jioJitter, jioBloat] = cellsOf('Jio')
    for (const c of [jioTests, jioLoss, jioPing, jioJitter]) expect(c).not.toHaveClass('is-thin')
    expect(jioBloat).toHaveClass('is-thin')
    expect(jioBloat).toHaveTextContent(/not enough data/i)

    const [airTests, ...airMetrics] = cellsOf('Airtel')
    expect(airTests).toHaveTextContent('4')
    for (const c of airMetrics) expect(c).toHaveClass('is-thin')
    await waitFor(() => expect(mocks.getHeatmap).toHaveBeenCalled())
  })

  it('loads the hourly heatmap for the state and filters', async () => {
    mocks.getHeatmap.mockResolvedValue({
      state: 'Maharashtra',
      rows: [{ isp: 'Jio', hour: 21, tests: 9, enough: true, lossPct: 2, medianMs: 20, loadTests: 0, bloatEnough: false, bloatMs: 0 }],
    })
    render(<StatePanel state="Maharashtra" cells={cells} metric="loss" window="7d" conn="mobile" onClose={() => {}} />)
    expect(mocks.getHeatmap).toHaveBeenCalledWith('Maharashtra', { window: '7d', conn: 'mobile' }, undefined, undefined, expect.any(AbortSignal))
    const heat = await screen.findByRole('table', { name: /by hour/i })
    expect(within(heat).getAllByRole('row', { name: /^Jio/ })).toHaveLength(1)
  })

  it('ignores a heatmap that arrives after the state changed', async () => {
    let resolveFirst: (v: unknown) => void = () => {}
    mocks.getHeatmap.mockReturnValueOnce(new Promise((r) => (resolveFirst = r)))
    mocks.getHeatmap.mockReturnValueOnce(new Promise(() => {}))
    const { rerender } = render(<StatePanel state="Maharashtra" cells={cells} metric="loss" window="24h" conn="" onClose={() => {}} />)
    rerender(<StatePanel state="Maharashtra" cells={cells} metric="loss" window="7d" conn="" onClose={() => {}} />)
    resolveFirst({ state: 'Maharashtra', rows: [{ isp: 'Jio', hour: 1, tests: 9, enough: true, lossPct: 2, medianMs: 20, loadTests: 0, bloatEnough: false, bloatMs: 0 }] })
    await new Promise((r) => setTimeout(r, 0))
    expect(screen.queryByRole('table', { name: /by hour/i })).not.toBeInTheDocument()
    expect(screen.getByText(/loading/i)).toBeInTheDocument()
  })

  it('marks the ISP table busy while new filters load', async () => {
    render(<StatePanel state="Maharashtra" cells={cells} metric="loss" window="24h" conn="" pending onClose={() => {}} />)
    expect(screen.getByRole('table', { name: /isps in maharashtra/i })).toHaveAttribute('aria-busy', 'true')
    await waitFor(() => expect(mocks.getHeatmap).toHaveBeenCalled())
  })

  it('says when a state has no tests', async () => {
    render(<StatePanel state="Goa" cells={[]} metric="loss" window="24h" conn="" onClose={() => {}} />)
    expect(screen.getByText(/no tests from goa/i)).toBeInTheDocument()
    await waitFor(() => expect(mocks.getHeatmap).toHaveBeenCalled())
  })
  it('bands the loss, ping and lag-under-load values', async () => {
    const act = cell('ACT', { lossPct: 1.5, medianMs: 14, bloatMs: 45 })
    render(<StatePanel state="Maharashtra" cells={[cell(''), act]} metric="loss" window="24h" conn="" onClose={() => {}} />)
    const [, loss, ping, jitter, bloat] = cellsOf('ACT')
    expect(loss).toHaveAttribute('data-band', 'bad')
    expect(ping).toHaveAttribute('data-band', 'clean')
    expect(jitter).not.toHaveAttribute('data-band')
    expect(bloat).toHaveAttribute('data-band', 'minor')
    expect(loss).toHaveAttribute('title', 'Bad')
    await waitFor(() => expect(mocks.getHeatmap).toHaveBeenCalled())
  })
})
