import { useCallback, useState } from 'react'
import { Download, FileText, Pause, Play, RotateCcw, Square, Trash2 } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { useApi } from '../lib/hooks'
import { useRealtimeEvent, type RtEvent } from '../lib/realtime'
import { ago, dateTime } from '../lib/format'
import { useT } from '../lib/i18n'
import type { Job, Server } from '../lib/types'
import { AppLogo } from './applogo'
import { describeJob, JobLogModal, JobStatusBadge } from './jobs'
import { Alert, Button, ConfirmModal, EmptyState, IconButton, Loading, Modal, useToast } from './ui'

type Control = 'pause' | 'resume' | 'stop' | 'retry'

const openStates = new Set(['queued', 'running', 'paused'])

function params(j: Job): { action?: string; app?: string; version?: string } {
  try {
    return JSON.parse(j.params)
  } catch {
    return {}
  }
}

/** Top-bar button: App Store installs, updates and removals with pause, resume, stop, retry and uninstall. */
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
        <DownloadsList jobs={data} reload={reload} />
      </Modal>
    </>
  )
}

function DownloadsList({ jobs, reload }: { jobs: Job[] | null; reload: () => void }) {
  const t = useT()
  const toast = useToast()
  const server = useApi<Server>('/server')
  const [steps, setSteps] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState<string | null>(null)
  const [logId, setLogId] = useState<string | null>(null)
  const [confirm, setConfirm] = useState<{ job: Job; kind: 'stop' | 'uninstall' } | null>(null)
  const reloadServer = server.reload

  useRealtimeEvent(
    useCallback(
      (e: RtEvent) => {
        const d = e.data as { job_id?: string; line?: string }
        if (e.type === 'job.log' && d.job_id && d.line?.startsWith('==> [')) setSteps((s) => ({ ...s, [d.job_id!]: d.line!.slice(4) }))
        if (e.type === 'server.apps') reloadServer()
      },
      [reloadServer],
    ),
  )

  const control = async (j: Job, action: Control) => {
    setBusy(j.id + action)
    try {
      await api.post(`/jobs/${j.id}/control`, { action })
      reload()
    } catch (e) {
      toast('danger', errorMessage(e))
    } finally {
      setBusy(null)
    }
  }

  const uninstall = async (j: Job) => {
    const p = params(j)
    try {
      await api.post('/apps/action', { action: 'remove', app: p.app, version: p.version })
      reload()
    } catch (e) {
      toast('danger', errorMessage(e))
    }
  }

  const installed = (p: { app?: string; version?: string }) => !!server.data?.apps.some((a) => a.id === p.app && a.version === p.version)

  if (!jobs) return <Loading />
  if (!jobs.length) return <EmptyState icon={<Download className="size-6" />} title={t('No downloads yet')} description={t('Software you install from the App Store appears here.')} />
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
                {app && (j.status === 'failed' || j.status === 'stopped') && (
                  <Button size="sm" variant="secondary" icon={<RotateCcw className="size-3.5" />} loading={busy === j.id + 'retry'} onClick={() => control(j, 'retry')}>
                    {t('Start')}
                  </Button>
                )}
                {app && isOpen && (
                  <Button size="sm" variant="secondary" icon={<Square className="size-3.5" />} onClick={() => setConfirm({ job: j, kind: 'stop' })}>
                    {t('Stop')}
                  </Button>
                )}
                {j.action === 'app.install' && j.status === 'success' && installed(p) && (
                  <Button size="sm" variant="secondary" icon={<Trash2 className="size-3.5" />} onClick={() => setConfirm({ job: j, kind: 'uninstall' })}>
                    {t('Uninstall')}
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
        title={confirm?.kind === 'stop' ? t('Stop this job?') : t('Uninstall {name}?', { name: confirm ? `${params(confirm.job).app} ${params(confirm.job).version}` : '' })}
        message={
          confirm?.kind === 'stop'
            ? t('The running command is ended. Packages that were half installed are finished with their existing config, so the package manager keeps working. You can start the job again later.')
            : t('The software is removed from the server, the same as Remove in the App Store. Databases and website files are not deleted.')
        }
        confirmLabel={confirm?.kind === 'stop' ? t('Stop') : t('Uninstall')}
        onConfirm={async () => {
          if (!confirm) return
          if (confirm.kind === 'stop') await control(confirm.job, 'stop')
          else await uninstall(confirm.job)
          setConfirm(null)
        }}
        onClose={() => setConfirm(null)}
      />
    </div>
  )
}
