import { useEffect, useState } from 'react'
import { ArrowLeft, FileCode2, Play, RefreshCw, RotateCcw, RotateCw, SlidersHorizontal, Square, Trash2 } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import type { AppConfig, Catalog, CatalogApp, InstalledApp, Server } from '../lib/types'
import { Alert, Badge, Button, cx, Field, Input, Loading, Modal, Select, useToast } from './ui'
import { tt, useT } from '../lib/i18n'

function ServiceBadge({ status }: { status?: string }) {
  const t = useT()
  if (!status) return null
  const tone = status === 'active' ? 'ok' : status === 'failed' ? 'danger' : 'neutral'
  return <Badge tone={tone}>{status === 'active' ? t('Running') : status === 'inactive' ? t('Stopped') : status}</Badge>
}

function ConfigForm({ app, version, onBack, onJob }: { app: CatalogApp; version: string; onBack: () => void; onJob: (id: string) => void }) {
  const t = useT()
  const [cfg, setCfg] = useState<AppConfig | null>(null)
  const [values, setValues] = useState<Record<string, string>>({})
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    api
      .get<AppConfig>(`/apps/${app.id}/${version}/config`)
      .then((c) => {
        setCfg(c)
        setValues(c.values)
      })
      .catch((e) => setError(errorMessage(e)))
  }, [app.id, version])

  const save = async () => {
    setBusy(true)
    setError('')
    try {
      const j = await api.put<{ id: string }>(`/apps/${app.id}/${version}/config`, { values })
      onJob(j.id)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-4">
      <button type="button" onClick={onBack} className="inline-flex items-center gap-1.5 text-[13px] text-muted hover:text-fg">
        <ArrowLeft className="size-4" aria-hidden /> {t('Back')}
      </button>
      {error && <Alert>{error}</Alert>}
      {!cfg ? (
        !error && <Loading />
      ) : (
        <>
          <p className="text-[13px] text-muted">
            {t('Saved to a KitePanel override file, validated, then the service is')} {cfg.apply === 'restart' ? t('restarted (brief interruption)') : t('reloaded without downtime')}{t('. Invalid settings are rolled back automatically.')}
          </p>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            {cfg.fields.map((f) => (
              <Field key={f.key} label={tt(f.label)} htmlFor={`cfg-${f.key}`} hint={f.help ? tt(f.help) : (f.type === 'size' ? t('e.g. 256M or 1G') : f.type === 'pgsize' ? t('e.g. 128MB or 1GB') : f.type === 'int' ? `${f.min}–${f.max}` : undefined)}>
                {f.type === 'enum' ? (
                  <Select id={`cfg-${f.key}`} value={values[f.key] ?? f.default} onChange={(e) => setValues({ ...values, [f.key]: e.target.value })}>
                    {f.options?.map((o) => (
                      <option key={o} value={o}>
                        {o}
                        {o === f.default ? t(' (default)') : ''}
                      </option>
                    ))}
                  </Select>
                ) : (
                  <Input
                    id={`cfg-${f.key}`}
                    type={f.type === 'int' ? 'number' : 'text'}
                    min={f.min}
                    max={f.max}
                    className="font-mono"
                    value={values[f.key] ?? ''}
                    placeholder={f.default}
                    spellCheck={false}
                    onChange={(e) => setValues({ ...values, [f.key]: e.target.value.trim() })}
                  />
                )}
              </Field>
            ))}
          </div>
          <div className="flex justify-between gap-2 border-t border-border pt-4">
            <Button variant="ghost" onClick={() => setValues(Object.fromEntries(cfg.fields.map((f) => [f.key, f.default])))}>
              {t('Reset to defaults')}
            </Button>
            <Button loading={busy} onClick={save}>
              {t('Save & apply')}
            </Button>
          </div>
        </>
      )}
    </div>
  )
}

interface FileMeta {
  path: string
  label: string
  apply: string
  tested: boolean
}

/** Raw editor for the config files the catalog lists for this app. */
function ConfigFiles({ app, version, onBack, onJob }: { app: CatalogApp; version: string; onBack: () => void; onJob: (id: string) => void }) {
  const t = useT()
  const [files, setFiles] = useState<FileMeta[] | null>(null)
  const [path, setPath] = useState('')
  const [orig, setOrig] = useState<string | null>(null)
  const [text, setText] = useState('')
  const [exists, setExists] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const base = `/apps/${app.id}/${encodeURIComponent(version)}`

  useEffect(() => {
    api
      .get<FileMeta[]>(`${base}/files`)
      .then((f) => {
        setFiles(f)
        setPath(f[0]?.path ?? '')
      })
      .catch((e) => setError(errorMessage(e)))
  }, [base])

  useEffect(() => {
    if (!path) return
    setOrig(null)
    setError('')
    api
      .get<{ content: string; exists: boolean }>(`${base}/file?${new URLSearchParams({ path })}`)
      .then((r) => {
        setOrig(r.content)
        setText(r.content)
        setExists(r.exists)
      })
      .catch((e) => setError(errorMessage(e)))
  }, [base, path])

  const meta = files?.find((f) => f.path === path)
  const dirty = orig !== null && text !== orig
  const save = async () => {
    setBusy(true)
    setError('')
    try {
      const j = await api.put<{ id: string }>(`${base}/file`, { path, content: text })
      onJob(j.id)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-3">
      <button type="button" onClick={() => (!dirty || confirm(t('Discard unsaved changes?'))) && onBack()} className="inline-flex items-center gap-1.5 text-[13px] text-muted hover:text-fg">
        <ArrowLeft className="size-4" aria-hidden /> {t('Back')}
      </button>
      {error && <Alert>{error}</Alert>}
      {!files ? (
        !error && <Loading />
      ) : files.length === 0 ? (
        <Alert tone="info">{t('This app has no editable configuration files.')}</Alert>
      ) : (
        <>
          <div className="flex flex-wrap gap-1.5" role="group" aria-label={t('Configuration file')}>
            {files.map((f) => (
              <button
                key={f.path}
                type="button"
                aria-pressed={f.path === path}
                onClick={() => (!dirty || confirm(t('Discard unsaved changes?'))) && setPath(f.path)}
                className={cx(
                  'h-8 rounded-lg border px-3 font-mono text-xs transition-colors',
                  f.path === path ? 'border-primary bg-primary-soft text-primary-text' : 'border-border bg-surface text-muted hover:text-fg',
                )}
              >
                {tt(f.label)}
              </button>
            ))}
          </div>
          <p className="font-mono text-xs break-all text-subtle">{path}</p>
          {!exists && <Alert tone="info">{t('This file does not exist yet. Saving creates it.')}</Alert>}
          {orig === null ? (
            !error && <Loading />
          ) : (
            <textarea
              aria-label={t('Contents of {path}', { path })}
              spellCheck={false}
              className="h-[50vh] w-full resize-y rounded-lg border border-border bg-[#0f1020] p-3 font-mono text-xs leading-relaxed text-[#d6d7ec] outline-none focus:border-primary"
              value={text}
              onChange={(e) => setText(e.target.value)}
              onKeyDown={(e) => {
                if ((e.ctrlKey || e.metaKey) && e.key === 's') {
                  e.preventDefault()
                  if (dirty) save()
                }
              }}
            />
          )}
          <p className="text-xs text-muted">
            {[
              tt('A backup is kept on the server.'),
              meta?.tested && tt('The file is validated before it is applied.'),
              tt(meta?.tested ? 'If validation or the {step} fails, the previous file is restored automatically.' : 'If the {step} fails, the previous file is restored automatically.', { step: tt(meta?.apply === 'restart' ? 'restart' : meta?.apply === 'reload' ? 'reload' : 'save') }),
              meta?.apply === 'restart' && tt('Restarting briefly interrupts the service.'),
            ]
              .filter(Boolean)
              .join(' ')}
          </p>
          <div className="flex justify-between gap-2 border-t border-border pt-4">
            <Button variant="ghost" disabled={!dirty} onClick={() => setText(orig ?? '')}>
              {t('Discard changes')}
            </Button>
            <Button loading={busy} disabled={!dirty} onClick={save}>
              {meta?.apply === 'restart' ? t('Save & restart') : meta?.apply === 'reload' ? t('Save & reload') : t('Save')}
            </Button>
          </div>
        </>
      )}
    </div>
  )
}

type Pending = { kind: 'update' | 'remove'; version: string } | null

export function ManageModal({ app, server, catalog, onClose, onJob }: { app: CatalogApp; server: Server; catalog: Catalog; onClose: () => void; onJob: (id: string) => void }) {
  const t = useT()
  const toast = useToast()
  const [configuring, setConfiguring] = useState<string | null>(null)
  const [editing, setEditing] = useState<string | null>(null)
  const [pending, setPending] = useState<Pending>(null)
  const [busy, setBusy] = useState('')
  const installed = server.apps.filter((a) => a.id === app.id)
  const up = catalog.upstream[app.id] ?? {}

  const run = async (key: string, path: string, body: unknown) => {
    setBusy(key)
    try {
      const j = await api.post<{ id: string }>(path, body)
      onClose()
      onJob(j.id)
    } catch (e) {
      toast('danger', errorMessage(e))
    } finally {
      setBusy('')
    }
  }
  const service = (a: InstalledApp, op: string) => run(`${op}${a.version}`, '/apps/service', { app: app.id, version: a.version, op })

  return (
    <Modal open onClose={onClose} title={t('Manage {name}', { name: app.name })} description={app.source} size="lg">
      {editing ? (
        <ConfigFiles
          app={app}
          version={editing}
          onBack={() => setEditing(null)}
          onJob={(id) => {
            onClose()
            onJob(id)
          }}
        />
      ) : configuring ? (
        <ConfigForm
          app={app}
          version={configuring}
          onBack={() => setConfiguring(null)}
          onJob={(id) => {
            onClose()
            onJob(id)
          }}
        />
      ) : (
        <div className="space-y-3">
          {installed.length === 0 && <Alert tone="info">{t('Not installed.')}</Alert>}
          {installed.map((a) => (
            <div key={a.version} className="rounded-lg border border-border p-4">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-semibold">
                    {app.name} {a.version}
                  </span>
                  <ServiceBadge status={a.status} />
                  {up[a.version] && <span className="text-xs text-muted">latest {up[a.version].latest}</span>}
                  {up[a.version]?.eol && <Badge tone="danger">{t('End of life')}</Badge>}
                </div>
                <div className="flex flex-wrap gap-2">
                  {app.config && (
                    <Button size="sm" variant="secondary" icon={<SlidersHorizontal className="size-3.5" />} onClick={() => setConfiguring(a.version)}>
                      {t('Configure')}
                    </Button>
                  )}
                  {app.files && app.files.length > 0 && (
                    <Button size="sm" variant="secondary" icon={<FileCode2 className="size-3.5" />} onClick={() => setEditing(a.version)}>
                      {t('Config files')}
                    </Button>
                  )}
                  {app.service && a.status === 'active' && (
                    <>
                      <Button size="sm" variant="secondary" loading={busy === `reload${a.version}`} icon={<RotateCcw className="size-3.5" />} onClick={() => service(a, 'reload')}>
                        {t('Reload')}
                      </Button>
                      <Button size="sm" variant="secondary" loading={busy === `restart${a.version}`} icon={<RotateCw className="size-3.5" />} onClick={() => service(a, 'restart')}>
                        {t('Restart')}
                      </Button>
                      <Button size="sm" variant="secondary" loading={busy === `stop${a.version}`} icon={<Square className="size-3.5" />} onClick={() => service(a, 'stop')}>
                        {t('Stop')}
                      </Button>
                    </>
                  )}
                  {app.service && a.status && a.status !== 'active' && (
                    <Button size="sm" variant="secondary" loading={busy === `start${a.version}`} icon={<Play className="size-3.5" />} onClick={() => service(a, 'start')}>
                      {t('Start')}
                    </Button>
                  )}
                  <Button size="sm" variant="secondary" icon={<RefreshCw className="size-3.5" />} onClick={() => setPending({ kind: 'update', version: a.version })}>
                    {t('Update')}
                  </Button>
                  <Button size="sm" variant="ghost" className="hover:text-danger-text" icon={<Trash2 className="size-3.5" />} onClick={() => setPending({ kind: 'remove', version: a.version })}>
                    {t('Remove')}
                  </Button>
                </div>
              </div>
              {pending?.version === a.version && (
                <div className="mt-3 flex flex-wrap items-center justify-between gap-3 rounded-lg bg-surface-2 p-3 text-[13px]">
                  <span className={pending.kind === 'remove' ? 'text-danger-text' : 'text-muted'}>
                    {pending.kind === 'remove'
                      ? t('Remove the packages? Configuration and data (e.g. databases) are kept; websites using it stop working.')
                      : t('Install the latest patch release of this branch from the official source?')}
                  </span>
                  <div className="flex gap-2">
                    <Button size="sm" variant="secondary" onClick={() => setPending(null)}>
                      {t('Cancel')}
                    </Button>
                    <Button
                      size="sm"
                      variant={pending.kind === 'remove' ? 'danger' : 'primary'}
                      loading={busy === pending.kind}
                      onClick={() => run(pending.kind, '/apps/action', { action: pending.kind, app: app.id, version: a.version, options: [] })}
                    >
                      {pending.kind === 'remove' ? t('Remove') : t('Update now')}
                    </Button>
                  </div>
                </div>
              )}
            </div>
          ))}
        </div>
      )}
    </Modal>
  )
}
