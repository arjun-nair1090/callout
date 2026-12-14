import { Component } from 'react'
import type { ReactNode } from 'react'

type Props = { children: ReactNode }
type State = { failed: boolean }

// ErrorBoundary replaces a page that throws while rendering with a short
// message and a reload link, instead of a blank screen. It catches a map
// that can't start (no WebGL) and a page whose code can't be loaded any more
// because the site was redeployed since this tab opened; a reload fixes the
// latter.
export default class ErrorBoundary extends Component<Props, State> {
  state: State = { failed: false }

  static getDerivedStateFromError(): State {
    return { failed: true }
  }

  render() {
    if (!this.state.failed) return this.props.children
    return (
      <main className="page">
        <h1>Something went wrong showing this page.</h1>
        <p className="lede">
          <a href={window.location.href}>Reload the page</a> to try again.
        </p>
      </main>
    )
  }
}
