import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'

/** One open folder in Files: site '' is the first location the user may see. */
export interface FileTab {
  site: string
  path: string
}

interface TabState {
  tabs: FileTab[]
  active: number
}

const KEY = 'kp.files.tabs'
const MAX = 12

function load(): TabState {
  try {
    const s = JSON.parse(localStorage.getItem(KEY) ?? '') as TabState
    const tabs = (s.tabs ?? []).filter((t) => typeof t?.site === 'string' && typeof t?.path === 'string' && t.path.startsWith('/')).slice(0, MAX)
    if (tabs.length) return { tabs, active: Math.min(Math.max(0, s.active | 0), tabs.length - 1) }
  } catch {
    /* nothing saved yet */
  }
  return { tabs: [], active: 0 }
}

const same = (a: FileTab | undefined, b: FileTab) => !!a && a.site === b.site && a.path === b.path

export function tabParams(t: FileTab): URLSearchParams {
  const n = new URLSearchParams()
  if (t.site) n.set('site', t.site)
  if (t.path !== '/') n.set('path', t.path)
  return n
}

/**
 * Folder tabs for Files, kept in localStorage so they survive leaving the page. The URL holds the
 * active tab's folder: moving around (and back/forward) changes that tab, a link from another
 * page opens its folder in a tab, and /files without a folder reopens the last active tab.
 */
export function useFileTabs() {
  const [params, setParams] = useSearchParams()
  const [state, setState] = useState<TabState>(load)
  const cur: FileTab = { site: params.get('site') ?? '', path: params.get('path') || '/' }
  const linked = params.has('site') || params.has('path')
  const first = useRef(true)

  useEffect(() => {
    localStorage.setItem(KEY, JSON.stringify(state))
  }, [state])

  useEffect(() => {
    const opening = first.current
    first.current = false
    if (!linked && opening) {
      const last = state.tabs[state.active]
      if (last) {
        setParams(tabParams(last), { replace: true })
        return
      }
    }
    setState((s) => {
      if (same(s.tabs[s.active], cur)) return s
      if (!s.tabs.length) return { tabs: [cur], active: 0 }
      if (opening) {
        // Arrived from another page: show its folder in a tab of its own.
        const i = s.tabs.findIndex((t) => same(t, cur))
        if (i >= 0) return { ...s, active: i }
        const tabs = [...s.tabs, cur].slice(-MAX)
        return { tabs, active: tabs.length - 1 }
      }
      return { ...s, tabs: s.tabs.map((t, i) => (i === s.active ? cur : t)) }
    })
    // Only a change of folder matters here.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cur.site, cur.path])

  const activate = useCallback(
    (i: number) => {
      const t = state.tabs[i]
      if (!t) return
      setState((s) => ({ ...s, active: i }))
      setParams(tabParams(t))
    },
    [state.tabs, setParams],
  )

  const add = useCallback(() => {
    setState((s) => {
      const tabs = [...s.tabs, cur].slice(-MAX)
      return { tabs, active: tabs.length - 1 }
    })
  }, [cur.site, cur.path]) // eslint-disable-line react-hooks/exhaustive-deps

  const close = useCallback(
    (i: number) => {
      if (state.tabs.length <= 1) return
      const tabs = state.tabs.filter((_, j) => j !== i)
      const active = i < state.active ? state.active - 1 : Math.min(state.active, tabs.length - 1)
      setState({ tabs, active })
      if (i === state.active) setParams(tabParams(tabs[active]))
    },
    [state, setParams],
  )

  /** Drops tabs of locations that no longer exist (a deleted website). */
  const prune = useCallback((valid: (site: string) => boolean) => {
    setState((s) => {
      const tabs = s.tabs.filter((t) => valid(t.site))
      if (tabs.length === s.tabs.length) return s
      return { tabs, active: Math.min(s.active, Math.max(0, tabs.length - 1)) }
    })
  }, [])

  return { tabs: state.tabs, active: state.active, activate, add, close, prune }
}
