import { createContext, Fragment, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

/** Lightweight i18n: English text is the key; other languages map it to a translation. */
export type Lang = 'en' | 'id'
export const languages: { id: Lang; label: string }[] = [
  { id: 'en', label: 'English' },
  { id: 'id', label: 'Bahasa Indonesia' },
]

type Dict = Record<string, string>
type Vars = Record<string, string | number | null | undefined>
const KEY = 'kp-lang'

function initialLang(): Lang {
  const v = localStorage.getItem(KEY)
  return v === 'id' ? 'id' : 'en' // default English
}

function fill(s: string, vars?: Vars) {
  return vars ? s.replace(/\{(\w+)\}/g, (m, k: string) => (k in vars ? String(vars[k] ?? '') : m)) : s
}

let current: Dict | null = null

/** Translate outside components (helpers, error messages). The tree remounts on a language change. */
export function tt(s: string, vars?: Vars) {
  return fill(current?.[s] ?? s, vars)
}

/** Translate a label that may be a string or other React content. */
export function tn<T>(x: T): T | string {
  return typeof x === 'string' ? tt(x) : x
}

const I18nContext = createContext<{ lang: Lang; setLang: (l: Lang) => void; t: (s: string, vars?: Vars) => string }>({
  lang: 'en',
  setLang: () => {},
  t: fill,
})

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(initialLang)
  const [dict, setDict] = useState<Dict | null>(null)
  useEffect(() => {
    document.documentElement.lang = lang
    if (lang === 'en') {
      current = null
      setDict(null)
      return
    }
    let live = true
    // Loaded on demand so English users download nothing extra.
    import('../locales/id').then((m) => {
      if (!live) return
      current = m.default
      setDict(m.default)
    })
    return () => {
      live = false
    }
  }, [lang])
  const setLang = useCallback((l: Lang) => {
    localStorage.setItem(KEY, l)
    setLangState(l)
  }, [])
  const t = useCallback((s: string, vars?: Vars) => fill(dict?.[s] ?? s, vars), [dict])
  const value = useMemo(() => ({ lang, setLang, t }), [lang, setLang, t])
  // Remount once the dictionary is ready so every helper re-reads it.
  return (
    <I18nContext.Provider value={value}>
      <Fragment key={dict ? lang : 'en'}>{children}</Fragment>
    </I18nContext.Provider>
  )
}

export const useI18n = () => useContext(I18nContext)
export const useT = () => useContext(I18nContext).t
