import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { HeatmapRow } from '../lib/api'
import { BAND_COLORS } from '../lib/bands'
import HourHeatmap from './HourHeatmap'

function row(isp: string, hour: number, r: Partial<HeatmapRow> = {}): HeatmapRow {
  return {
    isp, hour, tests: 8, enough: true, lossPct: 0.2, medianMs: 20,
    loadTests: 6, bloatEnough: true, bloatMs: 40, ...r,
  }
}

describe('HourHeatmap', () => {
  it('renders 24 columns per ISP', () => {
    render(<HourHeatmap rows={[row('Jio', 21), row('Airtel', 3), row('Jio', 22)]} metric="loss" />)
    for (const isp of ['Airtel', 'Jio']) {
      const tr = screen.getByRole('row', { name: new RegExp(`^${isp}`) })
      expect(within(tr).getAllByRole('cell')).toHaveLength(24)
    }
  })

  it('colours each hour by the active metric and greys hours without enough tests', () => {
    const rows = [row('Jio', 21, { lossPct: 4 }), row('Jio', 9, { enough: false, lossPct: 0, medianMs: 0 })]
    const { rerender } = render(<HourHeatmap rows={rows} metric="loss" />)
    const cells = within(screen.getByRole('row', { name: /^Jio/ })).getAllByRole('cell')
    expect(cells[21]).toHaveStyle({ backgroundColor: BAND_COLORS.severe })
    expect(cells[9]).toHaveStyle({ backgroundColor: BAND_COLORS.nodata })
    expect(cells[0]).toHaveStyle({ backgroundColor: BAND_COLORS.nodata })
    expect(cells[21]).toHaveTextContent('21:00 IST: 4.0% loss')
    expect(cells[9]).toHaveTextContent('09:00 IST: not enough data')
    expect(cells[0]).toHaveTextContent('00:00 IST: no tests')

    rerender(<HourHeatmap rows={rows} metric="ping" />)
    const after = within(screen.getByRole('row', { name: /^Jio/ })).getAllByRole('cell')
    expect(after[21]).toHaveStyle({ backgroundColor: BAND_COLORS.clean })
  })

  it('says so when there are no hourly results', () => {
    render(<HourHeatmap rows={[]} metric="loss" />)
    expect(screen.getByText(/no hourly results/i)).toBeInTheDocument()
  })
})
