import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { api } from './api'
import { applyPrimary, DEFAULT_PRIMARY } from './theme'

export const DEFAULT_PANEL_NAME = 'KitePanel'

interface Branding {
  panelName: string
  logo: string // version of the custom logo; '' = the built-in logo
  logoUrl: string
  primary: string
  recaptchaSiteKey: string // set while the owner has reCAPTCHA on for the sign-in page
  reload: () => Promise<void>
}

export const logoUrl = (v: string) => (v ? `/api/settings/logo?v=${encodeURIComponent(v)}` : '')

const BrandingContext = createContext<Branding>({ panelName: DEFAULT_PANEL_NAME, logo: '', logoUrl: '', primary: DEFAULT_PRIMARY, recaptchaSiteKey: '', reload: async () => {} })

// Last known name and logo, so a reload does not flash the defaults first.
const remembered = (k: string, fallback: string) => {
  try {
    return localStorage.getItem(k) || fallback
  } catch {
    return fallback
  }
}

const DEFAULT_ICONS = new Map<HTMLLinkElement, string>()

/** Shows the custom logo as the browser tab icon, or the built-in icons again. */
function applyFavicon(url: string) {
  document.querySelectorAll<HTMLLinkElement>('link[rel="icon"], link[rel="apple-touch-icon"]').forEach((l) => {
    if (!DEFAULT_ICONS.has(l)) DEFAULT_ICONS.set(l, l.href)
    l.href = url || DEFAULT_ICONS.get(l) || l.href
    if (l.rel === 'icon') l.type = url ? '' : 'image/png'
  })
}

export function BrandingProvider({ children }: { children: ReactNode }) {
  const [panelName, setName] = useState(() => remembered('kp-name', DEFAULT_PANEL_NAME))
  const [logo, setLogo] = useState(() => remembered('kp-logo', ''))
  const [primary, setPrimary] = useState(() => localStorage.getItem('kp-primary') || DEFAULT_PRIMARY)
  const [recaptchaSiteKey, setRecaptcha] = useState('')

  const reload = useCallback(async () => {
    try {
      const s = await api.get<{ panel_name: string; primary_color: string; logo?: string; recaptcha_site_key?: string }>('/settings/public')
      setName(s.panel_name || DEFAULT_PANEL_NAME)
      setLogo(s.logo ?? '')
      setPrimary(s.primary_color)
      setRecaptcha(s.recaptcha_site_key ?? '')
      localStorage.setItem('kp-name', s.panel_name || DEFAULT_PANEL_NAME)
      localStorage.setItem('kp-logo', s.logo ?? '')
    } catch {
      /* keep defaults */
    }
  }, [])

  useEffect(() => {
    reload()
  }, [reload])

  useEffect(() => applyPrimary(primary), [primary])
  useEffect(() => applyFavicon(logoUrl(logo)), [logo])

  return (
    <BrandingContext.Provider value={{ panelName, logo, logoUrl: logoUrl(logo), primary, recaptchaSiteKey, reload }}>{children}</BrandingContext.Provider>
  )
}

export const useBranding = () => useContext(BrandingContext)
