import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../lib/api'
import type { TestResult } from '../lib/api'
import ResultPage from './ResultPage'

const mocks = vi.hoisted(() => ({ getTest: vi.fn() }))
vi.mock('../lib/api', async (orig) => ({ ...(await orig<typeof import('../lib/api')>()), getTest: mocks.getTest }))

const base: TestResult = {
  id: 'abc',
  createdAt: '2026-12-14T16:30:00Z',
  connType: 'wifi',
  isp: 'Jio',
  state: 'Maharashtra',
  city: 'Pune',
  country: 'IN',
  onMap: true,
  lossPct: 3.2,
  medianMs: 24,
  p95Ms: 60,
  jitterMs: 7,
  spikes: 4,
  sent: 600,
  received: 581,
  load: {
    downMedianMs: 180,
    upMedianMs: 95,
    downLossPct: 1.5,
    upLossPct: 0,
    bloatMs: 156,
    grade: 'C',
    downMbps: 48.4,
    upMbps: 12.2,
  },
  loadSkip: '',
  peer: { enough: true, tests: 42, lossPct: 0.8, medianMs: 31, jitterMs: 5 },
  verdict: { kind: 'loss', text: 'Your line drops packets. Tell your ISP.' },
}

function renderResult(t: Partial<TestResult> = {}) {
  mocks.getTest.mockResolvedValue({ ...base, ...t })
  return render(
    <MemoryRouter initialEntries={['/r/abc']}>
      <Routes>
        <Route path="/r/:id" element={<ResultPage />} />
        <Route path="/" element={<p>home</p>} />
      </Routes>
    </MemoryRouter>,
  )
}

beforeEach(() => {
  mocks.getTest.mockReset()
})

describe('ResultPage', () => {
  it('renders numbers', async () => {
    renderResult()
    expect(await screen.findByText('3.2%')).toBeInTheDocument()
    expect(screen.getAllByText('24 ms').length).toBeGreaterThan(0)
    expect(screen.getByText('7 ms')).toBeInTheDocument()
    expect(screen.getByText('4')).toBeInTheDocument()
    expect(mocks.getTest.mock.calls[0][0]).toBe('abc')
  })

  it('renders header with ISP, state, connection and IST time', async () => {
    renderResult()
    expect(await screen.findByRole('heading', { level: 1 })).toHaveTextContent(
      /Jio · Maharashtra · Wi-Fi · 14 Dec 2026,? 10:00 pm IST/i,
    )
  })

  it('renders grade and loaded pings', async () => {
    renderResult()
    expect(await screen.findByLabelText('Grade C')).toBeInTheDocument()
    expect(screen.getByText('180 ms')).toBeInTheDocument()
    expect(screen.getByText('95 ms')).toBeInTheDocument()
    expect(screen.getByText(/Loss under load/)).toBeInTheDocument()
  })

  it('renders Mbps as secondary text', async () => {
    renderResult()
    expect(await screen.findByText('~48 Mbps down · ~12 Mbps up')).toBeInTheDocument()
  })

  it('skip reason off links to run again with it', async () => {
    renderResult({ load: null, loadSkip: 'off', connType: 'cable' })
    expect(await screen.findByText(/Busy-line test was off\./)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Run again with it' })).toHaveAttribute('href', '/?conn=cable&load=1')
  })

  it('skip reason busy', async () => {
    renderResult({ load: null, loadSkip: 'busy' })
    expect(
      await screen.findByText("Skipped: the server was running someone else's busy-line test. Try again in a minute."),
    ).toBeInTheDocument()
  })

  it('skip reason budget', async () => {
    renderResult({ load: null, loadSkip: 'budget' })
    expect(
      await screen.findByText('Paused for the rest of this month (free bandwidth budget used up).'),
    ).toBeInTheDocument()
  })

  it('skip reason disabled', async () => {
    renderResult({ load: null, loadSkip: 'disabled' })
    expect(await screen.findByText('Not available right now.')).toBeInTheDocument()
  })

  it('peer comparison', async () => {
    renderResult()
    expect(
      await screen.findByText('Others on Jio in Maharashtra, last 24 h: loss 0.8%, ping 31 ms (42 tests)'),
    ).toBeInTheDocument()
  })

  it('not enough peers', async () => {
    renderResult({ peer: { ...base.peer, enough: false } })
    expect(await screen.findByText('Not enough tests on Jio in Maharashtra yet to compare.')).toBeInTheDocument()
  })

  it('verdict text', async () => {
    renderResult()
    expect(await screen.findByText('Your line drops packets. Tell your ISP.')).toBeInTheDocument()
  })

  it('off-map note', async () => {
    renderResult({ onMap: false })
    expect(await screen.findByText(/We couldn't place this test on the map/)).toBeInTheDocument()
  })

  it('no off-map note when on the map', async () => {
    renderResult()
    await screen.findByText('3.2%')
    expect(screen.queryByText(/couldn't place this test/)).not.toBeInTheDocument()
  })

  it('copy button writes URL', async () => {
    const user = userEvent.setup()
    const write = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue()
    renderResult()
    await user.click(await screen.findByRole('button', { name: 'Copy link to send your ISP' }))
    expect(write).toHaveBeenCalledWith(location.href)
    expect(await screen.findByRole('button', { name: 'Copied' })).toBeInTheDocument()
  })

  it('run another test links home', async () => {
    renderResult()
    expect(await screen.findByRole('link', { name: 'Run another test' })).toHaveAttribute('href', '/')
  })

  it('not found', async () => {
    mocks.getTest.mockRejectedValue(new ApiError(404, 'Test not found'))
    render(
      <MemoryRouter initialEntries={['/r/nope']}>
        <Routes>
          <Route path="/r/:id" element={<ResultPage />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByText("This test doesn't exist.")).toBeInTheDocument()
  })
})
