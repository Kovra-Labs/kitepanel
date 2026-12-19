import { useEffect, useState } from 'react'
import { ArrowLeft, FileCode2, Package, Play, RefreshCw, RotateCcw, RotateCw, SlidersHorizontal, Square, Trash2 } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import type { AppConfig, Catalog, CatalogApp, Database, InstalledApp, Server } from '../lib/types'
import { Alert, Badge, Button, Checkbox, CodeArea, cx, Field, Input, Loading, Modal, Select, useConfirmDiscard, useToast } from './ui'
import { tt, useT } from '../lib/i18n'
import type { OpenJobs } from './jobs'

function ServiceBadge({ status }: { status?: string }) {
  const t = useT()
  if (!status) return null
  const tone = status === 'active' ? 'ok' : status === 'failed' ? 'danger' : 'neutral'
  return <Badge tone={tone}>{status === 'active' ? t('Running') : status === 'inactive' ? t('Stopped') : t(status)}</Badge>
}

interface AppOptionState {
  id: string
  name: string
  installed: boolean
  default: boolean
}

/** Installs or removes optional packages (PHP extensions) of one installed version. */
function OptionsForm({ app, version, onBack, onJob }: { app: CatalogApp; version: string; onBack: () => void; onJob: (id: string) => void }) {
  const t = useT()
  const [opts, setOpts] = useState<AppOptionState[] | null>(null)
  const [want, setWant] = useState<Record<string, boolean>>({})
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    api
      .get<AppOptionState[]>(`/apps/${app.id}/${version}/options`)
      .then((o) => {
        setOpts(o)
        setWant(Object.fromEntries(o.map((x) => [x.id, x.installed])))
      })
      .catch((e) => setError(errorMessage(e)))
  }, [app.id, version])

  const install = opts?.filter((o) => want[o.id] && !o.installed).map((o) => o.id) ?? []
  const remove = opts?.filter((o) => !want[o.id] && o.installed).map((o) => o.id) ?? []
  const save = async () => {
    setBusy(true)
    setError('')
    try {
      const j = await api.put<{ id: string }>(`/apps/${app.id}/${version}/options`, { install, remove })
      onJob(j.id)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-4">
      <Button variant="ghost" size="sm" icon={<ArrowLeft className="size-4" />} onClick={onBack}>
        {t('Back')}
      </Button>
      <p className="text-[13px] text-muted">{t('Choose the extensions of {name} {version}. The PHP service restarts after the change.', { name: app.name, version })}</p>
      {error && <Alert>{error}</Alert>}
      {!opts && !error && <Loading />}
      {opts && (
        <div className="grid gap-1 sm:grid-cols-2">
          {opts.map((o) => (
            <Checkbox
              key={o.id}
              label={o.name}
              description={o.installed ? t('Installed') : undefined}
              checked={!!want[o.id]}
              onChange={(e) => setWant({ ...want, [o.id]: e.target.checked })}
            />
          ))}
        </div>
      )}
      {remove.length > 0 && <Alert tone="warn">{t('Websites that use a removed extension may stop working.')}</Alert>}
      <div className="flex justify-end">
        <Button loading={busy} disabled={install.length + remove.length === 0} onClick={save}>
          {t('Apply changes')}
        </Button>
      </div>
    </div>
  )
}

function ConfigForm({ app, version, onBack, onJob }: { app: CatalogApp; version: string; onBack: () => void; onJob: (id: string) => void }) {
  const t = useT()
  const toast = useToast()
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
      toast('danger', errorMessage(e))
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
  const toast = useToast()
  const confirmDiscard = useConfirmDiscard()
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
    let live = true // a slow answer for the file opened before must not land in this one
    setOrig(null)
    setError('')
    api
      .get<{ content: string; exists: boolean }>(`${base}/file?${new URLSearchParams({ path })}`)
      .then((r) => {
        if (!live) return
        setOrig(r.content)
        setText(r.content)
        setExists(r.exists)
      })
      .catch((e) => live && setError(errorMessage(e)))
    return () => {
      live = false
    }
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
      toast('danger', errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-3">
      <button type="button" onClick={async () => (await confirmDiscard(dirty)) && onBack()} className="inline-flex items-center gap-1.5 text-[13px] text-muted hover:text-fg">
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
                onClick={async () => (await confirmDiscard(dirty)) && setPath(f.path)}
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
            <CodeArea
              aria-label={t('Contents of {path}', { path })}
              className="h-[50vh] resize-y"
              language={path}
              value={text}
              onChange={setText}
              onSave={() => dirty && save()}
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

/** Confirms a removal: by default the app's settings, data and logs go with it. */
function RemoveForm({ app, version, busy, onCancel, onRemove }: { app: CatalogApp; version: string; busy: boolean; onCancel: () => void; onRemove: (purge: boolean) => void }) {
  const t = useT()
  const [purge, setPurge] = useState(true)
  const [confirm, setConfirm] = useState('')
  const [dbs, setDbs] = useState<string[]>([])
  const engine = app.category !== 'database' ? '' : app.id === 'postgresql' ? 'postgresql' : 'mysql'
  useEffect(() => {
    if (!engine) return
    api
      .get<{ databases: Database[] }>('/databases')
      .then((r) => setDbs(r.databases.filter((d) => d.engine === engine).map((d) => d.name)))
      .catch(() => {}) // the list is extra information; the warning stands without it
  }, [engine])

  const paths = (app.data ?? []).map((p) => p.replaceAll('{version}', version))
  // Databases and container volumes cannot be installed again: ask for the name.
  const typed = purge && (engine !== '' || app.id === 'docker')
  const ready = !typed || confirm.trim().toLowerCase() === app.name.toLowerCase()
  return (
    <form
      className="mt-3 space-y-3 rounded-lg bg-surface-2 p-3 text-[13px]"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !busy) onRemove(purge)
      }}
    >
      <p className="text-danger-text">{t('Remove {name} {version}? Websites using it stop working.', { name: app.name, version })}</p>
      {paths.length > 0 && (
        <Checkbox
          label={t('Also delete its settings, data and logs')}
          description={t('Turn this off to keep them, for example to install another version over the same data.')}
          checked={purge}
          onChange={(e) => setPurge(e.target.checked)}
        />
      )}
      {purge && paths.length > 0 && (
        <div>
          <p className="text-muted">{t('Deleted for good:')}</p>
          <ul className="mt-1 font-mono text-xs break-all text-muted">
            {paths.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
          {['nginx', 'php', 'certbot'].includes(app.id) && (
            <p className="mt-1 text-xs text-muted">{t('Files in /etc stay while websites on this server still use them.')}</p>
          )}
        </div>
      )}
      {purge && engine !== '' && (
        <Alert tone="warn">
          {dbs.length > 0
            ? t('All its databases are deleted, with their users: {names}. Make a backup first if you need them.', { names: dbs.join(', ') })
            : t('All its databases are deleted, with their users. Make a backup first if you need them.')}
        </Alert>
      )}
      {purge && app.id === 'docker' && <Alert tone="warn">{t('All containers, images and volumes are deleted, with the data in them.')}</Alert>}
      {typed && (
        <Field label={t('Type {name} to confirm', { name: app.name })} htmlFor="remove-confirm">
          <Input id="remove-confirm" value={confirm} autoComplete="off" onChange={(e) => setConfirm(e.target.value)} />
        </Field>
      )}
      <div className="flex justify-end gap-2">
        <Button type="button" size="sm" variant="secondary" onClick={onCancel}>
          {t('Cancel')}
        </Button>
        <Button type="submit" size="sm" variant="danger" loading={busy} disabled={!ready}>
          {t('Remove')}
        </Button>
      </div>
    </form>
  )
}

type Pending = { kind: 'update' | 'remove'; version: string } | null

export function ManageModal({ app, server, catalog, jobs, onClose, onJob }: { app: CatalogApp; server: Server; catalog: Catalog; jobs: OpenJobs; onClose: () => void; onJob: (id: string) => void }) {
  const t = useT()
  const toast = useToast()
  const [configuring, setConfiguring] = useState<string | null>(null)
  const [editing, setEditing] = useState<string | null>(null)
  const [extending, setExtending] = useState<string | null>(null)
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
  const working = (a: InstalledApp, op: string) => busy === `${op}${a.version}` || jobs.running('service.control', { app: app.id, version: a.version, op })
  const serving = (a: InstalledApp) => !!busy || jobs.running('service.control', { app: app.id, version: a.version })
  const changing = (a: InstalledApp, kind: 'update' | 'remove') => jobs.running(`app.${kind}`, { app: app.id, version: a.version })
  const service = (a: InstalledApp, op: string) => run(`${op}${a.version}`, '/apps/service', { app: app.id, version: a.version, op })

  return (
    <Modal open onClose={onClose} title={t('Manage {name}', { name: app.name })} description={app.source} size="lg">
      {extending ? (
        <OptionsForm
          app={app}
          version={extending}
          onBack={() => setExtending(null)}
          onJob={(id) => {
            onClose()
            onJob(id)
          }}
        />
      ) : editing ? (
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
          {app.per_site && installed.length > 0 && <Alert tone="info">{t('Each website that chooses {name} runs its own copy. Choose it in the website\'s settings; its config and restart are there too.', { name: app.name })}</Alert>}
          {installed.map((a) => (
            <div key={a.version} className="rounded-lg border border-border p-4">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-semibold">
                    {app.name} {a.version}
                  </span>
                  <ServiceBadge status={a.status} />
                  {up[a.version] && <span className="text-xs text-muted">{t('latest {v}', { v: up[a.version].latest })}</span>}
                  {up[a.version]?.eol && <Badge tone="danger">{t('End of life')}</Badge>}
                </div>
                <div className="flex flex-wrap gap-2">
                  {app.options && app.options.length > 0 && (
                    <Button size="sm" variant="secondary" icon={<Package className="size-3.5" />} loading={jobs.running('app.options', { app: app.id, version: a.version })} onClick={() => setExtending(a.version)}>
                      {t('Extensions')}
                    </Button>
                  )}
                  {app.config && (
                    <Button size="sm" variant="secondary" icon={<SlidersHorizontal className="size-3.5" />} loading={jobs.running('app.config', { app: app.id, version: a.version })} onClick={() => setConfiguring(a.version)}>
                      {t('Configure')}
                    </Button>
                  )}
                  {app.files && app.files.length > 0 && (
                    <Button size="sm" variant="secondary" icon={<FileCode2 className="size-3.5" />} loading={jobs.running('app.file', { app: app.id, version: a.version })} onClick={() => setEditing(a.version)}>
                      {t('Config files')}
                    </Button>
                  )}
                  {app.service && a.status === 'active' && (
                    <>
                      <Button size="sm" variant="secondary" loading={working(a, 'reload')} disabled={serving(a)} icon={<RotateCcw className="size-3.5" />} onClick={() => service(a, 'reload')}>
                        {t('Reload')}
                      </Button>
                      <Button size="sm" variant="secondary" loading={working(a, 'restart')} disabled={serving(a)} icon={<RotateCw className="size-3.5" />} onClick={() => service(a, 'restart')}>
                        {t('Restart')}
                      </Button>
                      <Button size="sm" variant="secondary" loading={working(a, 'stop')} disabled={serving(a)} icon={<Square className="size-3.5" />} onClick={() => service(a, 'stop')}>
                        {t('Stop')}
                      </Button>
                    </>
                  )}
                  {app.service && a.status && a.status !== 'active' && (
                    <Button size="sm" variant="secondary" loading={working(a, 'start')} disabled={serving(a)} icon={<Play className="size-3.5" />} onClick={() => service(a, 'start')}>
                      {t('Start')}
                    </Button>
                  )}
                  <Button size="sm" variant="secondary" icon={<RefreshCw className="size-3.5" />} loading={changing(a, 'update')} disabled={changing(a, 'remove')} onClick={() => setPending({ kind: 'update', version: a.version })}>
                    {t('Update')}
                  </Button>
                  <Button size="sm" variant="ghost" className="hover:text-danger-text" icon={<Trash2 className="size-3.5" />} loading={changing(a, 'remove')} disabled={changing(a, 'update')} onClick={() => setPending({ kind: 'remove', version: a.version })}>
                    {t('Remove')}
                  </Button>
                </div>
              </div>
              {pending?.version === a.version && pending.kind === 'remove' && (
                <RemoveForm
                  app={app}
                  version={a.version}
                  busy={busy === 'remove' || changing(a, 'remove')}
                  onCancel={() => setPending(null)}
                  onRemove={(purge) => run('remove', '/apps/action', { action: 'remove', app: app.id, version: a.version, options: [], purge })}
                />
              )}
              {pending?.version === a.version && pending.kind === 'update' && (
                <div className="mt-3 flex flex-wrap items-center justify-between gap-3 rounded-lg bg-surface-2 p-3 text-[13px]">
                  <span className="text-muted">{t('Install the latest patch release of this branch from the official source?')}</span>
                  <div className="flex gap-2">
                    <Button size="sm" variant="secondary" onClick={() => setPending(null)}>
                      {t('Cancel')}
                    </Button>
                    <Button
                      size="sm"
                      loading={busy === 'update' || changing(a, 'update')}
                      onClick={() => run('update', '/apps/action', { action: 'update', app: app.id, version: a.version, options: [] })}
                    >
                      {t('Update now')}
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
