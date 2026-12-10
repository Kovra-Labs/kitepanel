import { useCallback, useEffect, useRef, useState } from 'react'
import { CheckCircle2, CircleDashed, CirclePause, CircleStop, Loader2, XCircle } from 'lucide-react'
import { api } from '../lib/api'
import { useApi } from '../lib/hooks'
import { useRealtimeEvent, type RtEvent } from '../lib/realtime'
import { ago, dateTime } from '../lib/format'
import type { Job, JobStatus } from '../lib/types'
import { Badge, EmptyState, Loading, Modal, Table, useToast } from './ui'
import { tt, useT } from '../lib/i18n'
import { rowProps } from './datatable'

const statusMap: Record<JobStatus, { tone: 'neutral' | 'primary' | 'ok' | 'danger' | 'warn'; icon: typeof CheckCircle2; label: string }> = {
  queued: { tone: 'neutral', icon: CircleDashed, label: 'Queued' },
  running: { tone: 'primary', icon: Loader2, label: 'Running' },
  paused: { tone: 'warn', icon: CirclePause, label: 'Paused' },
  success: { tone: 'ok', icon: CheckCircle2, label: 'Success' },
  failed: { tone: 'danger', icon: XCircle, label: 'Failed' },
  stopped: { tone: 'neutral', icon: CircleStop, label: 'Stopped' },
}

export function JobStatusBadge({ status }: { status: JobStatus }) {
  const s = statusMap[status] ?? statusMap.queued
  return (
    <Badge tone={s.tone}>
      <s.icon className={`size-3.5 ${status === 'running' ? 'animate-spin' : ''}`} aria-hidden />
      {tt(s.label)}
    </Badge>
  )
}

// Server job titles are "<action> <target>": translate the action part.
const titlePrefixes = ['Update kite-agent to', 'Reset password of FTP account', 'Restore full server backup', 'Publish database tools on port', 'Issue wildcard SSL for', 'Reset password of', 'Create FTP account', 'Delete FTP account', 'Create database', 'Delete database', 'Create website', 'Delete website', 'Update website', 'Issue SSL for', 'Pull images for', 'Run cron job', 'Restart app', 'Start app', 'Stop app', 'Build app', 'Back up', 'Configure', 'Restore', 'Edit', 'Pull']
function translateTitle(s: string) {
  if (tt(s) !== s) return tt(s)
  const full = /^Full server backup \((\d+) websites, (\d+) databases\)$/.exec(s)
  if (full) return tt('Full server backup ({sites} websites, {dbs} databases)', { sites: full[1], dbs: full[2] })
  const p = titlePrefixes.find((x) => s.startsWith(x + ' '))
  return p ? `${tt(p)} ${s.slice(p.length + 1)}` : s
}

export function describeJob(j: Job): string {
  try {
    const p = JSON.parse(j.params) as { title?: string; action?: string; app?: string; version?: string }
    if (p.title) return translateTitle(p.title)
    const verb = tt({ install: 'Install', update: 'Update', remove: 'Remove' }[p.action ?? ''] ?? j.action)
    return `${verb} ${p.app ?? ''} ${p.version ?? ''}`.trim()
  } catch {
    return j.action
  }
}

export function JobLogModal({ jobId, onClose }: { jobId: string | null; onClose: () => void }) {
  const t = useT()
  const [job, setJob] = useState<Job | null>(null)
  const [lines, setLines] = useState<string[]>([])
  const box = useRef<HTMLPreElement>(null)

  useEffect(() => {
    if (!jobId) return
    setJob(null)
    setLines([])
    api.get<Job>(`/jobs/${jobId}`).then((j) => {
      setJob(j)
      setLines((j.output ?? '').split('\n').filter(Boolean))
    })
  }, [jobId])

  const onEvent = useCallback(
    (e: RtEvent) => {
      const d = e.data as { job_id?: string; line?: string; id?: string } & Partial<Job>
      if (e.type === 'job.log' && d.job_id === jobId && d.line !== undefined) {
        setLines((l) => [...l.slice(-4000), d.line!])
        setJob((j) => (j && j.status === 'queued' ? { ...j, status: 'running' } : j))
      }
      if ((e.type === 'job.done' || e.type === 'job.state') && d.id === jobId) setJob((j) => (j ? { ...j, ...(d as Job), output: j.output } : j))
    },
    [jobId],
  )
  useRealtimeEvent(onEvent)

  useEffect(() => {
    const el = box.current
    if (el && el.scrollHeight - el.scrollTop - el.clientHeight < 80) el.scrollTop = el.scrollHeight
  }, [lines])

  return (
    <Modal open={!!jobId} onClose={onClose} title={job ? describeJob(job) : t('Job')} description={job ? t('Job #{id} · started {dateTime}', { id: job.id, dateTime: dateTime(job.created_at) }) : undefined} size="lg">
      {!job ? (
        <Loading />
      ) : (
        <div className="space-y-3">
          <div className="flex items-center gap-2">
            <JobStatusBadge status={job.status} />
            {job.error && <span className="text-[13px] text-danger-text">{job.error}</span>}
          </div>
          <pre ref={box} className="h-[360px] overflow-auto rounded-lg bg-term p-3 font-mono text-xs leading-relaxed text-term-fg" aria-live="polite">
            {lines.length ? lines.join('\n') : 'Waiting for output…'}
          </pre>
        </div>
      )}
    </Modal>
  )
}

// Only installs and updates open the live log; other tasks report with a toast when done.
const logActions = new Set(['install', 'update', 'agent.update'])
const finished = (s: JobStatus) => s === 'success' || s === 'failed' || s === 'stopped'

/** Follows a job just started from the UI; onClose runs when the log is closed or the task ends. */
export function JobProgress({ jobId, onClose }: { jobId: string | null; onClose: () => void }) {
  const t = useT()
  const toast = useToast()
  const [job, setJob] = useState<Job | null>(null)
  const closeRef = useRef(onClose)
  closeRef.current = onClose
  const reported = useRef<string | null>(null)
  // A fast job can finish before its GET returns.
  const early = useRef<Job | null>(null)

  const report = useCallback(
    (j: Job) => {
      if (reported.current === j.id || !finished(j.status)) return
      reported.current = j.id
      const name = describeJob(j)
      if (j.status === 'success') toast('ok', t('{name}: done', { name }))
      else toast('danger', j.error ? `${name}: ${j.error}` : t('{name}: failed. See Activity.', { name }))
      closeRef.current()
    },
    [t, toast],
  )

  useEffect(() => {
    setJob(null)
    if (!jobId) return
    let live = true
    api
      .get<Job>(`/jobs/${jobId}`)
      .then((j) => {
        if (!live) return
        setJob(j)
        if (!logActions.has(j.action)) report(early.current?.id === j.id ? { ...j, ...early.current } : j)
      })
      .catch(() => live && closeRef.current())
    return () => {
      live = false
    }
  }, [jobId, report])

  useRealtimeEvent(
    useCallback(
      (e: RtEvent) => {
        const d = e.data as Job
        if (e.type !== 'job.done' || !jobId || d.id !== jobId) return
        if (!job) early.current = d
        else if (!logActions.has(job.action)) report({ ...job, ...d })
      },
      [jobId, job, report],
    ),
  )

  if (!jobId || !job || !logActions.has(job.action)) return null
  return <JobLogModal jobId={jobId} onClose={onClose} />
}

export function JobsTable({ siteId }: { siteId?: string }) {
  const t = useT()
  const { data, loading, reload } = useApi<Job[]>(siteId ? `/jobs?site_id=${siteId}` : '/jobs')
  const [open, setOpen] = useState<string | null>(null)
  const onEvent = useCallback(
    (e: RtEvent) => {
      if ((e.type === 'job.created' || e.type === 'job.done' || e.type === 'job.state') && (!siteId || (e.data as Job).site_id === siteId)) reload()
    },
    [siteId, reload],
  )
  useRealtimeEvent(onEvent)

  if (loading && !data) return <Loading />
  if (!data?.length) return <EmptyState icon={<CircleDashed className="size-6" />} title={t('No activity yet')} description={t('Installs, website changes, SSL requests and other tasks appear here.')} />
  return (
    <>
      <Table>
        <thead>
          <tr>
            <th>{t('Task')}</th>
            <th>{t('Status')}</th>
            <th className="text-right">{t('Started')}</th>
          </tr>
        </thead>
        <tbody>
          {data.map((j) => (
            <tr key={j.id} {...rowProps(() => setOpen(j.id))}>
              <td>
                <button type="button" className="text-left font-medium hover:text-primary-text" onClick={() => setOpen(j.id)}>
                  {describeJob(j)}
                </button>
                {j.user_id === null && <div className="text-xs text-subtle">{tt('automatic')}</div>}
              </td>
              <td>
                <JobStatusBadge status={j.status} />
              </td>
              <td className="text-right text-muted" title={dateTime(j.created_at)}>
                {ago(j.created_at)}
              </td>
            </tr>
          ))}
        </tbody>
      </Table>
      <JobLogModal jobId={open} onClose={() => setOpen(null)} />
    </>
  )
}
