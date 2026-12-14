// Busy-line load: parallel HTTP streams that keep the line saturated while
// the server measures ping. The server counts the bytes itself.

const RETRY_MS = 200
const UPLOAD_BYTES = 4 * 1024 * 1024
const RANDOM_SLICE = 64 * 1024 // crypto.getRandomValues fills at most 64 KB per call

let uploadBlob: Blob | null = null

// randomBlob is created once: random bytes so nothing on the path can
// compress the upload.
function randomBlob(): Blob {
  if (!uploadBlob) {
    const buf = new Uint8Array(UPLOAD_BYTES)
    for (let off = 0; off < buf.length; off += RANDOM_SLICE) {
      crypto.getRandomValues(buf.subarray(off, off + RANDOM_SLICE))
    }
    uploadBlob = new Blob([buf], { type: 'application/octet-stream' })
  }
  return uploadBlob
}

function sleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(done, ms)
    signal.addEventListener('abort', done, { once: true })
    function done() {
      clearTimeout(t)
      signal.removeEventListener('abort', done)
      resolve()
    }
  })
}

async function drain(res: Response): Promise<void> {
  const reader = res.body?.getReader()
  if (!reader) return
  for (;;) {
    const { done } = await reader.read()
    if (done) return
  }
}

// The server answers 403 for an unknown token (the test is over) and 409
// outside the matching phase or above the stream limit: retrying won't help.
const isFinal = (status: number) => status === 403 || status === 409

// loop runs one request after another until stopped or told to give up.
// once performs one request and returns its status.
function loop(signal: AbortSignal, once: () => Promise<number>) {
  void (async () => {
    while (!signal.aborted) {
      try {
        const status = await once()
        if (isFinal(status)) return
        if (status >= 400) await sleep(RETRY_MS, signal)
      } catch {
        if (signal.aborted) return
        await sleep(RETRY_MS, signal)
      }
    }
  })()
}

export function startDownload(apiBase: string, token: string, streams: number, f: typeof fetch = fetch): () => void {
  const ctrl = new AbortController()
  const url = `${apiBase}/api/load/down?token=${encodeURIComponent(token)}`
  for (let i = 0; i < streams; i++) {
    loop(ctrl.signal, async () => {
      const res = await f(url, { cache: 'no-store', signal: ctrl.signal })
      if (res.ok) await drain(res)
      else await res.body?.cancel()
      return res.status
    })
  }
  return () => ctrl.abort()
}

export function startUpload(apiBase: string, token: string, streams: number, f: typeof fetch = fetch): () => void {
  const ctrl = new AbortController()
  const url = `${apiBase}/api/load/up?token=${encodeURIComponent(token)}`
  const body = randomBlob()
  for (let i = 0; i < streams; i++) {
    loop(ctrl.signal, async () => {
      const res = await f(url, {
        method: 'POST',
        headers: { 'Content-Type': 'application/octet-stream' },
        body,
        signal: ctrl.signal,
      })
      await res.body?.cancel()
      return res.status
    })
  }
  return () => ctrl.abort()
}
