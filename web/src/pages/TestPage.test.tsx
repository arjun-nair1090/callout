import { render, screen } from '@testing-library/react'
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

    await vi.waitFor(() => report !== undefined)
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
})
