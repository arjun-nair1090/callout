// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const load = vi.hoisted(() => ({
  stopDownload: vi.fn(),
  stopUpload: vi.fn(),
  startDownload: vi.fn(),
  startUpload: vi.fn(),
}))

vi.mock('./load', () => ({
  startDownload: load.startDownload,
  startUpload: load.startUpload,
}))

import { runTest, type Progress } from './runTest'

class FakeChannel {
  binaryType = 'blob'
  readyState: RTCDataChannelState = 'connecting'
  onopen: ((ev: Event) => void) | null = null
  onmessage: ((ev: MessageEvent) => void) | null = null
  onclose: ((ev: Event) => void) | null = null
  sent: unknown[] = []
  readonly label: string
  readonly options: RTCDataChannelInit | undefined

  constructor(label: string, options?: RTCDataChannelInit) {
    this.label = label
    this.options = options
  }

  send(data: unknown) {
    this.sent.push(data)
  }

  close() {
    if (this.readyState === 'closed') return
    this.readyState = 'closed'
    this.onclose?.(new Event('close'))
  }

  // Test helpers.
  open() {
    this.readyState = 'open'
    this.onopen?.(new Event('open'))
  }

  receive(data: ArrayBuffer) {
    this.onmessage?.({ data } as MessageEvent)
  }
}

class FakePC extends EventTarget {
  static instances: FakePC[] = []
  channels: FakeChannel[] = []
  localDescription: RTCSessionDescriptionInit | null = null
  remoteDescription: RTCSessionDescriptionInit | null = null
  iceGatheringState: RTCIceGatheringState = 'new'
  closed = false
  closeCalls = 0

  constructor() {
    super()
    FakePC.instances.push(this)
  }

  createDataChannel(label: string, options?: RTCDataChannelInit) {
    const ch = new FakeChannel(label, options)
    this.channels.push(ch)
    return ch
  }

  async createOffer(): Promise<RTCSessionDescriptionInit> {
    return { type: 'offer', sdp: 'fake-offer' }
  }

  async setLocalDescription(d: RTCSessionDescriptionInit) {
    this.localDescription = d
    setTimeout(() => {
      this.iceGatheringState = 'complete'
      this.dispatchEvent(new Event('icegatheringstatechange'))
    }, 0)
  }

  async setRemoteDescription(d: RTCSessionDescriptionInit) {
    this.remoteDescription = d
  }

  close() {
    this.closeCalls++
    this.closed = true
    for (const ch of this.channels) ch.close()
  }

  channel(label: string) {
    const ch = this.channels.find((c) => c.label === label)
    if (!ch) throw new Error(`no channel ${label}`)
    return ch
  }

  get probe() {
    return this.channel('probe')
  }

  get control() {
    return this.channel('control')
  }

  openAll() {
    this.probe.open()
    this.control.open()
  }
}

function jsonResponse(status: number, body: unknown) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function startFetch(status = 200, body: unknown = { sdp: 'fake-answer', loadToken: 'tok-1', loadSkip: '' }) {
  return vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => jsonResponse(status, body))
}

function msg(type: number, payload: unknown): ArrayBuffer {
  const json = new TextEncoder().encode(JSON.stringify(payload))
  const out = new Uint8Array(json.length + 1)
  out[0] = type
  out.set(json, 1)
  return out.buffer
}

const API = 'http://api.test'

function start(
  opts: { load?: boolean; fetch?: typeof fetch; onProgress?: (p: Progress) => void; openTimeoutMs?: number; totalTimeoutMs?: number } = {},
) {
  const f = opts.fetch ?? (startFetch() as unknown as typeof fetch)
  const promise = runTest('wifi', opts.load ?? false, opts.onProgress ?? (() => {}), {
    apiBase: API,
    PeerConnection: FakePC as unknown as typeof RTCPeerConnection,
    fetch: f,
    openTimeoutMs: opts.openTimeoutMs ?? 5000,
    totalTimeoutMs: opts.totalTimeoutMs ?? 10000,
  })
  return { promise, fetch: f }
}

async function connected() {
  await vi.waitFor(() => {
    expect(FakePC.instances[0]?.remoteDescription).not.toBeNull()
  })
  const pc = FakePC.instances[0]
  pc.openAll()
  return pc
}

beforeEach(() => {
  FakePC.instances = []
  load.stopDownload.mockReset()
  load.stopUpload.mockReset()
  load.startDownload.mockReset().mockReturnValue(load.stopDownload)
  load.startUpload.mockReset().mockReturnValue(load.stopUpload)
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('runTest', () => {
  it('creates an unordered, no-retransmit channel', async () => {
    const { promise } = start()
    const pc = await connected()
    expect(pc.probe.options).toEqual({ ordered: false, maxRetransmits: 0 })
    expect(pc.probe.binaryType).toBe('arraybuffer')
    // The control channel keeps the defaults: ordered and reliable.
    expect(pc.control.options?.ordered).not.toBe(false)
    expect(pc.control.options?.maxRetransmits).toBeUndefined()
    expect(pc.control.options?.maxPacketLifeTime).toBeUndefined()
    expect(pc.control.binaryType).toBe('arraybuffer')
    pc.control.receive(msg(0x02, { testId: 'x' }))
    await promise
  })

  it('sends load flag in start request', async () => {
    const { promise, fetch } = start({ load: true })
    const pc = await connected()
    const f = fetch as unknown as ReturnType<typeof startFetch>
    expect(f).toHaveBeenCalledTimes(1)
    const [url, init] = f.mock.calls[0]
    expect(url).toBe(`${API}/api/test/start`)
    expect(init?.method).toBe('POST')
    expect(new Headers(init?.headers).get('Content-Type')).toBe('application/json')
    expect(JSON.parse(init?.body as string)).toEqual({ sdp: 'fake-offer', connType: 'wifi', load: true })
    expect(pc.remoteDescription).toEqual({ type: 'answer', sdp: 'fake-answer' })
    pc.control.receive(msg(0x02, { testId: 'x' }))
    await promise
  })

  it('echoes probe bytes unchanged', async () => {
    const { promise } = start()
    const pc = await connected()
    const probe = new Uint8Array(100)
    probe[0] = 0x01
    for (let i = 1; i < probe.length; i++) probe[i] = (i * 7) & 0xff
    pc.probe.receive(probe.buffer.slice(0))
    // Anything that is not a probe is not echoed.
    pc.probe.receive(new Uint8Array([0x09, 1, 2]).buffer)
    expect(pc.probe.sent).toHaveLength(1)
    expect(new Uint8Array(pc.probe.sent[0] as ArrayBuffer)).toEqual(probe)
    pc.control.receive(msg(0x02, { testId: 'x' }))
    await promise
  })

  it('reports cumulative progress with phase', async () => {
    const onProgress = vi.fn<(p: Progress) => void>()
    const { promise } = start({ load: true, onProgress })
    const pc = await connected()
    pc.control.receive(msg(0x04, { phase: 'idle', seconds: 30 }))
    pc.control.receive(msg(0x03, { phase: 'idle', done: 10, total: 1000, rtts: [10, 11] }))
    pc.control.receive(msg(0x03, { phase: 'idle', done: 20, total: 1000, rtts: [12] }))
    pc.control.receive(msg(0x04, { phase: 'download', seconds: 10 }))
    pc.control.receive(msg(0x03, { phase: 'download', done: 610, total: 1000, rtts: [40.5] }))
    expect(onProgress).toHaveBeenLastCalledWith({
      phase: 'download',
      done: 610,
      total: 1000,
      points: [
        { rtt: 10, phase: 'idle' },
        { rtt: 11, phase: 'idle' },
        { rtt: 12, phase: 'idle' },
        { rtt: 40.5, phase: 'download' },
      ],
    })
    // Earlier reports are not mutated by later ones.
    const second = onProgress.mock.calls.find(([p]) => p.done === 20)?.[0]
    expect(second?.points).toHaveLength(3)
    pc.control.receive(msg(0x02, { testId: 'x' }))
    await promise
  })

  it('resolves done with testId', async () => {
    const { promise } = start()
    const pc = await connected()
    pc.control.receive(msg(0x03, { phase: 'idle', done: 600, total: 600, rtts: [] }))
    pc.control.receive(msg(0x02, { testId: 'abc123' }))
    await expect(promise).resolves.toEqual({ kind: 'done', testId: 'abc123' })
  })

  it('udp-blocked when channel never opens', async () => {
    const { promise } = runTestNoOpen()
    await expect(promise).resolves.toEqual({ kind: 'udp-blocked' })
    expect(FakePC.instances[0].closed).toBe(true)
  })

  it('error with server message on 429', async () => {
    const f = startFetch(429, { error: 'Too many tests from your network. Try again in an hour.' })
    const { promise } = start({ fetch: f as unknown as typeof fetch })
    await expect(promise).resolves.toEqual({
      kind: 'error',
      message: 'Too many tests from your network. Try again in an hour.',
    })
    expect(FakePC.instances[0].closed).toBe(true)
  })

  it('error with server message on 503', async () => {
    const f = startFetch(503, { error: 'Callout is busy right now. Try again in a minute.' })
    const { promise } = start({ fetch: f as unknown as typeof fetch })
    await expect(promise).resolves.toEqual({
      kind: 'error',
      message: 'Callout is busy right now. Try again in a minute.',
    })
  })

  it('error when the server cannot be reached', async () => {
    const f = vi.fn(async () => {
      throw new TypeError('Failed to fetch')
    })
    const { promise } = start({ fetch: f as unknown as typeof fetch })
    const out = await promise
    expect(out.kind).toBe('error')
  })

  it('error if the control channel closes before done', async () => {
    const { promise } = start()
    const pc = await connected()
    pc.control.close()
    const out = await promise
    expect(out.kind).toBe('error')
    expect(pc.closed).toBe(true)
  })

  it('error on total timeout', async () => {
    const { promise } = start({ totalTimeoutMs: 200 })
    await connected()
    const out = await promise
    expect(out.kind).toBe('error')
    expect(FakePC.instances[0].closed).toBe(true)
  })

  it('download phase starts download streams with token; upload phase stops them and starts upload', async () => {
    const { promise } = start({ load: true })
    const pc = await connected()
    pc.control.receive(msg(0x04, { phase: 'idle', seconds: 30 }))
    expect(load.startDownload).not.toHaveBeenCalled()
    expect(load.startUpload).not.toHaveBeenCalled()

    pc.control.receive(msg(0x04, { phase: 'download', seconds: 10 }))
    expect(load.startDownload).toHaveBeenCalledTimes(1)
    expect(load.startDownload.mock.calls[0].slice(0, 3)).toEqual([API, 'tok-1', 4])
    expect(load.startUpload).not.toHaveBeenCalled()

    pc.control.receive(msg(0x04, { phase: 'upload', seconds: 10 }))
    expect(load.stopDownload).toHaveBeenCalledTimes(1)
    expect(load.startUpload).toHaveBeenCalledTimes(1)
    expect(load.startUpload.mock.calls[0].slice(0, 3)).toEqual([API, 'tok-1', 4])
    expect(load.stopUpload).not.toHaveBeenCalled()

    pc.control.receive(msg(0x02, { testId: 'x' }))
    await promise
  })

  it('does not start load without a token', async () => {
    const f = startFetch(200, { sdp: 'fake-answer', loadSkip: 'budget' })
    const { promise } = start({ load: true, fetch: f as unknown as typeof fetch })
    const pc = await connected()
    pc.control.receive(msg(0x04, { phase: 'download', seconds: 10 }))
    expect(load.startDownload).not.toHaveBeenCalled()
    pc.control.receive(msg(0x02, { testId: 'x' }))
    await promise
  })

  it('stops all load and closes pc on done and on error', async () => {
    {
      const { promise } = start({ load: true })
      const pc = await connected()
      pc.control.receive(msg(0x04, { phase: 'upload', seconds: 10 }))
      pc.control.receive(msg(0x02, { testId: 'x' }))
      await expect(promise).resolves.toEqual({ kind: 'done', testId: 'x' })
      expect(load.stopUpload).toHaveBeenCalledTimes(1)
      expect(pc.closed).toBe(true)
    }
    FakePC.instances = []
    load.stopDownload.mockClear()
    {
      const { promise } = start({ load: true })
      const pc = await connected()
      pc.control.receive(msg(0x04, { phase: 'download', seconds: 10 }))
      pc.probe.close()
      await expect(promise).resolves.toMatchObject({ kind: 'error' })
      expect(load.stopDownload).toHaveBeenCalledTimes(1)
      expect(pc.closed).toBe(true)
    }
  })

  it('closes the peer connection exactly once on done, error and abort', async () => {
    {
      const { promise } = start()
      const pc = await connected()
      pc.control.receive(msg(0x02, { testId: 'x' }))
      await promise
      expect(pc.closeCalls).toBe(1)
    }
    FakePC.instances = []
    {
      const { promise } = start()
      const pc = await connected()
      pc.probe.close()
      await promise
      expect(pc.closeCalls).toBe(1)
    }
    FakePC.instances = []
    {
      const ctrl = new AbortController()
      const promise = runTest('wifi', false, () => {}, {
        apiBase: API,
        PeerConnection: FakePC as unknown as typeof RTCPeerConnection,
        fetch: startFetch() as unknown as typeof fetch,
        signal: ctrl.signal,
      })
      const pc = await connected()
      ctrl.abort()
      await promise
      expect(pc.closeCalls).toBe(1)
    }
  })

  it('error when the PeerConnection constructor throws', async () => {
    class Blocked {
      constructor() {
        throw new DOMException('blocked', 'NotSupportedError')
      }
    }
    const out = await runTest('wifi', false, () => {}, {
      apiBase: API,
      PeerConnection: Blocked as unknown as typeof RTCPeerConnection,
      fetch: startFetch() as unknown as typeof fetch,
    })
    expect(out).toEqual({
      kind: 'error',
      message: 'Your browser blocks WebRTC, which this test needs. Try another browser such as Chrome or Firefox.',
    })
  })

  it('error when createDataChannel throws, and closes the peer connection', async () => {
    class NoChannels extends FakePC {
      createDataChannel(): FakeChannel {
        throw new DOMException('blocked', 'NotSupportedError')
      }
    }
    const out = await runTest('wifi', false, () => {}, {
      apiBase: API,
      PeerConnection: NoChannels as unknown as typeof RTCPeerConnection,
      fetch: startFetch() as unknown as typeof fetch,
    })
    expect(out.kind).toBe('error')
    expect(FakePC.instances[0].closeCalls).toBe(1)
  })

  it('error when RTCPeerConnection is missing', async () => {
    vi.stubGlobal('RTCPeerConnection', undefined)
    const f = startFetch()
    const out = await runTest('wifi', false, () => {}, { apiBase: API, fetch: f as unknown as typeof fetch })
    expect(out).toEqual({
      kind: 'error',
      message: 'Your browser blocks WebRTC, which this test needs. Try another browser such as Chrome or Firefox.',
    })
    expect(f).not.toHaveBeenCalled()
  })

  it('error when the start request takes longer than 15 s', async () => {
    vi.useFakeTimers()
    let signal: AbortSignal | undefined
    const f = vi.fn(
      (_url: RequestInfo | URL, init?: RequestInit) =>
        new Promise<Response>((_resolve, reject) => {
          signal = init?.signal ?? undefined
          signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
        }),
    )
    let outcome: unknown
    void runTest('wifi', false, () => {}, {
      apiBase: API,
      PeerConnection: FakePC as unknown as typeof RTCPeerConnection,
      fetch: f as unknown as typeof fetch,
      totalTimeoutMs: 60_000,
    }).then((o) => {
      outcome = o
    })
    await vi.advanceTimersByTimeAsync(14_900)
    expect(f).toHaveBeenCalledTimes(1)
    expect(outcome).toBeUndefined()
    await vi.advanceTimersByTimeAsync(200)
    expect(outcome).toEqual({
      kind: 'error',
      message: "Couldn't reach the Callout server. Check your connection and try again.",
    })
    expect(signal?.aborted).toBe(true)
    expect(FakePC.instances[0].closed).toBe(true)
  })

  it('stops and closes when aborted', async () => {
    const ctrl = new AbortController()
    const promise = runTest('cable', true, () => {}, {
      apiBase: API,
      PeerConnection: FakePC as unknown as typeof RTCPeerConnection,
      fetch: startFetch() as unknown as typeof fetch,
      signal: ctrl.signal,
    })
    const pc = await connected()
    pc.control.receive(msg(0x04, { phase: 'download', seconds: 10 }))
    ctrl.abort()
    await expect(promise).resolves.toMatchObject({ kind: 'error' })
    expect(load.stopDownload).toHaveBeenCalledTimes(1)
    expect(pc.closed).toBe(true)
  })
})

function runTestNoOpen() {
  return {
    promise: runTest('mobile', false, () => {}, {
      apiBase: API,
      PeerConnection: FakePC as unknown as typeof RTCPeerConnection,
      fetch: startFetch() as unknown as typeof fetch,
      openTimeoutMs: 50,
    }),
  }
}
