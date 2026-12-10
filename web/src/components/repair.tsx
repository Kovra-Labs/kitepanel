import { useCallback, useEffect, useRef, useState } from 'react'
import { CheckCircle2, ChevronRight, CircleAlert, CircleMinus, Loader2, Wrench, XCircle } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { ago } from '../lib/format'
import { tt, useT } from '../lib/i18n'
import { Alert, Button, Checkbox, IconButton, Modal, cx, useToast } from './ui'

type Status = 'ok' | 'fixed' | 'warn' | 'fail' | 'skip'

interface Item {
  area: string
  name: string
  status: Status
  detail?: string
  log?: string[]
}

interface Report {
  started_at: number
  finished_at?: number
  job_id?: string
  running: boolean
  panel: Item[]
  server: Item[]
  error?: string
  restart?: boolean
}

const statusMeta: Record<Status, { label: string; icon: typeof CheckCircle2; cls: string }> = {
  ok: { label: 'OK', icon: CheckCircle2, cls: 'text-ok-text' },
  fixed: { label: 'Fixed', icon: Wrench, cls: 'text-primary-text' },
  warn: { label: 'Attention', icon: CircleAlert, cls: 'text-warn-text' },
  fail: { label: 'Failed', icon: XCircle, cls: 'text-danger-text' },
  skip: { label: 'Skipped', icon: CircleMinus, cls: 'text-subtle' },
}

const areaLabel: Record<string, string> = { panel: 'Panel', agent: 'Server agent', system: 'System', services: 'Services', websites: 'Websites' }

function Row({ it }: { it: Item }) {
  const t = useT()
  const m = statusMeta[it.status] ?? statusMeta.skip
  const Icon = m.icon
  const body = (
    <div className="flex min-w-0 flex-1 items-start gap-2.5">
      <Icon className={cx('mt-0.5 size-4 shrink-0', m.cls)} aria-hidden />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-baseline gap-x-2">
          <span className="font-medium break-all text-fg">{t(it.name)}</span>
          <span className={cx('text-xs font-medium', m.cls)}>{t(m.label)}</span>
        </div>
        {it.detail && <p className="mt-0.5 text-[13px] break-words text-muted">{t(it.detail)}</p>}
      </div>
    </div>
  )
  if (!it.log?.length) return <li className="flex px-3 py-2.5">{body}</li>
  return (
    <li>
      <details className="group">
        <summary className="flex cursor-pointer list-none items-start gap-2 px-3 py-2.5 hover:bg-surface-2 [&::-webkit-details-marker]:hidden">
          {body}
          <ChevronRight className="mt-0.5 size-4 shrink-0 text-subtle transition-transform group-open:rotate-90" aria-hidden />
        </summary>
        <pre className="mx-3 mb-3 max-h-56 overflow-auto rounded-lg bg-surface-2 p-3 font-mono text-[12px] leading-relaxed whitespace-pre-wrap text-muted">{it.log.join('\n')}</pre>
      </details>
    </li>
  )
}

function Section({ title, items }: { title: string; items: Item[] }) {
  const t = useT()
  return (
    <section>
      <h3 className="mb-1.5 text-xs font-semibold tracking-wide text-subtle uppercase">{t(title)}</h3>
      <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border">
        {items.map((it, i) => (
          <Row key={`${it.area}-${it.name}-${i}`} it={it} />
        ))}
      </ul>
    </section>
  )
}

function Summary({ r }: { r: Report }) {
  const t = useT()
  const all = [...r.panel, ...r.server]
  const n = (s: Status) => all.filter((x) => x.status === s).length
  const fixed = n('fixed')
  const bad = n('fail') + n('warn')
  if (r.running) return <Alert tone="info">{t('Checking the server… this usually takes under a minute.')}</Alert>
  if (r.error) return <Alert tone="danger">{t('The server check stopped: {error}', { error: t(r.error) })}</Alert>
  return (
    <Alert tone={n('fail') ? 'danger' : bad ? 'warn' : 'ok'}>
      {fixed ? t(fixed === 1 ? '1 problem fixed.' : '{n} problems fixed.', { n: fixed }) + ' ' : ''}
      {bad ? t(bad === 1 ? '1 item needs your attention.' : '{n} items need your attention.', { n: bad }) : t(fixed ? 'Everything else looks good.' : 'Everything looks good.')}
      {r.restart && ' ' + t('The panel is restarting with the repaired program.')}
    </Alert>
  )
}

function RepairPanel() {
  const t = useT()
  const toast = useToast()
  const [report, setReport] = useState<Report | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [binary, setBinary] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    try {
      const r = await api.get<{ report: Report | null }>('/repair')
      setReport(r.report)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setLoaded(true)
    }
  }, [])
  useEffect(() => void load(), [load])
  useEffect(() => {
    if (!report?.running) return
    const t = setInterval(load, 2000)
    return () => clearInterval(t)
  }, [report?.running, load])

  // Set when the user starts a repair, so its end is announced once.
  const asked = useRef(false)
  useEffect(() => {
    if (!report || report.running || !asked.current) return
    asked.current = false
    if (report.error) toast('danger', report.error)
    else toast('ok', t('Repair finished'))
  }, [report, toast, t])

  const start = async () => {
    setBusy(true)
    setError('')
    asked.current = true
    try {
      const r = await api.post<{ report: Report }>('/repair', { binary })
      setReport(r.report)
    } catch (e) {
      setError(errorMessage(e))
      toast('danger', errorMessage(e))
      asked.current = false
    } finally {
      setBusy(false)
    }
  }

  if (!loaded) return <Loader2 className="mx-auto my-8 size-5 animate-spin text-subtle" aria-label={t('Loading')} />
  const byArea = new Map<string, Item[]>()
  for (const it of report ? [...report.panel, ...report.server] : []) byArea.set(it.area, [...(byArea.get(it.area) ?? []), it])
  const order = Object.keys(areaLabel)
  const groups = [...byArea].sort(([a], [b]) => order.indexOf(a) - order.indexOf(b))

  return (
    <div className="space-y-4">
      {error && <Alert tone="danger">{t(error)}</Alert>}
      {!report && (
        <ul className="list-disc space-y-1 pl-5 text-[13px] text-muted">
          <li>{t('Panel: database integrity, data folder permissions and the program file.')}</li>
          <li>{t('Services: crashed or stopped web servers, PHP, databases and app websites are tested and restarted, with their last log lines.')}</li>
          <li>{t('Websites: missing or broken nginx and PHP-FPM configs are rebuilt from the panel.')}</li>
          <li>{t('System: disk space and interrupted package installs.')}</li>
        </ul>
      )}
      {report && <Summary r={report} />}
      {groups.map(([area, items]) => (
        <Section key={area} title={tt(areaLabel[area]) ?? area} items={items} />
      ))}
      {report?.running && (
        <p className="flex items-center gap-2 text-[13px] text-muted">
          <Loader2 className="size-4 animate-spin" aria-hidden /> {t('Waiting for the server agent…')}
        </p>
      )}
      <div className="flex flex-col gap-3 border-t border-border pt-4 sm:flex-row sm:items-center sm:justify-between">
        <Checkbox label={t('Re-download the panel program')} description={t('Compares it with the signed release and replaces it if damaged.')} checked={binary} onChange={(e) => setBinary(e.target.checked)} />
        <div className="flex items-center gap-3">
          {report?.finished_at && !report.running && <span className="text-xs text-subtle">{t('Last run {when}', { when: ago(report.finished_at) })}</span>}
          <Button icon={<Wrench className="size-4" />} loading={busy} disabled={report?.running} onClick={start}>
            {t(report ? 'Run again' : 'Start repair')}
          </Button>
        </div>
      </div>
    </div>
  )
}

/** Top-bar button: checks and repairs the panel and crashed services. */
export function RepairMenu() {
  const { can } = useAuth()
  const t = useT()
  const [open, setOpen] = useState(false)
  if (!can('system.repair')) return null
  return (
    <>
      <IconButton label={t('Repair')} onClick={() => setOpen(true)}>
        <Wrench className="size-[18px]" />
      </IconButton>
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        size="lg"
        title={t('Repair')}
        description={t('Finds crashed services and damaged files, fixes what is safe to fix and reports the rest. Websites keep running.')}
      >
        <RepairPanel />
      </Modal>
    </>
  )
}
