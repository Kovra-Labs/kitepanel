import { useCallback, useState } from 'react'
import { Link } from 'react-router'
import { Download, FileText, Pause, Play, RotateCcw, Square } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { useApi } from '../lib/hooks'
import { useRealtimeEvent, type RtEvent } from '../lib/realtime'
import { ago, dateTime } from '../lib/format'
import { useT } from '../lib/i18n'
import type { Job } from '../lib/types'
import { AppLogo } from './applogo'
import { describeJob, JobLogModal, JobStatusBadge } from './jobs'
import { Alert, Button, ConfirmModal, EmptyState, IconButton, Loading, Modal, useToast } from './ui'

type Control = 'pause' | 'resume' | 'stop' | 'retry'

const openStates = new Set(['queued', 'running', 'paused'])
// Listed in Downloads: unfinished jobs only. A stopped one can still be started again.
const listed = new Set([...openStates, 'stopped'])

function params(j: Job): { action?: string; app?: string; version?: string } {
  try {
    return JSON.parse(j.params)
  } catch {
    return {}
  }
}

/** Top-bar button: running App Store installs, updates and removals with pause, resume, stop and retry. */
export function DownloadsMenu() {
  const { can } = useAuth()
  const t = useT()
  const [open, setOpen] = useState(false)
  const { data, reload } = useApi<Job[]>(can('apps.manage') ? '/downloads' : null)
  const active = (data ?? []).filter((j) => openStates.has(j.status)).length

  useRealtimeEvent(
    useCallback(
      (e: RtEvent) => {
        if (e.type === 'job.created' || e.type === 'job.done' || e.type === 'job.state') reload()
      },
      [reload],
    ),
  )
  if (!can('apps.manage')) return null
  return (
    <>
      <IconButton label={active ? t('Downloads ({n} active)', { n: active }) : t('Downloads')} onClick={() => setOpen(true)} className="relative">
        <Download className="size-[18px]" />
        {active > 0 && (
          <span className="absolute -top-0.5 -right-0.5 grid min-w-4 place-items-center rounded-full bg-primary px-1 text-[10px] leading-4 font-semibold text-on-primary" aria-hidden>
            {active}
          </span>
        )}
      </IconButton>
      <Modal open={open} onClose={() => setOpen(false)} size="lg" title={t('Downloads')} description={t('Installs, updates and removals from the App Store.')}>
        <DownloadsList jobs={data && data.filter((j) => listed.has(j.status))} reload={reload} />
        <p className="mt-3 text-[13px] text-muted">
          <Link to="/jobs" className="text-primary-text hover:underline" onClick={() => setOpen(false)}>
            {t('Finished and failed jobs are in Activity.')}
          </Link>
        </p>
      </Modal>
    </>
  )
}

function DownloadsList({ jobs, reload }: { jobs: Job[] | null; reload: () => void }) {
  const t = useT()
  const toast = useToast()
  const [steps, setSteps] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState<string | null>(null)
  const [logId, setLogId] = useState<string | null>(null)
  const [confirm, setConfirm] = useState<Job | null>(null)

  useRealtimeEvent(
    useCallback(
      (e: RtEvent) => {
        const d = e.data as { job_id?: string; line?: string }
        if (e.type === 'job.log' && d.job_id && d.line?.startsWith('==> [')) setSteps((s) => ({ ...s, [d.job_id!]: d.line!.slice(4) }))
      },
      [],
    ),
  )

  const control = async (j: Job, action: Control) => {
    setBusy(j.id + action)
    try {
      await api.post(`/jobs/${j.id}/control`, { action })
      toast('ok', t({ pause: 'Paused', resume: 'Resumed', stop: 'Stopped', retry: 'Started again' }[action]))
      reload()
    } catch (e) {
      toast('danger', errorMessage(e))
    } finally {
      setBusy(null)
    }
  }

  if (!jobs) return <Loading />
  if (!jobs.length) return <EmptyState icon={<Download className="size-6" />} title={t('Nothing is downloading')} description={t('Installs and updates from the App Store appear here while they run.')} />
  const anyPaused = jobs.some((j) => j.status === 'paused')

  return (
    <div className="space-y-3">
      {anyPaused && <Alert tone="warn">{t('A paused job keeps the package manager locked: other installs wait until you resume or stop it.')}</Alert>}
      <ul className="divide-y divide-border rounded-lg border border-border">
        {jobs.map((j) => {
          const p = params(j)
          const step = steps[j.id] ?? j.step
          const isOpen = openStates.has(j.status)
          const app = j.action.startsWith('app.')
          return (
            <li key={j.id} className="flex flex-wrap items-center gap-3 px-3 py-2.5">
              <AppLogo id={p.app ?? 'kitepanel'} name={p.app ?? 'KitePanel'} size="sm" />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{describeJob(j)}</span>
                  <JobStatusBadge status={j.status} />
                </div>
                <div className="truncate text-xs text-muted" title={dateTime(j.created_at)}>
                  {isOpen && step ? step : j.error || ago(j.created_at)}
                </div>
              </div>
              <div className="flex items-center gap-1">
                {app && j.status === 'running' && (
                  <Button size="sm" variant="secondary" icon={<Pause className="size-3.5" />} loading={busy === j.id + 'pause'} onClick={() => control(j, 'pause')}>
                    {t('Pause')}
                  </Button>
                )}
                {app && j.status === 'paused' && (
                  <Button size="sm" variant="secondary" icon={<Play className="size-3.5" />} loading={busy === j.id + 'resume'} onClick={() => control(j, 'resume')}>
                    {t('Start')}
                  </Button>
                )}
                {app && j.status === 'stopped' && (
                  <Button size="sm" variant="secondary" icon={<RotateCcw className="size-3.5" />} loading={busy === j.id + 'retry'} onClick={() => control(j, 'retry')}>
                    {t('Start')}
                  </Button>
                )}
                {app && isOpen && (
                  <Button size="sm" variant="secondary" icon={<Square className="size-3.5" />} onClick={() => setConfirm(j)}>
                    {t('Stop')}
                  </Button>
                )}
                <IconButton label={t('Show log')} onClick={() => setLogId(j.id)}>
                  <FileText className="size-4" />
                </IconButton>
              </div>
            </li>
          )
        })}
      </ul>
      <JobLogModal jobId={logId} onClose={() => setLogId(null)} />
      <ConfirmModal
        open={!!confirm}
        danger
        title={t('Stop this job?')}
        message={t('The running command is ended. Packages that were half installed are finished with their existing config, so the package manager keeps working. You can start the job again later.')}
        confirmLabel={t('Stop')}
        onConfirm={async () => {
          if (confirm) await control(confirm, 'stop')
          setConfirm(null)
        }}
        onClose={() => setConfirm(null)}
      />
    </div>
  )
}
