import { createContext, useCallback, useContext, useEffect, useEffectEvent, useRef, useState } from 'react'
import { errorText, get } from './api.ts'
import type { Incident, Session, Settings, Target, VPS } from './types.ts'

export type Snapshot = {
  nodes: VPS[]
  targets: Target[]
  settings: Settings
  events: Incident[]
  active: Incident[]
}

export async function snapshot(signal: AbortSignal): Promise<Snapshot> {
  const [nodes, targets, settings, events] = await Promise.all([
    get<VPS[]>('/nodes', signal),
    get<Target[]>('/targets', signal),
    get<Settings>('/settings', signal),
    get<Incident[]>('/events?limit=100', signal),
  ])
  const active = events.length >= 100
    ? await get<Incident[]>('/events?active=true&limit=100', signal)
    : events.filter(e => !e.resolved_at)
  return { nodes, targets, settings, events, active }
}

interface ConsoleState extends Snapshot {
  session: Session
  revision: number
  dark: boolean
  connected: boolean
  refresh: () => void
  notify: (message: string) => void
}

export const ConsoleContext = createContext<ConsoleState | null>(null)

export function useConsole() {
  const state = useContext(ConsoleContext)
  if (!state) throw new Error('控制台未初始化')
  return state
}

export function useMutation() {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const lock = useRef(false)

  async function run(action: () => Promise<void>) {
    if (lock.current) return
    lock.current = true
    setError('')
    setBusy(true)
    try {
      await action()
    } catch (e) {
      setError(errorText(e))
    } finally {
      setBusy(false)
      lock.current = false
    }
  }

  return { busy, error, run }
}

type QueryResult<T> = { key: string; data?: T; error?: string }

// A change of selection invalidates old results immediately. A refresh of the
// same selection keeps its last good snapshot while one request is in flight.
export function useQuery<T>(key: string | null, revision: number, load: (signal: AbortSignal) => Promise<T>) {
  const [result, setResult] = useState<QueryResult<T> | null>(null)
  const [retry, setRetry] = useState(0)
  const start = useEffectEvent(load)
  const reload = useRef<() => void>(() => {})

  useEffect(() => {
    if (!key) return
    const controller = new AbortController()
    const { signal } = controller
    let busy = false
    let queued = false

    async function refresh() {
      if (busy) {
        queued = true
        return
      }
      do {
        busy = true
        queued = false
        try {
          const data = await start(signal)
          if (!signal.aborted) setResult({ key: key!, data })
        } catch (error) {
          if (!signal.aborted) {
            setResult(prev => ({
              key: key!, data: prev?.key === key ? prev.data : undefined, error: errorText(error),
            }))
          }
        } finally {
          busy = false
        }
      } while (queued && !signal.aborted)
    }

    reload.current = refresh
    return () => {
      reload.current = () => {}
      controller.abort()
    }
  }, [key])

  useEffect(() => { reload.current() }, [key, revision, retry])
  const reloadNow = useCallback(() => setRetry(n => n + 1), [])
  const visible = result?.key === key ? result : undefined
  return { data: visible?.data, error: visible?.error, loading: Boolean(key && !visible), reload: reloadNow }
}
