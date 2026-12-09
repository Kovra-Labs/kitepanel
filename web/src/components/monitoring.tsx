import { useT } from '../lib/i18n'
import { useMemo, useState } from 'react'
import { useApi } from '../lib/hooks'
import { useRealtime } from '../lib/realtime'
import { bytes, clock, duration, fmtPct, pct, rate } from '../lib/format'
import type { MetricPoint, Server } from '../lib/types'
import { LineChart, type Point } from './charts'
import { Alert, Card, CardHeader, Segmented } from './ui'

type Range = 'live' | '1h' | '24h' | '7d' | '30d'
const S1 = 'var(--kp-series-1)'
const S2 = 'var(--kp-series-2)'
const P = 'var(--kp-primary)'

export function Monitoring({ server }: { server: Server }) {
  const rt = useRealtime()
  const tr = useT()
  const [range, setRange] = useState<Range>('live')
  const hist = useApi<MetricPoint[]>(range === 'live' ? null : `/server/metrics?range=${range}`)
  const m = rt.latest ?? (rt.online === false ? undefined : server.metrics)
  const live = rt.history

  const charts = useMemo(() => {
    if (range === 'live') {
      return {
        cpu: live.map<Point>((x) => ({ t: x.ts, v: [x.cpu] })),
        mem: live.map<Point>((x) => ({ t: x.ts, v: [pct(x.mem_used, x.mem_total)] })),
        net: live.map<Point>((x) => ({ t: x.ts, v: [x.net_rx, x.net_tx] })),
        io: live.map<Point>((x) => ({ t: x.ts, v: [x.disk_read, x.disk_write] })),
      }
    }
    const d = hist.data ?? []
    return {
      cpu: d.map<Point>((x) => ({ t: x.ts, v: [x.cpu] })),
      mem: d.map<Point>((x) => ({ t: x.ts, v: [x.mem] })),
      net: d.map<Point>((x) => ({ t: x.ts, v: [x.net_rx, x.net_tx] })),
      io: d.map<Point>((x) => ({ t: x.ts, v: [x.disk] })),
    }
    // rt.version re-renders the live charts
  }, [range, live, hist.data, rt.version])

  const xFmt = (t: number) =>
    range === '7d' || range === '30d'
      ? new Date(t * 1000).toLocaleDateString(document.documentElement.lang, { month: 'short', day: 'numeric' })
      : range === 'live'
        ? new Date(t * 1000).toLocaleTimeString(document.documentElement.lang, { hour: '2-digit', minute: '2-digit', second: '2-digit' })
        : clock(t)

  const stats = m
    ? [
        ['CPU', fmtPct(m.cpu), tr('{n} cores', { n: server.cpus })],
        [tr('Memory'), fmtPct(pct(m.mem_used, m.mem_total)), `${bytes(m.mem_used)} / ${bytes(m.mem_total)}`],
        [tr('Disk /'), fmtPct(pct(m.disk_used, m.disk_total)), `${bytes(m.disk_used)} / ${bytes(m.disk_total)}`],
        [tr('Load'), m.load[0].toFixed(2), `${m.load[1].toFixed(2)} · ${m.load[2].toFixed(2)}`],
        [tr('Swap'), m.swap_total ? fmtPct(pct(m.swap_used, m.swap_total)) : tr('off'), m.swap_total ? bytes(m.swap_total) : '-'],
        [tr('Uptime'), duration(m.uptime), tr('{n} processes', { n: m.procs })],
      ]
    : []

  return (
    <div className="space-y-6">
      {m ? (
        <div className="grid grid-cols-2 gap-4 md:grid-cols-3 xl:grid-cols-6">
          {stats.map(([label, value, sub]) => (
            <Card key={label} className="p-4">
              <div className="text-xs text-muted">{label}</div>
              <div className="mt-1 text-xl font-semibold tabular-nums">{value}</div>
              <div className="truncate text-xs text-subtle">{sub}</div>
            </Card>
          ))}
        </div>
      ) : (
        <Alert tone="warn">{tr('The server agent is offline. Live metrics resume when it reconnects; history is still available.')}</Alert>
      )}
      <div className="flex justify-end">
        <Segmented
          label={tr('Time range')}
          value={range}
          onChange={setRange}
          options={[
            { value: 'live', label: tr('Live') },
            { value: '1h', label: '1h' },
            { value: '24h', label: '24h' },
            { value: '7d', label: '7d' },
            { value: '30d', label: '30d' },
          ]}
        />
      </div>
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader title={tr('CPU usage')} />
          <div className="p-4">
            <LineChart title={tr('CPU usage')} series={[{ name: 'CPU', color: P }]} points={charts.cpu} yMax={100} yFormat={(v) => `${Math.round(v)}%`} xFormat={xFmt} height={170} />
          </div>
        </Card>
        <Card>
          <CardHeader title={tr('Memory usage')} />
          <div className="p-4">
            <LineChart title={tr('Memory usage')} series={[{ name: tr('Memory'), color: P }]} points={charts.mem} yMax={100} yFormat={(v) => `${Math.round(v)}%`} xFormat={xFmt} height={170} />
          </div>
        </Card>
        <Card>
          <CardHeader title={tr('Network traffic')} />
          <div className="p-4">
            <LineChart
              title={tr('Network traffic')}
              series={[
                { name: tr('Download'), color: S1 },
                { name: tr('Upload'), color: S2 },
              ]}
              points={charts.net}
              yFormat={rate}
              xFormat={xFmt}
              height={170}
            />
          </div>
        </Card>
        <Card>
          <CardHeader title={tr(range === 'live' ? 'Disk I/O' : 'Disk usage')} />
          <div className="p-4">
            {range === 'live' ? (
              <LineChart
                title={tr('Disk I/O')}
                series={[
                  { name: tr('Read'), color: S1 },
                  { name: tr('Write'), color: S2 },
                ]}
                points={charts.io}
                yFormat={rate}
                xFormat={xFmt}
                height={170}
              />
            ) : (
              <LineChart title={tr('Disk usage')} series={[{ name: tr('Disk'), color: P }]} points={charts.io} yMax={100} yFormat={(v) => `${Math.round(v)}%`} xFormat={xFmt} height={170} />
            )}
          </div>
        </Card>
      </div>
    </div>
  )
}

