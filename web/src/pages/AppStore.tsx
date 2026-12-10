import { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'
import { AlertTriangle, CheckCircle2, ExternalLink, Package, RefreshCw, Settings2, ShieldCheck } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { useBranding } from '../lib/branding'
import { useApi, useDocumentTitle } from '../lib/hooks'
import { useRealtime, useRealtimeEvent, type RtEvent } from '../lib/realtime'
import { ago } from '../lib/format'
import type { Catalog, CatalogApp, Server } from '../lib/types'
import { JobLogModal } from '../components/jobs'
import { ManageModal } from '../components/appmanage'
import { AppLogo } from '../components/applogo'
import { Alert, Badge, Button, Card, Checkbox, cx, EmptyState, Field, Loading, Modal, PageHeader, Select, useToast } from '../components/ui'
import { tt, useT } from '../lib/i18n'

function InstallModal({
  app,
  server,
  catalog,
  onClose,
  onQueued,
}: {
  app: CatalogApp | null
  server: Server | undefined
  catalog: Catalog
  onClose: () => void
  onQueued: (jobId: string) => void
}) {
  const t = useT()
  const [version, setVersion] = useState('')
  const [options, setOptions] = useState<string[]>([])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  // A string key keeps the set stable across realtime refreshes, so the chosen version is not reset.
  const installedKey = (server?.apps ?? []).filter((a) => a.id === app?.id).map((a) => a.version).sort().join('\n')
  const installed = useMemo(() => new Set(installedKey ? installedKey.split('\n') : []), [installedKey])
  // Versions the server's OS has no packages for; empty while checking or if the check fails.
  const avail = useApi<{ unavailable: string[] }>(app && server?.online ? `/apps/${encodeURIComponent(app.id)}/availability` : null)
  const unavailableKey = (avail.data?.unavailable ?? []).join('\n')
  const unavailable = useMemo(() => new Set(unavailableKey ? unavailableKey.split('\n') : []), [unavailableKey])

  useEffect(() => {
    if (!app) return
    setOptions((app.options ?? []).filter((o) => o.default).map((o) => o.id))
    setError('')
  }, [app])

  useEffect(() => {
    if (!app) return
    const ok = (v: string) => !installed.has(v) && !unavailable.has(v)
    setVersion((cur) => (cur && app.versions.includes(cur) && ok(cur) ? cur : (app.versions.find(ok) ?? app.versions[0])))
  }, [app, installed, unavailable])

  if (!app) return null
  const up = catalog.upstream[app.id] ?? {}
  const appName = (id: string) => catalog.apps.find((a) => a.id === id)?.name ?? id
  const conflicts = (app.conflicts ?? []).filter((c) => server?.apps.some((a) => a.id === c))
  const missing = (app.requires ?? []).filter((r) => !server?.apps.some((a) => a.id === r))

  const submit = async () => {
    if (!server) return
    setBusy(true)
    setError('')
    try {
      const job = await api.post<{ id: string }>('/apps/action', { action: 'install', app: app.id, version, options })
      onQueued(job.id)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      title={t('Install {name}', { name: app.name })}
      size="lg"
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('Cancel')}
          </Button>
          <Button loading={busy} disabled={!server?.online || installed.has(version) || unavailable.has(version) || conflicts.length > 0 || missing.length > 0} onClick={submit}>
            {t('Install')}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {error && <Alert>{error}</Alert>}
        {!server?.online && <Alert tone="warn">{t('The server agent is offline. Installs need a connected agent.')}</Alert>}
        {conflicts.length > 0 && <Alert tone="warn">{t('Conflicts with installed {v1}. Remove it first.', { v1: conflicts.map(appName).join(', ') })}</Alert>}
        {missing.length > 0 && <Alert tone="warn">{t('Requires {v1}: install it first.', { v1: missing.map(appName).join(', ') })}</Alert>}
        <Field label={t('Version')} htmlFor="app-version">
          <Select id="app-version" value={version} onChange={(e) => setVersion(e.target.value)}>
            {app.versions.map((v) => (
              <option key={v} value={v} disabled={installed.has(v) || unavailable.has(v)}>
                {v}
                {up[v] ? t(' - latest {latest}', { latest: up[v].latest }) : ''}
                {up[v]?.eol ? t(' (end of life)') : ''}
                {installed.has(v) ? t(' (installed)') : ''}
                {unavailable.has(v) && !installed.has(v) ? t(' (not available for this OS)') : ''}
              </option>
            ))}
          </Select>
        </Field>
        {avail.loading && <p className="text-xs text-muted">{t('Checking which versions this server can install…')}</p>}
        {unavailable.size > 0 && (
          <p className="text-xs text-muted">
            {t('Not offered for {os} by the package repositories yet: {v1}.', { os: server?.os_version ? `${server.os} ${server.os_version}` : (server?.os ?? ''), v1: app.versions.filter((v) => unavailable.has(v)).join(', ') })}
          </p>
        )}
        {up[version]?.eol && <Alert tone="warn">{t('This branch no longer receives security updates upstream. Prefer a supported version.')}</Alert>}
        {app.options && app.options.length > 0 && (
          <fieldset>
            <legend className="mb-1.5 text-[13px] font-medium">{t('Extensions')}</legend>
            <div className="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
              {app.options.map((o) => (
                <Checkbox
                  key={o.id}
                  label={o.name}
                  checked={options.includes(o.id)}
                  onChange={(e) => setOptions((cur) => (e.target.checked ? [...cur, o.id] : cur.filter((x) => x !== o.id)))}
                />
              ))}
            </div>
          </fieldset>
        )}
        <p className="flex items-start gap-2 text-xs text-muted">
          <ShieldCheck className="mt-px size-4 shrink-0 text-ok-text" aria-hidden />
          {t('Downloaded from {source}. Repository keys and checksums are verified by the agent.', { source: app.source })}
        </p>
      </div>
    </Modal>
  )
}

export default function AppStore() {
  const t = useT()
  const { panelName } = useBranding()
  useDocumentTitle(t('App Store'), panelName)
  const { can } = useAuth()
  const toast = useToast()
  const rt = useRealtime()
  const [params, setParams] = useSearchParams()
  const catalog = useApi<Catalog>('/apps')
  const server = useApi<Server>('/server')
  const [category, setCategory] = useState('all')
  const [installing, setInstalling] = useState<CatalogApp | null>(null)
  const [managing, setManaging] = useState<CatalogApp | null>(null)
  const [jobId, setJobId] = useState<string | null>(null)
  const [refreshing, setRefreshing] = useState(false)
  const reloadServer = server.reload

  useRealtimeEvent(
    useCallback(
      (e: RtEvent) => {
        if (e.type === 'server.apps' || e.type === 'server.online') reloadServer()
      },
      [reloadServer],
    ),
  )

  // Deep link from the dashboard: /apps?install=nginx
  const wanted = params.get('install')
  useEffect(() => {
    if (!wanted || !catalog.data || !server.data) return
    const app = catalog.data.apps.find((a) => a.id === wanted)
    setParams({}, { replace: true })
    if (!app) return
    if (server.data.apps?.some((x) => x.id === app.id) && !app.multi) setManaging(app)
    else setInstalling(app)
  }, [wanted, catalog.data, server.data, setParams])

  if ((catalog.loading && !catalog.data) || (server.loading && !server.data)) return <Loading />
  if (catalog.error) return <Alert>{catalog.error}</Alert>
  if (!catalog.data) return null
  const cat = catalog.data
  const apps = cat.apps.filter((a) => category === 'all' || (category === 'installed' ? server.data?.apps?.some((x) => x.id === a.id) : a.category === category))
  const manage = can('apps.manage')
  const live = server.data?.id ? { ...server.data, online: rt.online ?? server.data.online } : undefined

  return (
    <>
      <PageHeader
        title={t('App Store')}
        description={t('Everything this server runs is installed from here, from each project\'s official source, and can be configured and updated later.')}
        actions={
          manage && (
            <Button
              variant="secondary"
              loading={refreshing}
              icon={<RefreshCw className="size-4" />}
              onClick={async () => {
                setRefreshing(true)
                try {
                  const r = await api.post<{ updated: number; errors: number }>('/apps/refresh')
                  toast(r.errors ? 'info' : 'ok', t('Checked {updated} versions{v1}', { updated: r.updated, v1: r.errors ? `, ${r.errors} sources unreachable` : '' }))
                  catalog.reload()
                } catch (e) {
                  toast('danger', errorMessage(e))
                } finally {
                  setRefreshing(false)
                }
              }}
            >
              {t('Check versions')}
            </Button>
          )
        }
      />
      {!live && <Alert tone="warn">{t('The server agent is not connected yet.')}</Alert>}
      <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap gap-1.5" role="group" aria-label={t('Filter by category')}>
          {[{ id: 'all', name: tt('All') }, { id: 'installed', name: tt('Installed') }, ...cat.categories.map((c) => ({ ...c, name: tt(c.name) }))].map((c) => (
            <button
              key={c.id}
              type="button"
              aria-pressed={category === c.id}
              onClick={() => setCategory(c.id)}
              className={cx(
                'h-8 rounded-lg border px-3 text-[13px] font-medium transition-colors',
                category === c.id ? 'border-primary bg-primary-soft text-primary-text' : 'border-border bg-surface text-muted hover:text-fg',
              )}
            >
              {c.name}
            </button>
          ))}
        </div>
        <span className="text-xs text-subtle">{t('Upstream versions checked')} {cat.checked_at ? ago(cat.checked_at) : 'never'}</span>
      </div>
      {apps.length === 0 ? (
        <Card>
          <EmptyState icon={<Package className="size-6" />} title={category === 'installed' ? t('Nothing installed yet') : t('No apps in this category')} />
        </Card>
      ) : (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          {apps.map((a) => {
            const inst = live?.apps.filter((x) => x.id === a.id) ?? []
            const up = cat.upstream[a.id] ?? {}
            const down = inst.filter((x) => x.status && x.status !== 'active')
            return (
              <Card key={a.id} className="flex h-full flex-col p-5">
                <div className="flex items-start gap-3">
                  <AppLogo id={a.id} name={a.name} />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <h3 className="truncate font-semibold">{a.name}</h3>
                      <a href={a.homepage} target="_blank" rel="noopener noreferrer" className="text-subtle hover:text-fg" aria-label={t('{name} homepage', { name: a.name })}>
                        <ExternalLink className="size-3.5" />
                      </a>
                    </div>
                    <p className="text-xs text-subtle">{cat.categories.find((c) => c.id === a.category)?.name}</p>
                  </div>
                </div>
                <p className="mt-3 line-clamp-2 min-h-10 text-[13px] text-muted">{tt(a.description)}</p>
                <div className="mt-3 flex flex-wrap gap-1.5">
                  {a.versions.slice(0, 6).map((v) => (
                    <Badge key={v} tone={inst.some((x) => x.version === v) ? 'ok' : up[v]?.eol ? 'danger' : 'neutral'}>
                      {v}
                      {up[v] && up[v].latest !== v && <span className="font-normal opacity-75">· {up[v].latest}</span>}
                    </Badge>
                  ))}
                  {a.versions.length > 6 && <Badge>+{a.versions.length - 6}</Badge>}
                </div>
                <p className="mt-3 mb-4 truncate text-xs text-subtle" title={a.source}>
                  {t('Source: {source}', { source: a.source })}
                </p>
                <div className="mt-auto flex items-center justify-between gap-2 border-t border-border pt-4">
                  {inst.length ? (
                    down.length ? (
                      <span className="inline-flex items-center gap-1.5 text-xs font-medium text-warn-text">
                        <AlertTriangle className="size-4" aria-hidden /> {down.map((x) => `${x.version} ${tt(x.status ?? "")}`).join(', ')}
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-1.5 text-xs font-medium text-ok-text">
                        <CheckCircle2 className="size-4" aria-hidden /> {t('Installed {v1}', { v1: inst.map((x) => x.version).join(', ') })}
                      </span>
                    )
                  ) : (
                    <span className="text-xs text-subtle">{t('Not installed')}</span>
                  )}
                  {manage && (
                    <div className="flex gap-2">
                      {inst.length > 0 && (
                        <Button size="sm" variant="secondary" icon={<Settings2 className="size-3.5" />} onClick={() => setManaging(a)}>
                          {t('Manage')}
                        </Button>
                      )}
                      {(!inst.length || a.multi) && (
                        <Button size="sm" disabled={!live} onClick={() => setInstalling(a)}>
                          {inst.length ? t('Add version') : t('Install')}
                        </Button>
                      )}
                    </div>
                  )}
                </div>
              </Card>
            )
          })}
        </div>
      )}
      {installing && (
        <InstallModal
          key={installing?.id}
          app={installing}
          server={live}
          catalog={cat}
          onClose={() => setInstalling(null)}
          onQueued={(id) => {
            setInstalling(null)
            setJobId(id)
          }}
        />
      )}
      {managing && live && <ManageModal app={managing} server={live} catalog={cat} onClose={() => setManaging(null)} onJob={setJobId} />}
      <JobLogModal jobId={jobId} onClose={() => setJobId(null)} />
    </>
  )
}
