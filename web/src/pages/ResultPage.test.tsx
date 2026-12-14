import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useNavigate } from 'react-router-dom'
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

  it('peer comparison names the connection class it compares against', async () => {
    renderResult()
    expect(
      await screen.findByText(
        'Others on Jio broadband in Maharashtra, in the 24 h before this test: loss 0.8%, ping 31 ms (42 tests)',
      ),
    ).toBeInTheDocument()
  })

  it('cable compares against broadband too', async () => {
    renderResult({ connType: 'cable' })
    expect(await screen.findByText(/^Others on Jio broadband in Maharashtra/)).toBeInTheDocument()
  })

  it('mobile data compares against mobile', async () => {
    renderResult({ connType: 'mobile', isp: 'Airtel', peer: { ...base.peer, enough: false } })
    expect(await screen.findByText('Not enough tests on Airtel mobile in Maharashtra yet to compare.')).toBeInTheDocument()
  })

  it('not enough peers', async () => {
    renderResult({ peer: { ...base.peer, enough: false } })
    expect(await screen.findByText('Not enough tests on Jio broadband in Maharashtra yet to compare.')).toBeInTheDocument()
  })

  it('no peer line without a state', async () => {
    renderResult({ state: '', onMap: false, peer: { ...base.peer, enough: false, tests: 0 } })
    await screen.findByText('3.2%')
    expect(screen.queryByText(/Not enough tests/)).not.toBeInTheDocument()
    expect(screen.queryByText(/Others on/)).not.toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/ in {2}/)
  })

  it('no peer line off the map', async () => {
    renderResult({ country: 'US', onMap: false, peer: { ...base.peer, enough: false, tests: 0 } })
    await screen.findByText('3.2%')
    expect(screen.queryByText(/Not enough tests/)).not.toBeInTheDocument()
  })

  it('no peer line for an unknown ISP', async () => {
    renderResult({ isp: 'Unknown ISP', peer: { ...base.peer, enough: false, tests: 0 } })
    await screen.findByText('3.2%')
    expect(screen.queryByText(/Not enough tests/)).not.toBeInTheDocument()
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

  it('copy failure shows a hint, and Copied resets after 2 s', async () => {
    const user = userEvent.setup()
    const write = vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'))
    renderResult()
    await user.click(await screen.findByRole('button', { name: 'Copy link to send your ISP' }))
    expect(await screen.findByText("Couldn't copy. Copy the link from your address bar.")).toBeInTheDocument()
    write.mockResolvedValue()
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      await user.click(screen.getByRole('button', { name: 'Copy link to send your ISP' }))
      expect(screen.getByRole('button', { name: 'Copied' })).toBeInTheDocument()
      await act(async () => {
        await vi.advanceTimersByTimeAsync(2100)
      })
      expect(screen.getByRole('button', { name: 'Copy link to send your ISP' })).toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('shows Loading, not the old result, when the id changes', async () => {
    let go: (to: string) => void = () => {}
    function Nav() {
      const nav = useNavigate()
      go = (to) => void nav(to)
      return null
    }
    mocks.getTest.mockResolvedValueOnce(base)
    render(
      <MemoryRouter initialEntries={['/r/abc']}>
        <Nav />
        <Routes>
          <Route path="/r/:id" element={<ResultPage />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByText('3.2%')).toBeInTheDocument()
    mocks.getTest.mockReturnValueOnce(new Promise(() => {}))
    act(() => go('/r/other'))
    expect(screen.getByText('Loading…')).toBeInTheDocument()
    expect(screen.queryByText('3.2%')).not.toBeInTheDocument()
  })

  it('generic fetch error shows an alert', async () => {
    mocks.getTest.mockRejectedValue(new TypeError('Failed to fetch'))
    render(
      <MemoryRouter initialEntries={['/r/abc']}>
        <Routes>
          <Route path="/r/:id" element={<ResultPage />} />
        </Routes>
      </MemoryRouter>,
    )
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't reach the server. Try again.")
  })

  it('loadSkip empty with no load result', async () => {
    renderResult({ load: null, loadSkip: '' })
    expect(await screen.findByText('No busy-line result for this test.')).toBeInTheDocument()
  })

  it('hides loss under load when both are 0', async () => {
    renderResult({ load: { ...base.load!, downLossPct: 0, upLossPct: 0 } })
    await screen.findByText('3.2%')
    expect(screen.queryByText(/Loss under load/)).not.toBeInTheDocument()
  })

  it('renders verdict HTML literally', async () => {
    renderResult({ verdict: { kind: 'x', text: 'Try <b>x</b> now' } })
    expect(await screen.findByText('Try <b>x</b> now')).toBeInTheDocument()
  })

  it('invalid createdAt renders the header without the date', async () => {
    renderResult({ createdAt: 'garbage' })
    expect(await screen.findByRole('heading', { level: 1 })).toHaveTextContent(/^Jio · Maharashtra · Wi-Fi$/)
  })

  it('unknown loadSkip renders no extra paragraph', async () => {
    renderResult({ load: null, loadSkip: 'weird' as TestResult['loadSkip'] })
    await screen.findByText('3.2%')
    const section = screen.getByRole('heading', { name: 'Lag under load' }).parentElement!
    expect(section.querySelectorAll('p')).toHaveLength(0)
  })
  it('marks loss and ping with their band, in colour and words', async () => {
    renderResult()
    const loss = await screen.findByText('3.2%')
    expect(loss.closest('[data-band]')).toHaveAttribute('data-band', 'severe')
    expect(loss.closest('dd')).toHaveTextContent('Severe')
    const ping = screen.getAllByText('24 ms')[0]
    expect(ping.closest('[data-band]')).toHaveAttribute('data-band', 'clean')
    expect(ping.closest('dd')).toHaveTextContent('Fast')
  })

  it('colours the grade and the loaded bars by how much lag the load adds', async () => {
    renderResult()
    expect(await screen.findByLabelText('Grade C')).toHaveAttribute('data-band', 'bad')
    expect(screen.getByText('+156 ms under load')).toBeInTheDocument()
    const bars = screen.getAllByRole('listitem')
    expect(bars.map((li) => li.getAttribute('data-band'))).toEqual(['clean', 'bad', 'bad'])
  })
  it('rounds the lag under load down so it never contradicts the grade', async () => {
    renderResult({ load: { ...base.load!, bloatMs: 4.68, grade: 'A+' } })
    expect(await screen.findByLabelText('Grade A+')).toBeInTheDocument()
    expect(screen.getByText('+4 ms under load')).toBeInTheDocument()
  })

  it('shows +29 ms, not +30, for an A at 29.6 ms', async () => {
    renderResult({ load: { ...base.load!, bloatMs: 29.6, grade: 'A' } })
    expect(await screen.findByText('+29 ms under load')).toBeInTheDocument()
  })

  it('without a busy-line result, leads with the worse of loss and ping', async () => {
    renderResult({ load: null, loadSkip: 'off' })
    const plate = await screen.findByLabelText('Packet loss: Severe')
    expect(plate).toHaveAttribute('data-band', 'severe')
    expect(screen.queryByLabelText(/^Grade/)).not.toBeInTheDocument()
  })
})
