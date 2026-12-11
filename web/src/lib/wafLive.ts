import type { RtEvent } from './realtime'
import { useLive, type LiveOptions } from './live'

const wafActivity = (e: RtEvent) => {
  if (e.type !== 'waf.live') return false
  const d = e.data as { events?: unknown[]; dropped?: number }
  return !!(d.events?.length || d.dropped)
}

/** Keeps WAF data live: reloads when the agent reports newly blocked requests. */
export function useWafLive(reload: () => unknown, o: Omit<LiveOptions, 'on'> = {}) {
  return useLive(reload, { on: wafActivity, minGap: 3000, ...o })
}
