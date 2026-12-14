import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import RttChart from './RttChart'

describe('RttChart', () => {
  it('draws one line per phase run, coloured by phase', () => {
    const { container } = render(
      <RttChart
        total={1000}
        points={[
          { rtt: 20, phase: 'idle' },
          { rtt: 21, phase: 'idle' },
          { rtt: 80, phase: 'download' },
          { rtt: 90, phase: 'download' },
          { rtt: 60, phase: 'upload' },
        ]}
      />,
    )
    expect(screen.getByRole('img', { name: /ping over time/i })).toBeInTheDocument()
    const lines = [...container.querySelectorAll('polyline')]
    expect(lines.map((l) => l.getAttribute('data-phase'))).toEqual(['idle', 'download', 'upload'])
  })

  it('renders an empty chart without points', () => {
    const { container } = render(<RttChart points={[]} total={0} />)
    expect(container.querySelectorAll('polyline')).toHaveLength(0)
  })
  it('labels the planned phase regions', () => {
    const plan = [
      { phase: 'idle' as const, probes: 600 },
      { phase: 'download' as const, probes: 200 },
      { phase: 'upload' as const, probes: 200 },
    ]
    const { container } = render(<RttChart points={[]} total={1000} plan={plan} />)
    const labels = [...container.querySelectorAll('.rtt-region-label')].map((t) => t.textContent)
    expect(labels).toEqual(['Idle', 'Download', 'Upload'])
  })
})
