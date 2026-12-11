import { useEffect, useId, useState } from 'react'
import { GitBranch, KeyRound, Link2, Rocket, Save, Trash2 } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useApi } from '../lib/hooks'
import { useT } from '../lib/i18n'
import type { Job, Site } from '../lib/types'
import { Alert, Button, Card, CardHeader, CopyField, Field, Input, Loading, useConfirm, useToast } from './ui'

interface GitSettings {
  repo: string
  branch: string
  dir: string
  command: string
  webhook: boolean
  ssh: boolean
}

/** Deploys the website from a Git repository: by hand, or on every push with a webhook. */
export function GitTab({ site, onJob, canEdit }: { site: Site; onJob: (id: string) => void; canEdit: boolean }) {
  const t = useT()
  const toast = useToast()
  const confirm = useConfirm()
  const res = useApi<GitSettings>(`/sites/${site.id}/git`)
  const [f, setF] = useState<GitSettings | null>(null)
  const [key, setKey] = useState('')
  const [hookURL, setHookURL] = useState('')
  const [busy, setBusy] = useState('')
  const id = useId()

  useEffect(() => {
    if (res.data) setF(res.data)
  }, [res.data])

  if (res.loading && !res.data) return <Loading />
  if (res.error || !f || !res.data) return <Alert>{res.error ?? t('Could not load these settings')}</Alert>
  const saved = res.data
  const dirty = f.repo !== saved.repo || f.branch !== saved.branch || f.dir !== saved.dir || f.command !== saved.command
  const ssh = f.repo !== '' && !f.repo.startsWith('https://')
  const set = (p: Partial<GitSettings>) => setF({ ...f, ...p })

  const act = async (what: string, fn: () => Promise<void>) => {
    setBusy(what)
    try {
      await fn()
    } catch (e) {
      toast('danger', errorMessage(e))
    } finally {
      setBusy('')
    }
  }
  const save = () =>
    act('save', async () => {
      await api.put(`/sites/${site.id}/git`, { repo: f.repo, branch: f.branch, dir: f.dir, command: f.command })
      toast('ok', t('Git settings saved'))
      res.reload()
    })
  const loadKey = () => act('key', async () => setKey((await api.get<{ key: string }>(`/sites/${site.id}/git/key`)).key))
  const deploy = () =>
    act('deploy', async () => {
      const j = await api.post<Job>(`/sites/${site.id}/git/deploy`)
      onJob(j.id)
    })
  const newHook = async () => {
    if (saved.webhook && !(await confirm({ title: t('Make a new webhook address?'), message: t('The old address stops working.'), confirmLabel: t('Make new address') }))) return
    act('hook', async () => {
      const r = await api.post<{ path: string }>(`/sites/${site.id}/git/webhook`)
      setHookURL(window.location.origin + r.path)
      res.reload()
    })
  }
  const removeHook = () =>
    act('unhook', async () => {
      await api.del(`/sites/${site.id}/git/webhook`)
      setHookURL('')
      res.reload()
    })

  return (
    <div className="space-y-5">
      <Card>
        <CardHeader
          title={t('Git deploy')}
          description={t('Pull the website\'s files from a Git repository. Files that are not in the repository, like uploads and .env, are kept.')}
          actions={
            saved.repo && (
              <Button icon={<Rocket className="size-4" />} loading={busy === 'deploy'} disabled={!!busy || dirty || site.status === 'pending'} onClick={deploy}>
                {t('Deploy now')}
              </Button>
            )
          }
        />
        <div className="grid gap-4 p-5 sm:grid-cols-2">
          <Field label={t('Repository')} hint={t('https://github.com/owner/repo.git (public) or git@github.com:owner/repo.git (private, with the deploy key).')} htmlFor={`${id}-repo`}>
            <Input id={`${id}-repo`} className="font-mono" value={f.repo} disabled={!canEdit} onChange={(e) => set({ repo: e.target.value.trim() })} placeholder="git@github.com:owner/repo.git" />
          </Field>
          <Field label={t('Branch')} htmlFor={`${id}-branch`}>
            <Input id={`${id}-branch`} className="font-mono" value={f.branch} disabled={!canEdit} onChange={(e) => set({ branch: e.target.value.trim() })} />
          </Field>
          <Field label={t('Deploy folder')} hint={t('Inside the website folder; . is the website folder itself. Point the document root at the right subfolder (for example public).')} htmlFor={`${id}-dir`}>
            <Input id={`${id}-dir`} className="font-mono" value={f.dir} disabled={!canEdit} onChange={(e) => set({ dir: e.target.value })} />
          </Field>
          <Field label={t('Command after each deploy')} hint={t('Optional. Runs in the deploy folder as the website user, e.g. composer install --no-dev or npm ci && npm run build.')} htmlFor={`${id}-cmd`}>
            <Input id={`${id}-cmd`} className="font-mono" value={f.command} disabled={!canEdit} onChange={(e) => set({ command: e.target.value })} />
          </Field>
          {canEdit && (
            <div className="flex justify-end sm:col-span-2">
              <Button icon={<Save className="size-4" />} loading={busy === 'save'} disabled={!!busy || !dirty} onClick={save}>
                {t('Save')}
              </Button>
            </div>
          )}
        </div>
      </Card>

      {ssh && canEdit && (
        <Card>
          <CardHeader
            title={t('Deploy key')}
            description={t('Add this public key to the repository as a read-only deploy key (GitHub: Settings → Deploy keys). It works for this website only.')}
            actions={
              !key && (
                <Button variant="secondary" icon={<KeyRound className="size-4" />} loading={busy === 'key'} disabled={!!busy} onClick={loadKey}>
                  {t('Show key')}
                </Button>
              )
            }
          />
          {key && (
            <div className="p-5">
              <CopyField value={key} multiline />
            </div>
          )}
        </Card>
      )}

      {saved.repo && canEdit && (
        <Card>
          <CardHeader
            title={t('Deploy on push')}
            description={t('Add a webhook in the repository (GitHub: Settings → Webhooks, content type application/json). Pushes to {branch} start a deploy; other branches are ignored.', { branch: saved.branch })}
            actions={
              <div className="flex gap-2">
                {saved.webhook && (
                  <Button variant="ghost" icon={<Trash2 className="size-4" />} loading={busy === 'unhook'} disabled={!!busy} onClick={removeHook}>
                    {t('Turn off')}
                  </Button>
                )}
                <Button variant="secondary" icon={<Link2 className="size-4" />} loading={busy === 'hook'} disabled={!!busy} onClick={newHook}>
                  {saved.webhook ? t('New address') : t('Turn on')}
                </Button>
              </div>
            }
          />
          <div className="space-y-3 p-5">
            {hookURL ? (
              <>
                <Alert tone="warn">{t('Copy the address now: it is shown only once. Anyone with it can start a deploy.')}</Alert>
                <CopyField value={hookURL} />
              </>
            ) : (
              <p className="flex items-center gap-2 text-[13px] text-muted">
                <GitBranch className="size-4" aria-hidden />
                {saved.webhook ? t('A webhook address is active.') : t('No webhook yet.')}
              </p>
            )}
            <p className="text-xs text-muted">{t('The panel must be reachable from the Git host for webhooks to work.')}</p>
          </div>
        </Card>
      )}
    </div>
  )
}
