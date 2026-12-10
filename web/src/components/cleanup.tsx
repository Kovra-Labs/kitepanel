import { useCallback, useEffect, useRef, useState } from 'react'
import { BrushCleaning, CheckCircle2, Loader2, RefreshCw, XCircle } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { ago, bytes } from '../lib/format'
import { useRealtimeEvent, type RtEvent } from '../lib/realtime'
import { useT } from '../lib/i18n'
import { Alert, Button, Field, IconButton, Input, Modal, cx, useToast } from './ui'

interface Item {
  id: string
  bytes: number
  count?: number
  detail?: string
  error?: string
  skip?: boolean
}

interface Report {
  job_id: string
  scan: boolean
  running: boolean
  started_at: number
  finished_at?: number
  keep_backups: number
  log_mb: number
  items: Item[]
  error?: string
}

const ITEMS: { id: string; label: string; hint: string; safe: boolean }[] = [
  { id: 'packages', label: 'Package cache & unused packages', hint: 'Downloaded package files and packages nothing needs any more (apt autoremove), old kernels included.', safe: true },
  { id: 'journal', label: 'Old system journal', hint: 'Journal files older than 7 days.', safe: true },
  { id: 'logs', label: 'Rotated system logs', hint: 'Old logs in /var/log such as syslog.1 and *.gz. Website statistics history is kept.', safe: true },
  { id: 'tmp', label: 'Temporary files', hint: 'Files in /tmp and /var/tmp untouched for 10 days.', safe: true },
  { id: 'crash', label: 'Crash reports and core dumps', hint: 'Files in /var/crash and systemd core dumps.', safe: true },
  { id: 'docker', label: 'Docker leftovers', hint: 'Stopped containers, images no container uses, unused networks and build cache. Volumes (data) are kept.', safe: false },
  { id: 'backups', label: 'Old backups', hint: 'Keeps the newest {n} backups of each website, database and full server backup.', safe: false },
  { id: 'sitelogs', label: 'Large website logs', hint: 'Empties website access, error, app and WAF logs larger than {n} MB. Today\'s statistics of those websites start again.', safe: false },
]

const FRESH = 10 * 60 // seconds a scan stays valid

function CleanPanel() {
  const t = useT()
  const toast = useToast()
  const [report, setReport] = useState<Report | null>(null)
  const [scan, setScan] = useState<Report | null>(null) // newest finished scan
  const [picked, setPicked] = useState<Set<string>>(() => new Set(ITEMS.filter((i) => i.safe).map((i) => i.id)))
  const [keep, setKeep] = useState(3)
  const [logMB, setLogMB] = useState(100)
  const [confirm, setConfirm] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const box = useRef<HTMLPreElement>(null)
  const autoScanned = useRef(false)
  // Set when the user starts a clean, so its end (not a scan) is announced once.
  const asked = useRef(false)

  const start = useCallback(
    async (isScan: boolean, items: string[] = []) => {
      setBusy(true)
      setError('')
      setLines([])
      asked.current = !isScan
      try {
        const r = await api.post<{ report: Report }>('/clean', { scan: isScan, items, keep_backups: keep, log_mb: logMB })
        setReport(r.report)
      } catch (e) {
        setError(errorMessage(e))
        toast('danger', errorMessage(e))
        asked.current = false
      } finally {
        setBusy(false)
      }
    },
    [keep, logMB],
  )

  const load = useCallback(async () => {
    try {
      const r = (await api.get<{ report: Report | null }>('/clean')).report
      setReport(r)
      if (r && !r.running) setScan(r.scan && !r.error ? r : null) // sizes are stale after a clean
      return r
    } catch (e) {
      setError(errorMessage(e))
      return null
    }
  }, [])

  useEffect(() => {
    if (!report || report.running || !asked.current) return
    asked.current = false
    if (report.error) toast('danger', report.error)
    else toast('ok', t('Clean up finished'))
  }, [report, toast, t])

  const startRef = useRef(start)
  startRef.current = start

  // Opens with a fresh scan unless one finished in the last few minutes.
  useEffect(() => {
    load().then((r) => {
      if (autoScanned.current) return
      autoScanned.current = true
      if (r?.running) return
      if (r?.scan && !r.error && r.finished_at && Date.now() / 1000 - r.finished_at < FRESH) {
        setKeep(r.keep_backups)
        setLogMB(r.log_mb)
        return
      }
      void startRef.current(true)
    })
  }, [load])

  useEffect(() => {
    if (!report?.running) return
    const id = setInterval(load, 2000)
    return () => clearInterval(id)
  }, [report?.running, load])

  useRealtimeEvent(
    useCallback(
      (e: RtEvent) => {
        const d = (e.data ?? {}) as { job_id?: string; line?: string; id?: string }
        if (!report?.job_id) return
        if (e.type === 'job.log' && d.job_id === report.job_id && d.line !== undefined) setLines((l) => [...l.slice(-2000), d.line!])
        if (e.type === 'job.done' && d.id === report.job_id) void load()
      },
      [report?.job_id, load],
    ),
  )

  useEffect(() => {
    const el = box.current
    if (el) el.scrollTop = el.scrollHeight
  }, [lines])

  const sizes = new Map((scan?.items ?? []).map((i) => [i.id, i]))
  const running = !!report?.running
  const cleaning = running && !report?.scan
  const result = report && !report.scan && !report.running ? report : null
  const chosen = ITEMS.filter((i) => picked.has(i.id) && !sizes.get(i.id)?.skip)
  const total = chosen.reduce((n, i) => n + (sizes.get(i.id)?.bytes ?? 0), 0)
  const stale = !!scan && (scan.keep_backups !== keep || scan.log_mb !== logMB)
  const hint = (h: string, id: string) => t(h, { n: id === 'backups' ? keep : logMB })

  const toggle = (id: string) =>
    setPicked((p) => {
      const n = new Set(p)
      if (n.has(id)) n.delete(id)
      else n.add(id)
      return n
    })

  return (
    <div className="space-y-4">
      {error && <Alert tone="danger">{t(error)}</Alert>}
      {report?.error && !running && <Alert tone="danger">{t('The clean-up stopped: {error}', { error: t(report.error) })}</Alert>}

      {result && !result.error && (
        <Alert tone={result.items.some((i) => i.error) ? 'warn' : 'ok'}>
          {t('Freed {size}.', { size: bytes(result.items.reduce((n, i) => n + i.bytes, 0)) })} {result.finished_at && <span className="text-xs opacity-80">{ago(result.finished_at)}</span>}
        </Alert>
      )}

      <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border">
        {ITEMS.map((it) => {
          const s = sizes.get(it.id)
          const done = result?.items.find((x) => x.id === it.id)
          const disabled = running || !!s?.skip
          return (
            <li key={it.id}>
              <label className={cx('flex items-start gap-3 px-3 py-2.5', disabled ? 'opacity-60' : 'cursor-pointer hover:bg-surface-2')}>
                <input type="checkbox" className="mt-0.5 size-4 shrink-0 accent-[var(--kp-primary)]" checked={picked.has(it.id) && !s?.skip} disabled={disabled} onChange={() => toggle(it.id)} />
                <span className="min-w-0 flex-1">
                  <span className="flex flex-wrap items-baseline gap-x-2">
                    <span className="text-sm font-medium">{t(it.label)}</span>
                    {!it.safe && <span className="text-xs text-warn-text">{t('removes data')}</span>}
                  </span>
                  <span className="block text-xs text-muted">{hint(it.hint, it.id)}</span>
                  {s?.detail && <span className="mt-0.5 block truncate font-mono text-[11px] text-subtle">{s.detail}</span>}
                  {(s?.error || done?.error) && <span className="block text-xs text-danger-text">{t(done?.error ?? s?.error ?? '')}</span>}
                </span>
                <span className="shrink-0 text-right text-sm tabular-nums">
                  {done ? (
                    <span className="inline-flex items-center gap-1 text-ok-text">
                      <CheckCircle2 className="size-3.5" aria-hidden /> {bytes(done.bytes)}
                    </span>
                  ) : s?.skip ? (
                    <span className="text-xs text-subtle">{t('not installed')}</span>
                  ) : s ? (
                    <>
                      <span className={s.bytes ? 'font-medium' : 'text-subtle'}>{bytes(s.bytes)}</span>
                      {!!s.count && <span className="block text-[11px] text-subtle">{t('{n} items', { n: s.count })}</span>}
                    </>
                  ) : running ? (
                    <Loader2 className="size-4 animate-spin text-subtle" aria-label={t('Loading')} />
                  ) : (
                    <span className="text-subtle">-</span>
                  )}
                </span>
              </label>
            </li>
          )
        })}
      </ul>

      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t('Backups to keep per target')}>
          <Input type="number" min={1} max={100} value={keep} disabled={running} onChange={(e) => setKeep(Math.min(100, Math.max(1, Number(e.target.value) || 1)))} />
        </Field>
        <Field label={t('Empty website logs larger than (MB)')}>
          <Input type="number" min={1} max={100000} value={logMB} disabled={running} onChange={(e) => setLogMB(Math.min(100000, Math.max(1, Number(e.target.value) || 1)))} />
        </Field>
      </div>
      {stale && <p className="text-xs text-warn-text">{t('Scan again to update the sizes for these limits.')}</p>}

      {(cleaning || lines.length > 0) && (
        <pre ref={box} role="log" aria-live="polite" className="h-48 overflow-auto rounded-lg bg-term p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap text-term-fg">
          {lines.join('\n') || t('Waiting for output…')}
          {running && <span className="animate-pulse">▍</span>}
        </pre>
      )}

      {confirm ? (
        <div className="flex flex-col gap-3 rounded-lg bg-surface-2 p-3 text-[13px] sm:flex-row sm:items-center sm:justify-between">
          <span className={chosen.some((i) => !i.safe) ? 'text-danger-text' : 'text-muted'}>
            {t('Delete {size} in {n} categories? This cannot be undone.', { size: bytes(total), n: chosen.length })}
          </span>
          <div className="flex shrink-0 gap-2">
            <Button size="sm" variant="secondary" onClick={() => setConfirm(false)}>
              {t('Cancel')}
            </Button>
            <Button
              size="sm"
              variant={chosen.some((i) => !i.safe) ? 'danger' : 'primary'}
              loading={busy}
              onClick={async () => {
                await start(
                  false,
                  chosen.map((i) => i.id),
                )
                setConfirm(false)
              }}
            >
              {t('Clean now')}
            </Button>
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-3 border-t border-border pt-4 sm:flex-row sm:items-center sm:justify-between">
          <span className="text-[13px] text-muted">
            {running ? (
              <span className="flex items-center gap-2">
                <Loader2 className="size-4 animate-spin" aria-hidden /> {report?.scan ? t('Measuring…') : t('Cleaning…')}
              </span>
            ) : (
              scan && t('{size} can be freed', { size: bytes(total) })
            )}
          </span>
          <div className="flex gap-2">
            <Button variant="secondary" icon={<RefreshCw className="size-4" />} loading={busy && !confirm} disabled={running} onClick={() => start(true)}>
              {t('Scan again')}
            </Button>
            <Button icon={<BrushCleaning className="size-4" />} disabled={running || !scan || stale || chosen.length === 0} onClick={() => setConfirm(true)}>
              {t('Clean selected')}
            </Button>
          </div>
        </div>
      )}
      {result?.items.some((i) => i.error) && (
        <p className="flex items-center gap-1.5 text-xs text-danger-text">
          <XCircle className="size-3.5" aria-hidden /> {t('Some items could not be cleaned; see the log in Activity.')}
        </p>
      )}
    </div>
  )
}

/** Top-bar button: measures and frees disk space. */
export function CleanMenu() {
  const { can } = useAuth()
  const t = useT()
  const [open, setOpen] = useState(false)
  if (!can('system.clean')) return null
  return (
    <>
      <IconButton label={t('Clean up')} onClick={() => setOpen(true)}>
        <BrushCleaning className="size-[18px]" />
      </IconButton>
      {open && (
        <Modal open onClose={() => setOpen(false)} size="lg" title={t('Clean up the server')} description={t('Measures what can be freed, then deletes only what you tick. Websites keep running.')}>
          <CleanPanel />
        </Modal>
      )}
    </>
  )
}
