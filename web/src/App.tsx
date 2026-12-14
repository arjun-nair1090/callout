import { Suspense, lazy } from 'react'
import { Link, NavLink, Route, Routes, useLocation } from 'react-router-dom'
import ErrorBoundary from './components/ErrorBoundary'
import ResultPage from './pages/ResultPage'
import TestPage from './pages/TestPage'

// MapLibre is large, so the map page loads on demand.
const MapPage = lazy(() => import('./pages/MapPage'))

function NotFound() {
  return (
    <main className="page">
      <h1>Page not found</h1>
      <p className="lede">
        <Link to="/">Run a test</Link>
      </p>
    </main>
  )
}

export default function App() {
  // Keyed by path, so moving to another page clears a caught error.
  const { pathname } = useLocation()
  return (
    <>
      <header className="site-header">
        <Link to="/" className="brand">
          <svg className="brand-mark" viewBox="0 0 24 24" aria-hidden="true">
            <path d="M12 2 22 12 12 22 2 12Z" fill="none" stroke="currentColor" strokeWidth="2" />
            <path d="M12 8.5 15.5 12 12 15.5 8.5 12Z" fill="currentColor" />
          </svg>
          Callout
        </Link>
        <nav aria-label="Main">
          <NavLink to="/" end>
            Test
          </NavLink>
          <NavLink to="/map">Map</NavLink>
        </nav>
      </header>
      <ErrorBoundary key={pathname}>
        <Routes>
          <Route path="/" element={<TestPage />} />
          <Route path="/r/:id" element={<ResultPage />} />
          <Route
            path="/map"
            element={
              <Suspense fallback={<main className="page" aria-busy="true" />}>
                <MapPage />
              </Suspense>
            }
          />
          <Route path="*" element={<NotFound />} />
        </Routes>
      </ErrorBoundary>
      <footer className="site-footer">
        <p>
          State boundaries: <a href="https://github.com/datameet/maps/tree/b3fbbde595310b397a55d718e0958ce249a4fa1f/States">DataMeet India community</a>, licensed{' '}
          <a href="https://creativecommons.org/licenses/by/4.0/">CC BY 4.0</a> (simplified for the web).
        </p>
        <p>
          Fonts: Chakra Petch and JetBrains Mono, under the SIL Open Font License 1.1 (
          <a href="/licenses/chakra-petch-OFL.txt">Chakra Petch licence</a>,{' '}
          <a href="/licenses/jetbrains-mono-OFL.txt">JetBrains Mono licence</a>).
        </p>
        <p>
          This product includes GeoLite Data created by MaxMind, available from{' '}
          <a href="https://www.maxmind.com">https://www.maxmind.com</a>.
        </p>
      </footer>
    </>
  )
}
