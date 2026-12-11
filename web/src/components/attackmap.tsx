import { useCallback, useEffect, useRef, useState } from 'react'
import { Ban, FlaskConical } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useApi } from '../lib/hooks'
import { useRealtimeEvent, type RtEvent } from '../lib/realtime'
import { ruleColor, ruleGroups, ruleLabels } from '../lib/waf'
import { tt, useT } from '../lib/i18n'
import { Alert, Badge, Button, Card, CardHeader, Checkbox, IconButton, Select, cx, useToast } from './ui'
import { WorldMap, countryName, countryPoint, flag } from './worldmap'

// Live attack map: the agent streams what the WAF logs every 2 seconds ("waf.live"),
// each event is drawn as an arc from its country to the server.

interface LiveEvent {
  t: number
  ip: string
  country?: string
  site: string
  rule: string
  method: string
  path: string
  status: number
  test?: boolean
}

interface FeedItem extends LiveEvent {
  id: number
}

interface Arc {
  id: number
  from: [number, number] | null
  color: string
  delay: number // ms
}

const FEED = 60 // rows kept in the feed
const MAX_ARCS = 60 // drawn at once; the rest only count
const ARC_MS = 1800
const BATCH_MS = 2000 // the agent's send interval: arcs of a batch spread over it

const reducedMotion = () => window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false

function arcPath(a: [number, number], b: [number, number]) {
  const [x1, y1] = a
  const [x2, y2] = b
  const d = Math.hypot(x2 - x1, y2 - y1)
  // Control point lifted above the middle: longer trips arc higher.
  const cx = (x1 + x2) / 2
  const cy = Math.min(y1, y2) - Math.min(d * 0.35, 140)
  return `M${x1.toFixed(1)},${y1.toFixed(1)} Q${cx.toFixed(1)},${cy.toFixed(1)} ${x2.toFixed(1)},${y2.toFixed(1)}`
}

const time = (t: number) => new Date(t * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })

export function LiveAttackMap({ counts, block }: { counts: Record<string, number>; block: (ip: string) => void }) {
  const t = useT()
  const where = useApi<{ country: string; geo: boolean }>('/waf/live')
  const server = where.data?.country ? countryPoint(where.data.country) : null
  const [live, setLive] = useState(true)
  const [feed, setFeed] = useState<FeedItem[]>([])
  const [arcs, setArcs] = useState<Arc[]>([])
  const [extra, setExtra] = useState<Record<string, number>>({})
  const [total, setTotal] = useState(0)
  const [perMin, setPerMin] = useState(0)
  const seq = useRef(0)
  const minute = useRef<{ at: number; n: number }[]>([])

  // New stats include what was added live: start over.
  useEffect(() => setExtra({}), [counts])

  const onEvent = useCallback(
    (e: RtEvent) => {
      if (e.type !== 'waf.live' || !live) return
      const batch = e.data as { events: LiveEvent[]; dropped?: number }
      const evs = batch.events ?? []
      const n = evs.length + (batch.dropped ?? 0)
      const now = Date.now()
      minute.current = [...minute.current.filter((m) => m.at > now - 60_000), { at: now, n }]
      setPerMin(minute.current.reduce((s, m) => s + m.n, 0))
      setTotal((v) => v + n)
      setFeed((f) => [...evs.map((ev) => ({ ...ev, id: ++seq.current })).reverse(), ...f].slice(0, FEED))
      setExtra((x) => {
        const y = { ...x }
        for (const ev of evs) if (ev.country) y[ev.country] = (y[ev.country] ?? 0) + 1
        return y
      })
      if (reducedMotion() || document.hidden || !evs.length) return
      const step = BATCH_MS / evs.length
      const fresh: Arc[] = evs.map((ev, i) => ({
        id: ++seq.current,
        from: ev.country && !ev.test ? countryPoint(ev.country) : null,
        color: ev.test ? 'var(--kp-primary)' : ruleColor(ev.rule),
        delay: Math.round(i * step),
      }))
      setArcs((a) => [...a, ...fresh].slice(-MAX_ARCS))
      const ids = new Set(fresh.map((a) => a.id))
      setTimeout(() => setArcs((a) => a.filter((x) => !ids.has(x.id))), BATCH_MS + ARC_MS + 100)
    },
    [live],
  )
  useRealtimeEvent(onEvent)

  const merged = { ...counts }
  for (const [cc, n] of Object.entries(extra)) merged[cc] = (merged[cc] ?? 0) + n

  const overlay = (
    <>
      {arcs.map((a) => {
        const style = { '--c': a.color, '--d': `${a.delay}ms` } as React.CSSProperties
        const hitDelay = { ...style, '--d': `${a.delay + ARC_MS / 2}ms` } as React.CSSProperties
        return (
          <g key={a.id}>
            {a.from && <circle cx={a.from[0]} cy={a.from[1]} r={9} className="kp-arc-ring" style={style} />}
            {a.from && server && <path d={arcPath(a.from, server)} pathLength={1} className="kp-arc-line" style={style} />}
            {server && <circle cx={server[0]} cy={server[1]} r={14} className="kp-arc-ring" style={a.from ? hitDelay : style} />}
          </g>
        )
      })}
      {server && (
        <g>
          <circle cx={server[0]} cy={server[1]} r={12} fill="none" stroke="var(--kp-fg)" strokeWidth={1} className="kp-server-ping" />
          <circle cx={server[0]} cy={server[1]} r={3.5} fill="var(--kp-fg)" stroke="var(--kp-surface)" strokeWidth={1.5} />
          <text x={server[0]} y={server[1] - 9} textAnchor="middle" fontSize={11} fontWeight={600} fill="var(--kp-fg)" stroke="var(--kp-surface)" strokeWidth={3} paintOrder="stroke">
            {t('Your server')}
          </text>
        </g>
      )}
    </>
  )

  return (
    <div className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
      <Card>
        <CardHeader
          title={t('Live attacks')}
          description={t('Each blocked request flies from its country to your server as it happens.')}
          actions={<Checkbox label={t('Live')} checked={live} onChange={(e) => setLive(e.target.checked)} />}
        />
        <div className="p-5">
          <div className="mb-4 flex flex-wrap items-center gap-x-6 gap-y-2 text-[13px]">
            <span className="flex items-center gap-2">
              <span className={cx('size-2 rounded-full', live ? 'animate-pulse bg-ok' : 'bg-subtle')} aria-hidden />
              <span className="font-medium">{live ? t('Live') : t('Paused')}</span>
            </span>
            <span className="text-muted">
              {t('Last minute')}: <span className="font-semibold text-fg tabular-nums">{perMin.toLocaleString()}</span>
            </span>
            <span className="text-muted">
              {t('Since you opened this page')}: <span className="font-semibold text-fg tabular-nums">{total.toLocaleString()}</span>
            </span>
          </div>
          <ul className="mb-3 flex flex-wrap gap-x-4 gap-y-1.5 text-xs text-muted" aria-label={t('Legend')}>
            {ruleGroups.map((g) => (
              <li key={g.key} className="flex items-center gap-1.5">
                <span className="h-0.5 w-4 rounded-full" style={{ background: g.color }} aria-hidden />
                {t(g.label)}
              </li>
            ))}
            <li className="flex items-center gap-1.5">
              <span className="h-0.5 w-4 rounded-full bg-primary" aria-hidden />
              {t('WAF test')}
            </li>
          </ul>
          <WorldMap counts={merged} overlay={overlay} />
          {where.data && !server && (
            <p className="mt-3 text-xs text-muted">
              {where.data.geo ? t("Your server's location is unknown, so attacks are shown where they come from only.") : t('Attack origins appear once the country database is ready.')}
            </p>
          )}
        </div>
      </Card>
      {/* Wide screens: as tall as the map card, scrolling inside. */}
      <div className="xl:relative">
        <Card className="flex max-h-[480px] flex-col xl:absolute xl:inset-0 xl:max-h-none">
          <CardHeader title={t('Live feed')} description={t('Newest first')} />
          {feed.length === 0 ? (
            <p className="px-5 py-10 text-center text-[13px] text-muted">{live ? t('Waiting for attacks… Blocked requests appear here as they happen.') : t('Paused: turn on Live to follow new events.')}</p>
          ) : (
            <ul className="min-h-0 flex-1 divide-y divide-border overflow-y-auto">
              {feed.map((e) => (
                <li key={e.id} className="flex items-start gap-3 px-5 py-2.5">
                  <span className="mt-1.5 size-2 shrink-0 rounded-full" style={{ background: e.test ? 'var(--kp-primary)' : ruleColor(e.rule) }} aria-hidden />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1.5 text-[13px] font-medium">
                      {tt(ruleLabels[e.rule]) ?? e.rule}
                      {e.test && <Badge tone="primary">{t('Test')}</Badge>}
                    </div>
                    <div className="truncate font-mono text-xs text-muted" title={`${e.method} ${e.path}`}>
                      {e.method} {e.path}
                    </div>
                    <div className="mt-0.5 truncate text-xs text-subtle">
                      {e.country && <span title={countryName(e.country)}>{flag(e.country)} </span>}
                      <span className="font-mono">{e.ip}</span> → {e.site}
                    </div>
                  </div>
                  <div className="flex shrink-0 flex-col items-end gap-1">
                    <span className="text-xs text-subtle tabular-nums">{time(e.t)}</span>
                    {!e.test && (
                      <IconButton label={t('Block {ip}', { ip: e.ip })} className="size-6" onClick={() => block(e.ip)}>
                        <Ban className="size-3.5" />
                      </IconButton>
                    )}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </Card>
      </div>
    </div>
  )
}

/* ---------- WAF test ---------- */

interface Probe {
  rule: string
  method: string
  path: string
  enabled: boolean
  status: number
  logged: string
  error?: string
}

interface TestResult {
  site: string
  mode: 'block' | 'log'
  scheme: string
  allowlisted: boolean
  probes: Probe[]
}

type Tone = 'neutral' | 'primary' | 'ok' | 'warn' | 'danger'

function verdict(p: Probe, mode: string): { tone: Tone; label: string } {
  if (p.error || !p.status) return { tone: 'neutral', label: 'No answer' }
  if (!p.rule) return p.logged ? { tone: 'warn', label: 'Flagged: possible false positive' } : { tone: 'ok', label: 'Let through' }
  if (!p.enabled) return { tone: 'neutral', label: 'Off for this website' }
  if (p.logged && mode === 'log') return { tone: 'primary', label: 'Detected (log only)' }
  if (p.logged) return { tone: 'ok', label: 'Blocked' }
  return { tone: 'danger', label: 'Got through' }
}

export function WafTest({ sites }: { sites: { id: string; domain: string }[] }) {
  const t = useT()
  const toast = useToast()
  const [site, setSite] = useState('')
  const [busy, setBusy] = useState(false)
  const [res, setRes] = useState<TestResult | null>(null)
  const chosen = sites.some((s) => s.id === site) ? site : (sites[0]?.id ?? '')

  const run = async () => {
    setBusy(true)
    setRes(null)
    try {
      setRes(await api.post<TestResult>('/waf/test', { site_id: chosen }))
    } catch (e) {
      toast('danger', errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  const attacks = res?.probes.filter((p) => p.rule && p.enabled) ?? []
  const stopped = attacks.filter((p) => p.logged).length
  return (
    <Card>
      <CardHeader title={t('Test the WAF')} description={t('Sends a normal request and 5 harmless attack samples from your server to a website, then checks what the WAF caught.')} />
      <div className="space-y-4 p-5">
        {sites.length === 0 ? (
          <p className="text-[13px] text-muted">{t('Turn on the WAF for a website first.')}</p>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <Select aria-label={t('Website')} className="w-full sm:w-64" value={chosen} onChange={(e) => setSite(e.target.value)}>
              {sites.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.domain}
                </option>
              ))}
            </Select>
            <Button loading={busy} onClick={run} icon={<FlaskConical className="size-4" />}>
              {t('Run test')}
            </Button>
          </div>
        )}
        {res && (
          <>
            {res.allowlisted && <Alert tone="warn">{t('127.0.0.1 is on the allow list, so the WAF lets these test requests through.')}</Alert>}
            <p className="text-[13px]">
              <span className="font-semibold">{t('{stopped} of {total} attacks caught', { stopped, total: attacks.length })}</span>
              <span className="text-muted"> · {t('sent over {scheme} to 127.0.0.1', { scheme: res.scheme.toUpperCase() })}</span>
            </p>
            <ul className="divide-y divide-border rounded-lg border border-border">
              {res.probes.map((p, i) => {
                const v = verdict(p, res.mode)
                return (
                  <li key={i} className="flex items-center gap-3 px-3 py-2">
                    <div className="min-w-0 flex-1">
                      <div className="text-[13px] font-medium">{p.rule ? (tt(ruleLabels[p.rule]) ?? p.rule) : t('Normal request')}</div>
                      <div className="truncate font-mono text-xs text-muted" title={p.path}>
                        {p.method} {p.path}
                      </div>
                    </div>
                    <span className="font-mono text-xs text-subtle tabular-nums">{p.status || '—'}</span>
                    <Badge tone={v.tone}>{t(v.label)}</Badge>
                  </li>
                )
              })}
            </ul>
            <p className="text-xs text-muted">{t('The samples appear on the map and in Events as coming from 127.0.0.1. Your server is never banned for them.')}</p>
          </>
        )}
      </div>
    </Card>
  )
}
