import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { api } from './api'
import { applyPrimary, DEFAULT_PRIMARY } from './theme'

interface Branding {
  panelName: string
  primary: string
  recaptchaSiteKey: string // set while the owner has reCAPTCHA on for the sign-in page
  reload: () => Promise<void>
}

const BrandingContext = createContext<Branding>({ panelName: 'KitePanel', primary: DEFAULT_PRIMARY, recaptchaSiteKey: '', reload: async () => {} })

export function BrandingProvider({ children }: { children: ReactNode }) {
  const [panelName, setName] = useState('KitePanel')
  const [primary, setPrimary] = useState(() => localStorage.getItem('kp-primary') || DEFAULT_PRIMARY)
  const [recaptchaSiteKey, setRecaptcha] = useState('')

  const reload = useCallback(async () => {
    try {
      const s = await api.get<{ panel_name: string; primary_color: string; recaptcha_site_key?: string }>('/settings/public')
      setName(s.panel_name)
      setPrimary(s.primary_color)
      setRecaptcha(s.recaptcha_site_key ?? '')
    } catch {
      /* keep defaults */
    }
  }, [])

  useEffect(() => {
    reload()
  }, [reload])

  useEffect(() => applyPrimary(primary), [primary])

  return <BrandingContext.Provider value={{ panelName, primary, recaptchaSiteKey, reload }}>{children}</BrandingContext.Provider>
}

export const useBranding = () => useContext(BrandingContext)
