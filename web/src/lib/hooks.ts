import { useCallback, useEffect, useRef, useState } from 'react'
import { api, errorMessage } from './api'

/** Loads a GET endpoint; `reload` refetches without clearing current data. */
export function useApi<T>(path: string | null) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(!!path)
  const seq = useRef(0)

  const reload = useCallback(async () => {
    if (!path) return
    const n = ++seq.current
    setLoading(true)
    try {
      const d = await api.get<T>(path)
      if (n === seq.current) {
        setData(d)
        setError(null)
      }
    } catch (e) {
      if (n === seq.current) setError(errorMessage(e))
    } finally {
      if (n === seq.current) setLoading(false)
    }
  }, [path])

  useEffect(() => {
    reload()
  }, [reload])

  return { data, setData, error, loading, reload }
}

export function useDocumentTitle(title: string, panelName = 'KitePanel') {
  useEffect(() => {
    document.title = title ? `${title} · ${panelName}` : panelName
  }, [title, panelName])
}

/** Calls reload every ms while busy is true (a fallback for missed realtime events). */
export function usePollWhile(busy: boolean, reload: () => void, ms = 4000) {
  useEffect(() => {
    if (!busy) return
    const id = setInterval(() => document.visibilityState === 'visible' && reload(), ms)
    return () => clearInterval(id)
  }, [busy, reload, ms])
}

/** Shows a field's error only once the user has left the field, not while typing. */
export function useTouched() {
  const [left, setLeft] = useState<ReadonlySet<string>>(new Set())
  return {
    show: (key: string, error: string) => (left.has(key) ? error : ''),
    blur: (key: string) => () => setLeft((s) => (s.has(key) ? s : new Set(s).add(key))),
  }
}
