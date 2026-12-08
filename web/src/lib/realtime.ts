import { useEffect, useSyncExternalStore } from 'react'
import type { Metrics } from './types'

// One WebSocket per tab. Keeps the latest metrics and a short history of the host
// for live charts, and lets components subscribe to other events (jobs, status).

export interface RtEvent {
  type: string
  data?: unknown
}

const HISTORY = 90 // samples (~3 min at 2s)

type Listener = () => void

class Realtime {
  private ws: WebSocket | null = null
  private retry = 1000
  private stopped = true
  private listeners = new Set<Listener>()
  private handlers = new Set<(e: RtEvent) => void>()
  latest: Metrics | null = null
  history: Metrics[] = []
  online: boolean | null = null // null: unknown until the first event
  connected = false
  version = 0

  start() {
    if (!this.stopped) return
    this.stopped = false
    this.connect()
  }

  stop() {
    this.stopped = true
    this.ws?.close()
    this.ws = null
  }

  private connect() {
    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/api/ws`)
    this.ws = ws
    ws.onopen = () => {
      this.retry = 1000
      this.connected = true
      this.bump()
    }
    ws.onmessage = (m) => {
      let ev: RtEvent
      try {
        ev = JSON.parse(m.data)
      } catch {
        return
      }
      this.handle(ev)
    }
    ws.onclose = () => {
      this.connected = false
      this.bump()
      if (this.stopped) return
      setTimeout(() => !this.stopped && this.connect(), this.retry)
      this.retry = Math.min(this.retry * 2, 30000)
    }
  }

  private handle(ev: RtEvent) {
    if (ev.type === 'metrics') {
      const m = ev.data as Metrics
      this.latest = m
      this.history = [...this.history.slice(-(HISTORY - 1)), m]
      this.online = true
    } else if (ev.type === 'server.online') {
      this.online = true
    } else if (ev.type === 'server.offline') {
      this.online = false
      this.latest = null
    }
    this.handlers.forEach((fn) => fn(ev))
    if (ev.type === 'metrics' || ev.type.startsWith('server.')) this.bump()
  }

  private bump() {
    this.version++
    this.listeners.forEach((l) => l())
  }

  subscribe = (l: Listener) => {
    this.listeners.add(l)
    return () => this.listeners.delete(l)
  }

  on(fn: (e: RtEvent) => void) {
    this.handlers.add(fn)
    return () => {
      this.handlers.delete(fn)
    }
  }
}

export const realtime = new Realtime()

/** Re-renders whenever metrics or server status change. */
export function useRealtime() {
  useSyncExternalStore(realtime.subscribe, () => realtime.version)
  return realtime
}

/** Calls fn for every realtime event (stable across renders when fn is memoised by caller). */
export function useRealtimeEvent(fn: (e: RtEvent) => void) {
  useEffect(() => realtime.on(fn), [fn])
}
