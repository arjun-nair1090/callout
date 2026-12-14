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
