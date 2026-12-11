import type { RtEvent } from './realtime'
import { useLive, type LiveOptions } from './live'

// The panel copies new log lines into its WAF history within seconds of a block, then says so.
const wafActivity = (e: RtEvent) => e.type === 'waf.updated'

/** Keeps WAF data live: reloads when new blocks (or traffic) reached the WAF history. */
export function useWafLive(reload: () => unknown, o: Omit<LiveOptions, 'on'> = {}) {
  return useLive(reload, { on: wafActivity, minGap: 3000, ...o })
}
