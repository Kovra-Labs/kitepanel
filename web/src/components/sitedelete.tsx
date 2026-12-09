import { useCallback, useEffect, useState } from 'react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { useApi } from '../lib/hooks'
import { useT } from '../lib/i18n'
import { useRealtimeEvent, type RtEvent } from '../lib/realtime'
import type { Database, Job, Site } from '../lib/types'
import { JobLogModal } from './jobs'
import { Alert, Button, Checkbox, Field, Input, Modal, useToast } from './ui'

/**
 * Confirms and runs a website delete, optionally with its files and linked databases.
 * onDeleted runs only once the delete job has succeeded; a failure keeps the log open.
 * Closing the log early keeps watching the job, so the outcome is still reported.
 */
export function DeleteSiteModal({ site, onClose, onDeleted }: { site: Site; onClose: () => void; onDeleted: () => void }) {
  const t = useT()
  const { can } = useAuth()
  const toast = useToast()
  const canDb = can('sites.manage')
  const dbs = useApi<{ databases: Database[] }>(canDb ? '/databases' : null)
  const linked = (dbs.data?.databases ?? []).filter((d) => d.site_id === site.id && d.status !== 'deleting')
  const [files, setFiles] = useState(false)
  const [withDb, setWithDb] = useState(false)
  const [confirm, setConfirm] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [jobId, setJobId] = useState<string | null>(null)
  const [settled, setSettled] = useState(false)
  const [showLog, setShowLog] = useState(true)

  const settle = useCallback(
    (j: Pick<Job, 'id' | 'status' | 'error'>) => {
      if (j.id !== jobId || settled || (j.status !== 'success' && j.status !== 'failed' && j.status !== 'stopped')) return
      setSettled(true)
      if (j.status === 'success') {
        toast('ok', withDb && linked.length ? t('{domain} was deleted. Its databases are being deleted.', { domain: site.domain }) : t('{domain} was deleted.', { domain: site.domain }))
        onDeleted()
      } else {
        toast('danger', t('Could not delete {domain}: {v0}', { domain: site.domain, v0: j.error || t('see the log for details') }))
        if (!showLog) onClose()
      }
    },
    [jobId, settled, showLog, withDb, linked.length, site.domain, toast, t, onDeleted, onClose],
  )
  useRealtimeEvent(useCallback((e: RtEvent) => e.type === 'job.done' && settle(e.data as Job), [settle]))
  // The job may finish before the realtime event is seen.
  useEffect(() => {
    if (!jobId) return
    api.get<Job>(`/jobs/${jobId}`).then(settle, () => {})
  }, [jobId]) // eslint-disable-line react-hooks/exhaustive-deps

  const submit = async () => {
    setBusy(true)
    setError('')
    try {
      const q = new URLSearchParams()
      if (files) q.set('delete_files', '1')
      if (withDb && linked.length) q.set('delete_databases', '1')
      const j = await api.del<Job>(`/sites/${site.id}${q.size ? `?${q}` : ''}`)
      setJobId(j.id)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  if (jobId) return showLog ? <JobLogModal jobId={jobId} onClose={() => (settled ? onClose() : setShowLog(false))} /> : null
  return (
    <Modal
      open
      onClose={onClose}
      title={t('Delete {domain}?', { domain: site.domain })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('Cancel')}
          </Button>
          <Button variant="danger" loading={busy} disabled={confirm !== site.domain} onClick={submit}>
            {t('Delete website')}
          </Button>
        </>
      }
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (confirm === site.domain) submit()
        }}
      >
        {error && <Alert>{t(error)}</Alert>}
        <Checkbox label={t('Also delete all files and logs')} description={t('Permanently removes /www/wwwroot/{domain} and its Linux user. This cannot be undone.', { domain: site.domain })} checked={files} onChange={(e) => setFiles(e.target.checked)} />
        {linked.length > 0 && (
          <Checkbox
            label={t('Also delete its databases')}
            description={t('Drops {names} and their users after the website is deleted. This cannot be undone.', { names: linked.map((d) => d.name).join(', ') })}
            checked={withDb}
            onChange={(e) => setWithDb(e.target.checked)}
          />
        )}
        <Field label={t('Type {domain} to confirm', { domain: site.domain })} htmlFor="del-confirm">
          <Input id="del-confirm" value={confirm} autoComplete="off" onChange={(e) => setConfirm(e.target.value)} />
        </Field>
        <button type="submit" hidden />
      </form>
    </Modal>
  )
}
