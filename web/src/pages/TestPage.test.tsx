import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useParams } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Progress, TestOutcome } from '../lib/runTest'
import TestPage from './TestPage'

const mocks = vi.hoisted(() => ({ runTest: vi.fn() }))
vi.mock('../lib/runTest', () => ({ runTest: mocks.runTest }))

function ResultStub() {
  const { id } = useParams()
  return <p>result {id}</p>
}

function renderAt(url = '/') {
  return render(
    <MemoryRouter initialEntries={[url]}>
      <Routes>
        <Route path="/" element={<TestPage />} />
        <Route path="/r/:id" element={<ResultStub />} />
      </Routes>
    </MemoryRouter>,
  )
}

const busyLine = () => screen.getByRole('checkbox', { name: /Busy-line test/ })
const startButton = () => screen.getByRole('button', { name: 'Start test' })

beforeEach(() => {
  mocks.runTest.mockReset()
})

describe('TestPage', () => {
  it('shows the headline', () => {
    renderAt()
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
      "How's your connection to Mumbai, where Indian game servers are?",
    )
  })

  it('warns before starting that leaving the tab stops the test', () => {
    renderAt()
    expect(
      screen.getByText('Keep this tab open while it runs. Switching away stops the test.'),
    ).toBeInTheDocument()
  })

  it('Start disabled until type picked', async () => {
    const user = userEvent.setup()
    renderAt()
    expect(startButton()).toBeDisabled()
    await user.click(screen.getByRole('radio', { name: /Cable/ }))
    expect(startButton()).toBeEnabled()
  })

  it('busy-line defaults on for Wi-Fi, off for Mobile data', async () => {
    const user = userEvent.setup()
    renderAt()
    await user.click(screen.getByRole('radio', { name: /Wi-Fi/ }))
    expect(busyLine()).toBeChecked()
    await user.click(screen.getByRole('radio', { name: /Mobile data/ }))
    expect(busyLine()).not.toBeChecked()
    await user.click(screen.getByRole('radio', { name: /Cable/ }))
    expect(busyLine()).toBeChecked()
  })

  it('is honest about the data the busy-line test uses', () => {
    renderAt()
    expect(busyLine().closest('label')).toHaveTextContent('uses up to ~1 GB or more on fast fibre')
  })

  it('user choice survives type change', async () => {
    const user = userEvent.setup()
    renderAt()
    await user.click(screen.getByRole('radio', { name: /Wi-Fi/ }))
    await user.click(busyLine())
    expect(busyLine()).not.toBeChecked()
    await user.click(screen.getByRole('radio', { name: /Cable/ }))
    expect(busyLine()).not.toBeChecked()
  })

  it('query params preselect', () => {
    renderAt('/?conn=mobile&load=1')
    expect(screen.getByRole('radio', { name: /Mobile data/ })).toBeChecked()
    expect(busyLine()).toBeChecked()
    expect(startButton()).toBeEnabled()
  })

  it('runs the test with the chosen options, shows progress and opens the result', async () => {
    const user = userEvent.setup()
    let report!: (p: Progress) => void
    let finish!: (o: TestOutcome) => void
    mocks.runTest.mockImplementation((_c, _l, onProgress: (p: Progress) => void) => {
      report = onProgress
      return new Promise<TestOutcome>((r) => {
        finish = r
      })
    })
    renderAt('/?conn=wifi')
    await user.click(startButton())
    expect(mocks.runTest).toHaveBeenCalledWith('wifi', true, expect.any(Function), expect.anything())
    expect(startButton()).toBeDisabled()

    expect(report).toBeTypeOf('function')
    report({
      phase: 'download',
      done: 620,
      total: 1000,
      points: [
        { rtt: 20, phase: 'idle' },
        { rtt: 22, phase: 'idle' },
        { rtt: 24, phase: 'idle' },
        { rtt: 90, phase: 'download' },
      ],
    })
    expect(await screen.findByText('Loading download')).toBeInTheDocument()
    expect(screen.getByText('22 ms')).toBeInTheDocument()
    expect(screen.getByRole('img', { name: /ping over time/i })).toBeInTheDocument()

    finish({ kind: 'done', testId: 'abc' })
    expect(await screen.findByText('result abc')).toBeInTheDocument()
  })

  it('live loss uses the idle phase and ping under load skips warm-up', async () => {
    const user = userEvent.setup()
    let report!: (p: Progress) => void
    mocks.runTest.mockImplementation((_c, _l, onProgress: (p: Progress) => void) => {
      report = onProgress
      return new Promise<TestOutcome>(() => {})
    })
    renderAt('/?conn=wifi')
    await user.click(startButton())
    expect(report).toBeTypeOf('function')
    const idle = Array.from({ length: 590 }, () => ({ rtt: 20, phase: 'idle' as const }))
    const warmup = Array.from({ length: 20 }, () => ({ rtt: 500, phase: 'download' as const }))
    const loaded = Array.from({ length: 10 }, () => ({ rtt: 80, phase: 'download' as const }))
    // 600 idle probes, 590 answered, 2 still counted as in flight: 8 of 598 lost.
    // Loaded-phase points don't count towards loss.
    act(() => report({ phase: 'download', done: 700, total: 1000, points: [...idle, ...warmup, ...loaded] }))
    expect(screen.getByText('Loss so far').nextElementSibling).toHaveTextContent('1.3%')
    expect(screen.getByText('Ping under load').nextElementSibling).toHaveTextContent('80 ms')
    // Live ping and loss carry the same band colours as the result and map.
    expect(screen.getByText('Loss so far').closest('[data-band]')).toHaveAttribute('data-band', 'bad')
    expect(screen.getByText('Median ping').closest('[data-band]')).toHaveAttribute('data-band', 'clean')
  })

  it('settles live loss on the final report of an idle-only test', async () => {
    const user = userEvent.setup()
    let report!: (p: Progress) => void
    mocks.runTest.mockImplementation((_c, _l, onProgress: (p: Progress) => void) => {
      report = onProgress
      return new Promise<TestOutcome>(() => {})
    })
    renderAt('/?conn=mobile')
    await user.click(startButton())
    const idle = Array.from({ length: 597 }, () => ({ rtt: 30, phase: 'idle' as const }))
    act(() => report({ phase: 'idle', done: 600, total: 600, points: idle }))
    expect(screen.getByText('Loss so far').nextElementSibling).toHaveTextContent('0.5%')
    expect(screen.queryByText('Ping under load')).not.toBeInTheDocument()
  })

  it('aborts a running test when the page unmounts', async () => {
    const user = userEvent.setup()
    let signal: AbortSignal | undefined
    mocks.runTest.mockImplementation((_c, _l, _p, opts: { signal?: AbortSignal }) => {
      signal = opts.signal
      return new Promise<TestOutcome>(() => {})
    })
    const { unmount } = renderAt('/?conn=wifi')
    await user.click(startButton())
    expect(signal).toBeInstanceOf(AbortSignal)
    expect(signal?.aborted).toBe(false)
    unmount()
    expect(signal?.aborted).toBe(true)
  })

  it('stops the test and asks to keep the tab open when the tab is hidden', async () => {
    const user = userEvent.setup()
    let signal: AbortSignal | undefined
    mocks.runTest.mockImplementation(
      (_c, _l, _p, opts: { signal?: AbortSignal }) =>
        new Promise<TestOutcome>((resolve) => {
          signal = opts.signal
          // Like runTest: aborting closes the connection and ends the test.
          signal?.addEventListener('abort', () => resolve({ kind: 'error', message: 'The test was stopped.' }))
        }),
    )
    renderAt('/?conn=mobile')
    await user.click(startButton())
    expect(signal?.aborted).toBe(false)

    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    try {
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'))
      })
    } finally {
      visibility.mockRestore()
    }
    expect(signal?.aborted).toBe(true)
    expect(await screen.findByRole('alert')).toHaveTextContent('Keep this tab open until the test finishes.')
    expect(startButton()).toBeEnabled()
  })

  it('ignores the tab being shown again, and hidden tabs when no test runs', async () => {
    const user = userEvent.setup()
    let signal: AbortSignal | undefined
    mocks.runTest.mockImplementation((_c, _l, _p, opts: { signal?: AbortSignal }) => {
      signal = opts.signal
      return new Promise<TestOutcome>(() => {})
    })
    renderAt('/?conn=wifi')
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    visibility.mockReturnValue('visible')
    await user.click(startButton())
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    visibility.mockRestore()
    expect(signal?.aborted).toBe(false)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('shows an error if the test client throws', async () => {
    const user = userEvent.setup()
    mocks.runTest.mockRejectedValue(new Error('boom'))
    renderAt('/?conn=wifi')
    await user.click(startButton())
    expect(await screen.findByRole('alert')).toHaveTextContent('Something went wrong starting the test. Try again.')
    expect(startButton()).toBeEnabled()
  })

  it('explains udp-blocked', async () => {
    const user = userEvent.setup()
    mocks.runTest.mockResolvedValue({ kind: 'udp-blocked' })
    renderAt('/?conn=wifi')
    await user.click(startButton())
    expect(
      await screen.findByText(
        'UDP is blocked on this network (common on college and office Wi-Fi). Games will struggle here too. Try mobile data or another network.',
      ),
    ).toBeInTheDocument()
    expect(startButton()).toBeEnabled()
  })

  it('shows errors inline', async () => {
    const user = userEvent.setup()
    mocks.runTest.mockResolvedValue({ kind: 'error', message: 'Callout is busy right now. Try again in a minute.' })
    renderAt('/?conn=cable&load=0')
    await user.click(startButton())
    expect(mocks.runTest).toHaveBeenCalledWith('cable', false, expect.any(Function), expect.anything())
    expect(await screen.findByRole('alert')).toHaveTextContent('Callout is busy right now. Try again in a minute.')
  })
  it('shows the phase timeline with the current phase marked, and live band words', async () => {
    const user = userEvent.setup()
    let report!: (p: Progress) => void
    mocks.runTest.mockImplementation((_c, _l, onProgress: (p: Progress) => void) => {
      report = onProgress
      return new Promise<TestOutcome>(() => {})
    })
    renderAt('/?conn=wifi')
    await user.click(startButton())
    const idle = Array.from({ length: 600 }, () => ({ rtt: 20, phase: 'idle' as const }))
    act(() => report({ phase: 'download', done: 650, total: 1000, points: idle }))
    const steps = within(screen.getByRole('list', { name: 'Test phases' })).getAllByRole('listitem')
    expect(steps.map((s) => s.textContent)).toEqual([
      expect.stringContaining('Idle'),
      expect.stringContaining('Download'),
      expect.stringContaining('Upload'),
    ])
    expect(steps[1]).toHaveAttribute('aria-current', 'step')
    expect(steps[0]).not.toHaveAttribute('aria-current')
    expect(screen.getByText('Median ping').closest('div')).toHaveTextContent('Fast')
    expect(screen.getByText('Loss so far').closest('div')).toHaveTextContent('Clean')
  })

  it('marks download and upload skipped when the busy-line slot is refused, and fills the progress bar', async () => {
    const user = userEvent.setup()
    let report!: (p: Progress) => void
    mocks.runTest.mockImplementation((_c, _l, onProgress: (p: Progress) => void) => {
      report = onProgress
      return new Promise<TestOutcome>(() => {})
    })
    renderAt('/?conn=wifi')
    await user.click(startButton())
    const idle = Array.from({ length: 590 }, () => ({ rtt: 20, phase: 'idle' as const }))
    act(() => report({ phase: 'idle', done: 580, total: 1000, points: idle }))
    // The server cuts the total to the probes sent when it skips the load.
    act(() => report({ phase: 'idle', done: 600, total: 600, points: idle }))

    const steps = within(screen.getByRole('list', { name: 'Test phases' })).getAllByRole('listitem')
    expect(steps).toHaveLength(3)
    expect(steps[0]).toHaveClass('is-done')
    expect(steps[1]).toHaveClass('is-skipped')
    expect(steps[1]).toHaveTextContent(/Download\s*Skipped/)
    expect(steps[2]).toHaveClass('is-skipped')
    expect(steps[2]).toHaveTextContent(/Upload\s*Skipped/)
    for (const s of steps) expect(s).not.toHaveAttribute('aria-current')
    const bar = screen.getByRole('progressbar', { name: 'Test progress' })
    expect(bar).toHaveAttribute('max', '600')
    expect(bar).toHaveAttribute('value', '600')
  })

  it('shows only the idle phase when busy-line is off', async () => {
    const user = userEvent.setup()
    let report!: (p: Progress) => void
    mocks.runTest.mockImplementation((_c, _l, onProgress: (p: Progress) => void) => {
      report = onProgress
      return new Promise<TestOutcome>(() => {})
    })
    renderAt('/?conn=mobile')
    await user.click(startButton())
    act(() => report({ phase: 'idle', done: 10, total: 600, points: [{ rtt: 20, phase: 'idle' }] }))
    const steps = within(screen.getByRole('list', { name: 'Test phases' })).getAllByRole('listitem')
    expect(steps).toHaveLength(1)
    expect(steps[0]).toHaveAttribute('aria-current', 'step')
  })
})
