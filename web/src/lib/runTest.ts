// The browser side of a Callout test. The server sends probes over the
// unreliable `probe` channel and the client echoes them unchanged, so the
// server measures RTT and loss itself. Phase changes, progress and the final
// test ID arrive on the reliable `control` channel.

import { API_BASE, ApiError, startTest, type ConnType, type PhaseName } from './api'
import { startDownload, startUpload } from './load'

export type { ConnType, PhaseName } from './api'

export type Progress = {
  phase: PhaseName
  done: number
  total: number
  points: { rtt: number; phase: PhaseName }[] // cumulative
}

export type TestOutcome = { kind: 'done'; testId: string } | { kind: 'udp-blocked' } | { kind: 'error'; message: string }

export type RunTestOptions = {
  apiBase?: string
  openTimeoutMs?: number
  totalTimeoutMs?: number
  loadStreams?: number
  PeerConnection?: typeof RTCPeerConnection
  fetch?: typeof fetch
  // Aborting ends the test early (for example when the page is left).
  signal?: AbortSignal
}

const MSG_PROBE = 0x01
const MSG_DONE = 0x02
const MSG_PROGRESS = 0x03
const MSG_PHASE = 0x04

// Without STUN servers gathering finishes almost at once; this only guards
// against a browser that never reports completion.
const GATHER_TIMEOUT_MS = 3000
// Limit for the start request, so a hung server can't leave the page waiting.
const START_TIMEOUT_MS = 15_000

const MSG_UNREACHABLE = "Couldn't reach the Callout server. Check your connection and try again."
const MSG_TIMEOUT = 'The test took too long to finish. Try again.'
const MSG_LOST = 'The connection dropped during the test. Try again.'
const MSG_ABORTED = 'The test was stopped.'
const MSG_FAILED = 'Something went wrong starting the test. Try again.'
const MSG_NO_WEBRTC = 'Your browser blocks WebRTC, which this test needs. Try another browser such as Chrome or Firefox.'

const isPhase = (v: unknown): v is PhaseName => v === 'idle' || v === 'download' || v === 'upload'

function waitForGathering(pc: RTCPeerConnection): Promise<void> {
  if (pc.iceGatheringState === 'complete') return Promise.resolve()
  return new Promise((resolve) => {
    const t = setTimeout(done, GATHER_TIMEOUT_MS)
    const check = () => {
      if (pc.iceGatheringState === 'complete') done()
    }
    pc.addEventListener('icegatheringstatechange', check)
    function done() {
      clearTimeout(t)
      pc.removeEventListener('icegatheringstatechange', check)
      resolve()
    }
  })
}

// openChannels creates the peer connection and both channels, or returns null
// when WebRTC is unavailable: browsers or extensions that disable it remove
// the constructor or make it (or createDataChannel) throw.
function openChannels(PC: typeof RTCPeerConnection | undefined) {
  let pc: RTCPeerConnection | undefined
  try {
    if (typeof PC !== 'function') return null
    pc = new PC()
    const probe = pc.createDataChannel('probe', { ordered: false, maxRetransmits: 0 })
    const control = pc.createDataChannel('control')
    probe.binaryType = 'arraybuffer'
    control.binaryType = 'arraybuffer'
    return { pc, probe, control }
  } catch {
    try {
      pc?.close()
    } catch {
      // nothing to close
    }
    return null
  }
}

function decodeJSON(data: ArrayBuffer): unknown {
  try {
    return JSON.parse(new TextDecoder().decode(new Uint8Array(data, 1)))
  } catch {
    return null
  }
}

export function runTest(
  connType: ConnType,
  load: boolean,
  onProgress: (p: Progress) => void,
  opts: RunTestOptions = {},
): Promise<TestOutcome> {
  const apiBase = opts.apiBase ?? API_BASE
  const openTimeoutMs = opts.openTimeoutMs ?? 10_000
  const totalTimeoutMs = opts.totalTimeoutMs ?? 90_000
  const loadStreams = opts.loadStreams ?? 4
  // Read from globalThis: a bare RTCPeerConnection throws where WebRTC is missing.
  const PC = opts.PeerConnection ?? globalThis.RTCPeerConnection
  // Called unbound: fetch throws "Illegal invocation" when called as a method of another object.
  const f: typeof fetch = opts.fetch ?? ((input, init) => fetch(input, init))

  const channels = openChannels(PC)
  if (!channels) return Promise.resolve({ kind: 'error', message: MSG_NO_WEBRTC })
  const { pc, probe, control } = channels

  return new Promise<TestOutcome>((resolve) => {
    const http = new AbortController() // cancels the start request
    let finished = false
    let opened = false
    let openTimer: ReturnType<typeof setTimeout> | undefined
    let startTimer: ReturnType<typeof setTimeout> | undefined
    let stopLoad: (() => void) | null = null
    let token = ''
    const points: Progress['points'] = []
    let phase: PhaseName = 'idle'
    let done = 0
    let total = 0

    const stopRunningLoad = () => {
      stopLoad?.()
      stopLoad = null
    }

    const finish = (outcome: TestOutcome) => {
      if (finished) return
      finished = true
      clearTimeout(openTimer)
      clearTimeout(startTimer)
      clearTimeout(totalTimer)
      opts.signal?.removeEventListener('abort', onAbort)
      http.abort()
      stopRunningLoad()
      try {
        pc.close()
      } catch {
        // already closed
      }
      resolve(outcome)
    }

    const totalTimer = setTimeout(() => finish({ kind: 'error', message: MSG_TIMEOUT }), totalTimeoutMs)
    const onAbort = () => finish({ kind: 'error', message: MSG_ABORTED })
    if (opts.signal?.aborted) {
      onAbort()
      return
    }
    opts.signal?.addEventListener('abort', onAbort, { once: true })

    const onOpen = () => {
      if (opened || probe.readyState !== 'open' || control.readyState !== 'open') return
      opened = true
      clearTimeout(openTimer)
    }
    probe.onopen = onOpen
    control.onopen = onOpen

    // A channel that closes before the result arrives ends the test. One that
    // never opened looks the same as blocked UDP.
    const onClose = () => finish(opened ? { kind: 'error', message: MSG_LOST } : { kind: 'udp-blocked' })
    probe.onclose = onClose
    control.onclose = onClose

    probe.onmessage = (ev: MessageEvent) => {
      const data = ev.data
      if (finished || !(data instanceof ArrayBuffer) || data.byteLength === 0) return
      if (new Uint8Array(data)[0] === MSG_PROBE && probe.readyState === 'open') {
        probe.send(data)
      }
    }

    // Each report gets its own copy of the points so earlier ones never change.
    const emit = () => onProgress({ phase, done, total, points: points.slice() })

    const onPhase = (next: PhaseName) => {
      stopRunningLoad()
      if (token && next === 'download') stopLoad = startDownload(apiBase, token, loadStreams, f)
      if (token && next === 'upload') stopLoad = startUpload(apiBase, token, loadStreams, f)
      phase = next
      emit()
    }

    control.onmessage = (ev: MessageEvent) => {
      const data = ev.data
      if (finished || !(data instanceof ArrayBuffer) || data.byteLength === 0) return
      const type = new Uint8Array(data)[0]
      const msg = decodeJSON(data) as Record<string, unknown> | null
      if (!msg || typeof msg !== 'object') return
      switch (type) {
        case MSG_PHASE:
          if (isPhase(msg.phase)) onPhase(msg.phase)
          break
        case MSG_PROGRESS: {
          if (!isPhase(msg.phase)) return
          phase = msg.phase
          // rtts holds only the RTTs matched since the previous progress message.
          // The protocol carries no phase per RTT, so each batch takes the
          // message's phase: just after a phase change, the last few RTTs of
          // the previous phase are labelled (and coloured) as the new one.
          const rtts = Array.isArray(msg.rtts) ? msg.rtts : []
          for (const rtt of rtts) {
            if (typeof rtt === 'number') points.push({ rtt, phase })
          }
          if (typeof msg.done === 'number') done = msg.done
          if (typeof msg.total === 'number') total = msg.total
          emit()
          break
        }
        case MSG_DONE:
          if (typeof msg.testId === 'string' && msg.testId) finish({ kind: 'done', testId: msg.testId })
          break
      }
    }

    void (async () => {
      try {
        await pc.setLocalDescription(await pc.createOffer())
        await waitForGathering(pc)
        if (finished) return
        const sdp = pc.localDescription?.sdp
        if (!sdp) throw new Error('no local description')
        startTimer = setTimeout(() => finish({ kind: 'error', message: MSG_UNREACHABLE }), START_TIMEOUT_MS)
        const res = await startTest(apiBase, { sdp, connType, load }, f, http.signal)
        clearTimeout(startTimer)
        if (finished) return
        token = res.loadToken ?? ''
        await pc.setRemoteDescription({ type: 'answer', sdp: res.sdp })
        if (finished || opened) return
        openTimer = setTimeout(() => finish({ kind: 'udp-blocked' }), openTimeoutMs)
      } catch (err) {
        if (err instanceof ApiError) finish({ kind: 'error', message: err.message })
        else if (err instanceof TypeError) finish({ kind: 'error', message: MSG_UNREACHABLE })
        else finish({ kind: 'error', message: MSG_FAILED })
      }
    })()
  })
}
