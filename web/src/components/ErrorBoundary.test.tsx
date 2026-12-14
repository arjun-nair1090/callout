import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ErrorBoundary from './ErrorBoundary'

function Boom(): never {
  throw new Error('WebGL not supported')
}

let consoleError: ReturnType<typeof vi.spyOn>

beforeEach(() => {
  // React logs caught render errors; keep the test output clean.
  consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
})

afterEach(() => {
  consoleError.mockRestore()
})

describe('ErrorBoundary', () => {
  it('renders its children when nothing throws', () => {
    render(
      <ErrorBoundary>
        <p>fine</p>
      </ErrorBoundary>,
    )
    expect(screen.getByText('fine')).toBeInTheDocument()
  })

  it('shows a friendly message and a reload link instead of a blank page', () => {
    render(
      <ErrorBoundary>
        <Boom />
      </ErrorBoundary>,
    )
    expect(screen.getByRole('heading', { name: 'Something went wrong showing this page.' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Reload the page' })).toHaveAttribute('href', window.location.href)
    expect(screen.queryByText(/WebGL not supported/)).not.toBeInTheDocument()
  })
})
