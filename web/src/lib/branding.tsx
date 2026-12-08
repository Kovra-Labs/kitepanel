import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { api } from './api'
import { applyPrimary, DEFAULT_PRIMARY } from './theme'

interface Branding {
  panelName: string
  primary: string
  reload: () => Promise<void>
}

const BrandingContext = createContext<Branding>({ panelName: 'KitePanel', primary: DEFAULT_PRIMARY, reload: async () => {} })

export function BrandingProvider({ children }: { children: ReactNode }) {
  const [panelName, setName] = useState('KitePanel')
  const [primary, setPrimary] = useState(() => localStorage.getItem('kp-primary') || DEFAULT_PRIMARY)

  const reload = useCallback(async () => {
    try {
      const s = await api.get<{ panel_name: string; primary_color: string }>('/settings/public')
      setName(s.panel_name)
      setPrimary(s.primary_color)
    } catch {
      /* keep defaults */
    }
  }, [])

  useEffect(() => {
    reload()
  }, [reload])

  useEffect(() => applyPrimary(primary), [primary])

  return <BrandingContext.Provider value={{ panelName, primary, reload }}>{children}</BrandingContext.Provider>
}

export const useBranding = () => useContext(BrandingContext)
