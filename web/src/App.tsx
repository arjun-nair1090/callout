import { Link, NavLink, Route, Routes } from 'react-router-dom'
import ResultPage from './pages/ResultPage'
import TestPage from './pages/TestPage'

// Placeholder until the map page is built.
function MapPage() {
  return (
    <main className="page">
      <h1>Map</h1>
      <p className="lede">Packet loss and ping by state and ISP.</p>
    </main>
  )
}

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
  return (
    <>
      <header className="site-header">
        <Link to="/" className="brand">
          Callout
        </Link>
        <nav aria-label="Main">
          <NavLink to="/" end>
            Test
          </NavLink>
          <NavLink to="/map">Map</NavLink>
        </nav>
      </header>
      <Routes>
        <Route path="/" element={<TestPage />} />
        <Route path="/r/:id" element={<ResultPage />} />
        <Route path="/map" element={<MapPage />} />
        <Route path="*" element={<NotFound />} />
      </Routes>
    </>
  )
}
