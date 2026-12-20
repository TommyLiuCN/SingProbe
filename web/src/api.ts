const base = '/api/v1'
export const sessionEvent = 'singprobe:session-ended'

export function errorText(error: unknown) {
  if (error instanceof DOMException && error.name === 'TimeoutError') return '请求超时，请稍后重试'
  if (error instanceof TypeError) return '连接控制端失败，请检查网络'
  if (error instanceof Error) return error.message
  return '请求失败，请稍后重试'
}

async function request(path: string, init: RequestInit = {}) {
  const timeout = AbortSignal.timeout(60_000)
  const response = await fetch(base + path, {
    ...init,
    credentials: 'same-origin',
    cache: 'no-store',
    redirect: 'error',
    signal: init.signal ? AbortSignal.any([init.signal, timeout]) : timeout,
  })
  if (response.ok) return response
  if (response.status === 401 && path !== '/login') {
    window.dispatchEvent(new Event(sessionEvent))
  }
  const detail: { error?: string } = await response.json().catch(() => ({}))
  throw new Error(detail.error || `请求失败 (HTTP ${response.status})`)
}

export async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await request(path, { signal })
  return response.json()
}

export async function write<T = void>(method: 'POST' | 'PUT' | 'DELETE', path: string, body: object = {}): Promise<T> {
  const response = await request(path, {
    method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  })
  if (response.status === 204) return undefined as T
  return response.json()
}

export async function download(query: string, format: 'csv' | 'json' | 'html', prefix: string) {
  const response = await request('/export?' + query + '&format=' + format)
  const objectURL = URL.createObjectURL(await response.blob())
  const link = document.createElement('a')
  link.href = objectURL
  link.download = prefix + '.' + format
  document.body.appendChild(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(objectURL), 10_000)
}

export function subscribe(refresh: () => void, status: (value: boolean) => void) {
  let stopped = false
  let socket: WebSocket | undefined
  let reconnect: number | undefined
  let backoff = 1000
  let pending: number | undefined
  let lastRefresh = Date.now()

  // Coalesce bursts of agent heartbeats. Snapshots, not WS payloads, are authoritative.
  function onRefresh() {
    if (stopped || document.hidden || pending) return
    pending = window.setTimeout(() => {
      pending = undefined
      lastRefresh = Date.now()
      refresh()
    }, Math.max(0, lastRefresh + 3000 - Date.now()))
  }

  function connect() {
    if (stopped) return
    socket = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + base + '/ws')
    socket.onopen = () => {
      if (stopped) return
      backoff = 1000
      status(true)
      onRefresh()
    }
    socket.onmessage = onRefresh
    socket.onclose = () => {
      if (stopped) return
      status(false)
      reconnect = window.setTimeout(connect, backoff)
      backoff = Math.min(30_000, backoff * 2)
    }
  }

  connect()
  const check = window.setInterval(onRefresh, 30_000)
  document.addEventListener('visibilitychange', onRefresh)
  return () => {
    stopped = true
    socket?.close()
    clearTimeout(pending)
    clearTimeout(reconnect)
    clearInterval(check)
    document.removeEventListener('visibilitychange', onRefresh)
  }
}
