// @vitest-environment node
import { describe, expect, it, vi } from 'vitest'
import { ApiError, getHeatmap, getMap, startTest } from './api'

const req = { sdp: 'offer', connType: 'wifi' as const, load: true }

function fakeFetch(res: Response) {
  return vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => res) as unknown as typeof fetch
}

async function startError(res: Response): Promise<ApiError> {
  try {
    await startTest('http://api.test', req, fakeFetch(res))
  } catch (err) {
    if (err instanceof ApiError) return err
    throw err
  }
  throw new Error('startTest did not throw')
}

describe('startTest', () => {
  it('posts the offer as JSON and returns the answer', async () => {
    const f = vi.fn(
      async (_url: RequestInfo | URL, _init?: RequestInit) =>
        new Response(JSON.stringify({ sdp: 'answer', loadToken: 't', loadSkip: '' }), { status: 200 }),
    )
    const out = await startTest('http://api.test', req, f as unknown as typeof fetch)
    expect(out).toEqual({ sdp: 'answer', loadToken: 't', loadSkip: '' })
    const [url, init] = f.mock.calls[0]
    expect(url).toBe('http://api.test/api/test/start')
    expect(init?.method).toBe('POST')
    expect(JSON.parse(init?.body as string)).toEqual(req)
  })

  it("uses the server's JSON error message", async () => {
    const err = await startError(
      new Response(JSON.stringify({ error: 'Too many tests from your network. Try again in an hour.' }), {
        status: 429,
      }),
    )
    expect(err.status).toBe(429)
    expect(err.message).toBe('Too many tests from your network. Try again in an hour.')
  })

  it('falls back to a generic message for a non-JSON error body', async () => {
    const err = await startError(new Response('<html>Bad Gateway</html>', { status: 502 }))
    expect(err.status).toBe(502)
    expect(err.message).toBe('Server error (502). Try again.')
  })

  it('falls back when the JSON has no error field', async () => {
    const err = await startError(new Response('{"detail":"x"}', { status: 500 }))
    expect(err.message).toBe('Server error (500). Try again.')
  })
})

describe('getMap', () => {
  it('asks for the window and leaves out an empty connection type', async () => {
    const body = { window: '24h', generatedAt: '2026-12-14T10:00:00Z', cells: [] }
    const f = vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify(body)))
    expect(await getMap({ window: '24h', conn: '' }, 'http://api.test', f as unknown as typeof fetch)).toEqual(body)
    expect(f.mock.calls[0][0]).toBe('http://api.test/api/map?window=24h')
    await getMap({ window: '7d', conn: 'mobile' }, 'http://api.test', f as unknown as typeof fetch)
    expect(f.mock.calls[1][0]).toBe('http://api.test/api/map?window=7d&conn=mobile')
  })

  it('throws ApiError with the server message', async () => {
    const res = new Response(JSON.stringify({ error: 'Window must be 24h or 7d' }), { status: 400 })
    await expect(getMap({ window: '24h', conn: '' }, 'http://api.test', fakeFetch(res))).rejects.toThrow('Window must be 24h or 7d')
  })
})

describe('getHeatmap', () => {
  it('asks for the state, window and connection type', async () => {
    const f = vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => new Response('{"state":"Tamil Nadu","rows":[]}'))
    const out = await getHeatmap('Tamil Nadu', { window: '7d', conn: 'wifi' }, 'http://api.test', f as unknown as typeof fetch)
    expect(out).toEqual({ state: 'Tamil Nadu', rows: [] })
    expect(f.mock.calls[0][0]).toBe('http://api.test/api/heatmap?state=Tamil+Nadu&window=7d&conn=wifi')
  })
})
