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
