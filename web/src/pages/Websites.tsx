import { useCallback, useMemo, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { FolderOpen, Globe, Lock, LockOpen, Plus, Search, Settings2, Trash2 } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { useBranding } from '../lib/branding'
import { useApi, useDocumentTitle, usePollWhile } from '../lib/hooks'
import { useLive } from '../lib/live'
import { tt, useT } from '../lib/i18n'
import { useRealtimeEvent, type RtEvent } from '../lib/realtime'
import { dateTime } from '../lib/format'
import type { Database, Job, Server, Site } from '../lib/types'
import { dbEngines, freeDbName, siteDbBase } from '../lib/dbname'
import { Credentials } from '../components/dbcredentials'
import { emptySiteForm, formToBody, isAppType, runtimeInfo, SiteFields, type SiteFormValue } from '../components/siteform'
import { JobProgress } from '../components/jobs'
import { DeleteSiteModal } from '../components/sitedelete'
import { Sparkline } from '../components/charts'
import { Alert, Badge, Button, Card, Checkbox, cx, EmptyState, Field, IconButton, Input, LiveStamp, Loading, Modal, PageHeader, Select, Table, useToast } from '../components/ui'
import { rowProps } from '../components/datatable'

export function SiteStatus({ site }: { site: Site }) {
  const t = useT()
  if (site.status === 'pending') return <Badge tone="primary">{t('Applying…')}</Badge>
  if (site.status === 'deleting') return <Badge tone="warn">{t('Deleting…')}</Badge>
  if (site.status === 'error') return <Badge tone="danger">{t('Error')}</Badge>
  if (!site.enabled) return <Badge>{t('Disabled')}</Badge>
  return <Badge tone="ok">{t('Active')}</Badge>
}

export function SSLBadge({ site }: { site: Site }) {
  const t = useT()
  if (!site.ssl)
    return (
      <span className="inline-flex items-center gap-1 text-xs text-subtle">
        <LockOpen className="size-3.5" aria-hidden /> {t('No SSL')}
      </span>
    )
  const days = site.ssl_expires_at ? Math.floor((site.ssl_expires_at - Date.now() / 1000) / 86400) : null
  return (
    <span className={cx('inline-flex items-center gap-1 text-xs font-medium', days !== null && days < 14 ? 'text-warn-text' : 'text-ok-text')} title={site.ssl_expires_at ? t('Expires {date}', { date: dateTime(site.ssl_expires_at) }) : undefined}>
      <Lock className="size-3.5" aria-hidden /> {days !== null ? t('{n} days left', { n: days }) : 'SSL'}
    </span>
  )
}

export function siteTypeLabel(s: Site) {
  if (s.type === 'php') return `PHP ${s.php_version}${s.preset !== 'default' ? ` · ${s.preset === 'laravel' ? 'Laravel' : 'WordPress'}` : ''}`
  if (s.type === 'proxy') return `Proxy → ${s.proxy_url.replace('http://', '')}`
  if (s.type === 'node' || s.type === 'python' || s.type === 'go') return `${runtimeInfo[s.type].name} ${s.runtime_version} · :${s.app_port}`
  if (s.type === 'compose') return `Docker Compose · :${s.app_port}`
  return tt('Static')
}

type NewDb = { db: Database; password: string; port?: number }

function CreateSite({
  server,
  onClose,
  onCreated,
}: {
  server?: Server
  onClose: () => void
  onCreated: (site: Site, job: Job, db?: NewDb, dbError?: string) => void
}) {
  const t = useT()
  const toast = useToast()
  const { can } = useAuth()
  const [form, setForm] = useState<SiteFormValue>(() => emptySiteForm(server))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const engines = dbEngines(server)
  const canDb = can('sites.manage') && engines.length > 0
  const [starter, setStarter] = useState(false)
  // The sample Compose project starts right away, which needs the Docker permission.
  const starterOK = isAppType(form.type) || (formToBody(form).doc_root === '.' && form.type !== 'proxy')
  const [db, setDb] = useState({ on: false, engine: engines[0]?.engine ?? 'mysql', name: '', edited: false })
  const existing = useApi<{ databases: Database[] }>(canDb ? '/databases' : null)
  const taken = (existing.data?.databases ?? []).flatMap((d) => [d.name, d.username])
  const dbName = db.edited ? db.name : form.domain.trim() ? freeDbName(siteDbBase(form.domain.trim()), taken) : ''
  const dbTaken = taken.includes(dbName)
  const submit = async () => {
    setBusy(true)
    setError('')
    try {
      const r = await api.post<{ site: Site; job: Job }>('/sites', { ...formToBody(form), starter_page: starter && starterOK })
      let created: NewDb | undefined
      let dbError: string | undefined
      if (db.on && canDb) {
        try {
          const d = await api.post<{ database: Database; password: string }>('/databases', { engine: db.engine, name: dbName, username: dbName, password: '', site_id: r.site.id, note: '' })
          created = { db: d.database, password: d.password, port: engines.find((e) => e.engine === db.engine)?.port }
        } catch (e) {
          dbError = errorMessage(e)
        }
      }
      onCreated(r.site, r.job, created, dbError)
    } catch (e) {
      setError(errorMessage(e))
      toast('danger', errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      onClose={onClose}
      title={t('Add website')}
      description={t('Creates the Nginx site, an isolated Linux user and PHP-FPM pool, and /www/wwwroot/<domain>.')}
      size="lg"
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('Cancel')}
          </Button>
          <Button loading={busy} disabled={!form.domain.trim() || (db.on && (dbName.length < 2 || dbTaken))} onClick={submit}>
            {t('Create website')}
          </Button>
        </>
      }
    >
      <form
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
        className="space-y-4"
      >
        {error && <Alert>{t(error)}</Alert>}
        <SiteFields value={form} onChange={setForm} server={server} isNew />
        {starterOK && (
          <div className="rounded-lg border border-border p-3">
            <Checkbox
              label={isAppType(form.type) ? t('Create a sample app') : t('Create a starter page (index.html)')}
              description={t('Shows a "{domain} is ready" page so you can check the website works. Leave it off to start with an empty folder.', { domain: form.domain.trim() || 'domain' })}
              checked={starter}
              onChange={(e) => setStarter(e.target.checked)}
            />
          </div>
        )}
        {canDb && (
          <div className="space-y-3 rounded-lg border border-border p-3">
            <Checkbox
              label={t('Also create a database')}
              description={t('A database and a user that can only access it, linked to this website. The password can be shown and copied later in Databases.')}
              checked={db.on}
              onChange={(e) => setDb({ ...db, on: e.target.checked })}
            />
            {db.on && (
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Field label={t('Engine')} htmlFor="site-db-engine">
                  <Select id="site-db-engine" value={db.engine} onChange={(e) => setDb({ ...db, engine: e.target.value as Database['engine'] })}>
                    {engines.map((e) => (
                      <option key={e.engine} value={e.engine}>
                        {e.engine === 'mysql' ? 'MariaDB / MySQL' : 'PostgreSQL'}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field
                  label={t('Database and user name')}
                  htmlFor="site-db-name"
                  hint={
                    <>
                      {dbTaken ? <span className="text-danger-text">{t('This name is already used.')}</span> : t('Lowercase letters, digits and _')}{' '}
                      <button type="button" className="font-medium text-primary-text hover:underline" onClick={() => setDb({ ...db, edited: true, name: freeDbName(siteDbBase(form.domain.trim() || 'db'), [...taken, dbName]) })}>
                        {t('Generate')}
                      </button>
                    </>
                  }
                >
                  <Input
                    id="site-db-name"
                    value={dbName}
                    autoComplete="off"
                    spellCheck={false}
                    placeholder="example_com"
                    onChange={(e) => setDb({ ...db, edited: true, name: e.target.value.toLowerCase().replace(/[^a-z0-9_]/g, '_').slice(0, 32) })}
                  />
                </Field>
              </div>
            )}
          </div>
        )}
        <button type="submit" hidden />
      </form>
    </Modal>
  )
}

export default function Websites() {
  const { panelName } = useBranding()
  const t = useT()
  useDocumentTitle(t('Websites'), panelName)
  const { can } = useAuth()
  const navigate = useNavigate()
  const sites = useApi<Site[]>('/sites')
  const server = useApi<Server>('/server')
  const [q, setQ] = useState('')
  const [creating, setCreating] = useState(false)
  const [job, setJob] = useState<{ id: string; site: string; db?: NewDb } | null>(null)
  const [creds, setCreds] = useState<(NewDb & { site?: string }) | null>(null)
  const [deleting, setDeleting] = useState<Site | null>(null)
  const toast = useToast()
  const reload = sites.reload
  const traffic = useApi<Record<string, Traffic>>(sites.data?.length ? '/sites/traffic' : null)
  // Traffic follows the access logs; the list catches status, SSL and other admins' changes.
  const updatedAt = useLive(traffic.reload, { enabled: !!sites.data?.length, every: 15_000 })
  useLive(reload, { every: 30_000 })
  useRealtimeEvent(useCallback((e: RtEvent) => e.type === 'job.done' && (e.data as Job).site_id && reload(), [reload]))
  usePollWhile(!!sites.data?.some((s) => s.status === 'pending' || s.status === 'deleting'), reload)

  const list = useMemo(
    () =>
      (sites.data ?? []).filter((s) => !q || s.domain.includes(q.toLowerCase()) || s.aliases.some((a) => a.includes(q.toLowerCase()))),
    [sites.data, q],
  )

  if (sites.loading && !sites.data) return <Loading />
  if (sites.error) return <Alert>{sites.error}</Alert>
  const hasNginx = server.data?.apps?.some((a) => a.id === 'nginx')
  const create = can('sites.create')

  return (
    <>
      <PageHeader
        title={t('Websites')}
        description={t('Every website gets its own Linux user, PHP-FPM pool and folder under /www/wwwroot.')}
        actions={
          <div className="flex flex-wrap items-center gap-3">
            {list.length > 0 && <LiveStamp at={updatedAt} />}
            {create && (
            <Button icon={<Plus className="size-4" />} disabled={!hasNginx} title={hasNginx ? undefined : t('Install Nginx first')} onClick={() => setCreating(true)}>
              {t('Add website')}
            </Button>
            )}
          </div>
        }
      />
      {server.data && !hasNginx && (
        <div className="mb-5">
          <Alert tone="info">
            {t('Websites need a web server.')}{' '}
            {can('apps.manage') ? (
              <Link to="/apps?install=nginx" className="font-medium underline">
                {t('Install Nginx from the App Store')}
              </Link>
            ) : (
              t('Ask an administrator to install Nginx from the App Store.')
            )}
          </Alert>
        </div>
      )}
      {(sites.data?.length ?? 0) > 0 && (
        <div className="mb-4 flex flex-wrap items-center gap-3">
          <div className="relative w-full sm:w-72">
            <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-subtle" aria-hidden />
            <Input aria-label={t('Search websites')} className="pl-9" placeholder={t('Search domains')} value={q} onChange={(e) => setQ(e.target.value)} />
          </div>
        </div>
      )}
      <Card>
        {list.length === 0 ? (
          <EmptyState
            icon={<Globe className="size-6" />}
            title={t(sites.data?.length ? 'No websites match' : 'No websites yet')}
            description={t(sites.data?.length ? 'Try another search.' : create ? 'Add a domain to create its web root, PHP pool and Nginx configuration.' : 'An administrator has not assigned any website to you yet.')}
            action={
              !sites.data?.length && create && hasNginx ? (
                <Button icon={<Plus className="size-4" />} onClick={() => setCreating(true)}>
                  {t('Add website')}
                </Button>
              ) : undefined
            }
          />
        ) : (
          <Table>
            <thead>
              <tr>
                <th>{t('Domain')}</th>
                <th>{t('Type')}</th>
                <th>SSL</th>
                <th>{t('Status')}</th>
                <th className="hidden sm:table-cell">{t('Requests · 24h')}</th>
                <th className="text-right">{t('Actions')}</th>
              </tr>
            </thead>
            <tbody>
              {list.map((s) => {
                return (
                  <tr key={s.id} {...rowProps(() => navigate(`/websites/${s.id}`))}>
                    <td>
                      <Link to={`/websites/${s.id}`} className="font-medium hover:text-primary-text" onClick={(e) => e.stopPropagation()}>
                        {s.domain}
                      </Link>
                      {s.aliases.length > 0 && <div className="text-xs text-subtle">{t(s.aliases.length > 1 ? '+{n} aliases' : '+{n} alias', { n: s.aliases.length })}</div>}
                      {traffic.data?.[s.id] && (
                        <div className="text-xs text-subtle sm:hidden">{t('{n} requests · 24h', { n: compact.format(traffic.data[s.id].requests) })}</div>
                      )}
                    </td>
                    <td className="text-muted">{siteTypeLabel(s)}</td>
                    <td>
                      <SSLBadge site={s} />
                    </td>
                    <td>
                      <SiteStatus site={s} />
                    </td>
                    <td className="hidden sm:table-cell">
                      <TrafficCell t={traffic.data?.[s.id]} loading={traffic.loading && !traffic.data} />
                    </td>
                    <td className="text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-0.5">
                        <Link to={`/websites/${s.id}`} aria-label={t('Manage {domain}', { domain: s.domain })} title={t('Manage')} className="inline-flex size-8 items-center justify-center rounded-lg text-muted hover:bg-surface-2 hover:text-fg">
                          <Settings2 className="size-4" aria-hidden />
                        </Link>
                        {can('files') && (
                          <Link to={`/files?site=${s.id}`} aria-label={t('Files of {domain}', { domain: s.domain })} title={t('Files')} className="inline-flex size-8 items-center justify-center rounded-lg text-muted hover:bg-surface-2 hover:text-fg">
                            <FolderOpen className="size-4" aria-hidden />
                          </Link>
                        )}
                        {create && (
                          <IconButton label={t('Delete {domain}', { domain: s.domain })} className="size-8 hover:bg-danger-soft hover:text-danger-text" disabled={s.status === 'deleting'} onClick={() => setDeleting(s)}>
                            <Trash2 className="size-4" />
                          </IconButton>
                        )}
                      </div>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </Table>
        )}
      </Card>
      {creating && (
        <CreateSite
          server={server.data ?? undefined}
          onClose={() => setCreating(false)}
          onCreated={(site, j, db, dbError) => {
            setCreating(false)
            reload()
            setJob({ id: j.id, site: site.id, db })
            if (dbError) toast('danger', t('The website was created, but not its database: {v0}', { v0: dbError }))
          }}
        />
      )}
      {deleting && (
        <DeleteSiteModal
          key={deleting.id}
          site={deleting}
          onClose={() => {
            setDeleting(null)
            reload()
          }}
          onDeleted={() => {
            setDeleting(null)
            reload()
          }}
        />
      )}
      <JobProgress
        jobId={job?.id ?? null}
        onClose={() => {
          const id = job?.site
          setJob(null)
          if (job?.db) setCreds({ ...job.db, site: id })
          else if (id) navigate(`/websites/${id}`)
        }}
      />
      <Credentials
        info={creds}
        onClose={() => {
          const id = creds?.site
          setCreds(null)
          if (id) navigate(`/websites/${id}`)
        }}
      />
    </>
  )
}

interface Traffic {
  requests: number
  errors: number
  series: number[]
  approx?: boolean
}

const compact = new Intl.NumberFormat(undefined, { notation: 'compact', maximumFractionDigits: 1 })

/** Requests in the last 24 hours: total, 5xx count and an hourly trend line. */
function TrafficCell({ t, loading }: { t?: Traffic; loading: boolean }) {
  const tr = useT()
  if (!t) return <span className="text-subtle">{loading ? '…' : '-'}</span>
  // The current hour is still filling up; leaving it out avoids a false drop at the end.
  const line = t.series.length > 2 ? t.series.slice(0, -1) : t.series
  const peak = Math.max(1, ...t.series)
  const label = tr('{n} requests in 24 hours', { n: t.requests.toLocaleString() }) +
    (t.errors ? tr(', {n} server errors', { n: t.errors.toLocaleString() }) : '') +
    tr(', peak {n} per hour', { n: peak.toLocaleString() })
  return (
    <div className="flex items-center gap-3" title={label} aria-label={label} role="img">
      <div className="w-24 shrink-0 lg:w-32">
        <Sparkline values={line} max={Math.max(1, ...line)} height={28} />
      </div>
      <div className="min-w-[3.5rem] text-right leading-tight tabular-nums">
        <div className="font-medium text-fg">
          {t.approx ? '≥' : ''}
          {compact.format(t.requests)}
        </div>
        {t.errors > 0 && <div className="text-xs text-danger-text">{compact.format(t.errors)} 5xx</div>}
      </div>
    </div>
  )
}
