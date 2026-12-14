import { Link, NavLink, Route, Routes, useParams } from 'react-router-dom'
import TestPage from './pages/TestPage'

// Placeholders until the result and map pages are built.
function ResultPage() {
  const { id } = useParams()
  return (
    <main className="page">
      <h1>Result</h1>
      <p className="lede">Test {id}</p>
    </main>
  )
}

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
