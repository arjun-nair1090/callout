// @vitest-environment node
import { describe, expect, it, vi } from 'vitest'
import { startDownload, startUpload } from './load'

const API = 'http://api.test'

type Call = {
  url: string
  init: RequestInit | undefined
  end: () => void // finishes the response body
}

// streamingFetch answers every request with a 200 whose body stays open
// until the test calls end(), and errors with AbortError when aborted.
function streamingFetch() {
  const calls: Call[] = []
  const f = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    let controller!: ReadableStreamDefaultController<Uint8Array>
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        controller = c
        c.enqueue(new Uint8Array(1024))
      },
    })
    const signal = init?.signal
    signal?.addEventListener('abort', () => {
      try {
        controller.error(new DOMException('aborted', 'AbortError'))
      } catch {
        // already closed
      }
    })
    if (signal?.aborted) throw new DOMException('aborted', 'AbortError')
    calls.push({
      url: String(input),
      init,
      end: () => controller.close(),
    })
    return new Response(body, { status: 200 })
  })
  return { f: f as unknown as typeof fetch, calls, mock: f }
}

const tick = () => new Promise((r) => setTimeout(r, 0))

describe('startDownload', () => {
  it('startDownload runs N parallel requests and restarts finished ones', async () => {
    const { f, calls } = streamingFetch()
    const stop = startDownload(API, 'tok 1', 3, f)
    await vi.waitFor(() => expect(calls).toHaveLength(3))
    await tick()
    expect(calls).toHaveLength(3)
    for (const c of calls) {
      expect(c.url).toBe(`${API}/api/load/down?token=tok%201`)
      expect(c.init?.method ?? 'GET').toBe('GET')
    }
    calls[1].end()
    await vi.waitFor(() => expect(calls).toHaveLength(4))
    await tick()
    expect(calls).toHaveLength(4)
    stop()
  })

  it('stop aborts all', async () => {
    const { f, calls } = streamingFetch()
    const stop = startDownload(API, 'tok', 4, f)
    await vi.waitFor(() => expect(calls).toHaveLength(4))
    stop()
    for (const c of calls) expect(c.init?.signal?.aborted).toBe(true)
    await new Promise((r) => setTimeout(r, 300))
    expect(calls).toHaveLength(4)
  })

  it('retries after a network error', async () => {
    let n = 0
    const f = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      n++
      if (n === 1) throw new TypeError('network down')
      return new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
      })
    })
    const stop = startDownload(API, 'tok', 1, f as unknown as typeof fetch)
    await vi.waitFor(() => expect(f).toHaveBeenCalledTimes(2))
    stop()
  })

  it('waits 200 ms before retrying after a network error', async () => {
    vi.useFakeTimers()
    try {
      const f = vi.fn(async () => {
        throw new TypeError('network down')
      })
      const stop = startDownload(API, 'tok', 1, f as unknown as typeof fetch)
      await vi.advanceTimersByTimeAsync(0)
      expect(f).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(199)
      expect(f).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(1)
      expect(f).toHaveBeenCalledTimes(2)
      await vi.advanceTimersByTimeAsync(1000)
      expect(f).toHaveBeenCalledTimes(7)
      stop()
      await vi.advanceTimersByTimeAsync(1000)
      expect(f).toHaveBeenCalledTimes(7)
    } finally {
      vi.useRealTimers()
    }
  })

  it('stops a stream on 409', async () => {
    const f = vi.fn(async () => new Response('{"error":"x"}', { status: 409 }))
    const stop = startDownload(API, 'tok', 2, f as unknown as typeof fetch)
    await new Promise((r) => setTimeout(r, 300))
    expect(f).toHaveBeenCalledTimes(2)
    stop()
  })
})

describe('startUpload', () => {
  it('startUpload posts octet-stream blobs', async () => {
    const calls: { url: string; init?: RequestInit }[] = []
    const f = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init })
      return new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
      })
    })
    const stop = startUpload(API, 'tok', 2, f as unknown as typeof fetch)
    await vi.waitFor(() => expect(calls).toHaveLength(2))
    for (const c of calls) {
      expect(c.url).toBe(`${API}/api/load/up?token=tok`)
      expect(c.init?.method).toBe('POST')
      expect(new Headers(c.init?.headers).get('Content-Type')).toBe('application/octet-stream')
      expect(c.init?.body).toBeInstanceOf(Blob)
      expect((c.init!.body as Blob).size).toBe(4 * 1024 * 1024)
    }
    // Random, not zeros.
    const bytes = new Uint8Array(await (calls[0].init!.body as Blob).slice(0, 4096).arrayBuffer())
    expect(bytes.some((b) => b !== 0)).toBe(true)
    stop()
    for (const c of calls) expect(c.init?.signal?.aborted).toBe(true)
  })

  it('posts again when an upload finishes', async () => {
    const f = vi.fn(async () => {
      await new Promise((r) => setTimeout(r, 5))
      return new Response(null, { status: 204 })
    })
    const stop = startUpload(API, 'tok', 1, f as unknown as typeof fetch)
    await vi.waitFor(() => expect(f.mock.calls.length).toBeGreaterThanOrEqual(3))
    stop()
  })
})
