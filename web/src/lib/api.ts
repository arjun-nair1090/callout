export const API_BASE: string = import.meta.env.VITE_API_BASE ?? 'http://localhost:8080'

export type ConnType = 'wifi' | 'cable' | 'mobile'

export type PhaseName = 'idle' | 'download' | 'upload'

export type StartResponse = {
  sdp: string
  loadToken?: string
  loadSkip: string
}

// ApiError carries the server's user-facing `error` message.
export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

async function errorMessage(res: Response): Promise<string> {
  try {
    const body: unknown = await res.json()
    if (body && typeof body === 'object' && 'error' in body && typeof body.error === 'string' && body.error) {
      return body.error
    }
  } catch {
    // not JSON
  }
  return `Server error (${res.status}). Try again.`
}

// startTest sends the WebRTC offer and returns the server's answer. It throws
// ApiError on an HTTP error and TypeError when the server can't be reached.
export async function startTest(
  apiBase: string,
  req: { sdp: string; connType: ConnType; load: boolean },
  f: typeof fetch = fetch,
  signal?: AbortSignal,
): Promise<StartResponse> {
  const res = await f(`${apiBase}/api/test/start`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
    signal,
  })
  if (!res.ok) throw new ApiError(res.status, await errorMessage(res))
  return (await res.json()) as StartResponse
}

export type LoadSkip = '' | 'off' | 'busy' | 'budget' | 'disabled'

export type LoadResult = {
  downMedianMs: number
  upMedianMs: number
  downLossPct: number
  upLossPct: number
  bloatMs: number
  grade: string
  downMbps: number
  upMbps: number
}

export type PeerResult = {
  enough: boolean
  tests: number
  lossPct: number
  medianMs: number
  jitterMs: number
}

export type TestResult = {
  id: string
  createdAt: string
  connType: ConnType
  isp: string
  state: string
  city: string
  country: string
  onMap: boolean
  lossPct: number
  medianMs: number
  p95Ms: number
  jitterMs: number
  spikes: number
  sent: number
  received: number
  load: LoadResult | null
  loadSkip: LoadSkip
  peer: PeerResult
  verdict: { kind: string; text: string }
}

// getTest fetches a stored result. It throws ApiError (status 404 when the
// test doesn't exist) and TypeError when the server can't be reached.
export async function getTest(
  id: string,
  apiBase: string = API_BASE,
  f: typeof fetch = fetch,
  signal?: AbortSignal,
): Promise<TestResult> {
  const res = await f(`${apiBase}/api/tests/${encodeURIComponent(id)}`, { signal })
  if (!res.ok) throw new ApiError(res.status, await errorMessage(res))
  return (await res.json()) as TestResult
}
