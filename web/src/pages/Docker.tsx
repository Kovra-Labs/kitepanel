import { useCallback, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { Box, Download, Eraser, FileCode, Pause, Play, Plus, RefreshCw, RotateCw, ScrollText, Square, Trash2 } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useBranding } from '../lib/branding'
import { useApi, useDocumentTitle } from '../lib/hooks'
import { useRealtimeEvent, type RtEvent } from '../lib/realtime'
import { bytes, ago } from '../lib/format'
import type { Job } from '../lib/types'
import { Alert, Badge, Button, Card, CardHeader, Checkbox, ConfirmModal, EmptyState, Field, IconButton, Input, Loading, Modal, PageHeader, Tabs, Textarea, cx, useToast } from '../components/ui'
import { DataTable, type Column } from '../components/datatable'
import { tt, useT } from '../lib/i18n'

interface Info {
  installed: boolean
  running?: boolean
  version?: string
  containers?: number
  running_containers?: number
  stopped?: number
  images?: number
  cpus?: number
  memory?: number
}
interface Container {
  id: string
  name: string
  image: string
  state: string
  status: string
  created: number
  ports: string[]
  project?: string
}
interface Image {
  id: string
  tags: string[]
  size: number
  created: number
  used: number
}
interface Volume {
  name: string
  driver: string
  project?: string
  used: number
}
interface Network {
  id: string
  name: string
  driver: string
  subnet: string
  builtin: boolean
  used: number
}
interface Project {
  name: string
  running: number
  containers: number
  managed: boolean
  modified?: number
}

type Tab = 'containers' | 'compose' | 'images' | 'volumes' | 'networks'

const stateTone = (s: string) => (s === 'running' ? 'ok' : s === 'paused' || s === 'restarting' ? 'warn' : s === 'dead' ? 'danger' : 'neutral')

const sampleCompose = `services:
  app:
    image: nginx:1.27-alpine
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:80"   # bind to localhost, then proxy a website to it
`

/** Tracks queued jobs and reloads when they finish. */
function useJobs(onDone: () => void) {
  const t = useT()
  const toast = useToast()
  const [ids] = useState(() => new Set<string>())
  useRealtimeEvent(
    useCallback(
      (e: RtEvent) => {
        if (e.type !== 'job.done') return
        const j = e.data as Job
        if (!ids.delete(j.id)) return
        toast(j.status === 'success' ? 'ok' : 'danger', j.status === 'success' ? t('Done') : j.error || t('The job failed. See Activity.'))
        onDone()
      },
      [ids, onDone, toast],
    ),
  )
  return async (url: string, body: object = {}) => {
    const j = await api.post<Job>(url, body)
    ids.add(j.id)
    toast('ok', t('Started. Follow the output in Activity.'))
  }
}

function useAction(reload: () => void) {
  const toast = useToast()
  return async (fn: () => Promise<unknown>, ok?: string) => {
    try {
      await fn()
      if (ok) toast('ok', ok)
    } catch (e) {
      toast('danger', errorMessage(e))
    }
    reload()
  }
}

function LogsModal({ id, onClose }: { id: string; onClose: () => void }) {
  const tr = useT()
  const [tail, setTail] = useState(300)
  const res = useApi<{ output: string }>(`/docker/containers/${encodeURIComponent(id)}/logs?tail=${tail}`)
  return (
    <Modal
      open
      size="lg"
      onClose={onClose}
      title={tr('Logs · {id}', { id })}
      footer={
        <>
          <Button variant="secondary" onClick={() => setTail((t) => Math.min(t * 4, 5000))} disabled={tail >= 5000}>
            {tr('Show more')}
          </Button>
          <Button variant="secondary" icon={<RefreshCw className="size-3.5" />} loading={res.loading} onClick={res.reload}>
            {tr('Refresh')}
          </Button>
          <Button onClick={onClose}>{tr('Close')}</Button>
        </>
      }
    >
      {res.error && <Alert>{res.error}</Alert>}
      <pre className="h-[60vh] overflow-auto rounded-lg bg-term p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all text-term-fg">
        {res.data?.output || tt(res.loading ? 'Loading…' : 'No output.')}
      </pre>
    </Modal>
  )
}

function Containers() {
  const t = useT()
  const list = useApi<Container[]>('/docker/containers')
  const act = useAction(list.reload)
  const [logs, setLogs] = useState<string | null>(null)
  const [remove, setRemove] = useState<Container | null>(null)
  const call = (c: Container, a: string) => act(() => api.post(`/docker/containers/${encodeURIComponent(c.id)}/${a}`))
  const cols: Column<Container>[] = [
    {
      key: 'name',
      header: 'Name',
      primary: true,
      cell: (c) => (
        <span className="flex min-w-0 flex-col">
          <span className="truncate font-medium">{c.name}</span>
          <span className="truncate font-mono text-xs text-subtle">{c.id}</span>
        </span>
      ),
    },
    { key: 'state', header: 'State', cell: (c) => <Badge tone={stateTone(c.state)}>{c.status}</Badge> },
    { key: 'image', header: 'Image', className: 'max-w-64 truncate', cell: (c) => <span className="font-mono text-xs" title={c.image}>{c.image}</span> },
    { key: 'ports', header: 'Ports', className: 'max-w-56', cell: (c) => <span className="font-mono text-xs text-muted">{c.ports.length ? c.ports.join(', ') : '-'}</span> },
    { key: 'project', header: 'Project', hideMobile: true, cell: (c) => <span className="text-muted">{c.project || '-'}</span> },
    {
      key: 'actions',
      header: <span className="sr-only">{t('Actions')}</span>,
      align: 'right',
      cell: (c) => (
        <span className="inline-flex gap-0.5">
          {c.state === 'running' ? (
            <>
              <IconButton label={t('Stop {name}', { name: c.name })} onClick={() => call(c, 'stop')}>
                <Square className="size-4" />
              </IconButton>
              <IconButton label={t('Pause {name}', { name: c.name })} onClick={() => call(c, 'pause')}>
                <Pause className="size-4" />
              </IconButton>
            </>
          ) : (
            <IconButton label={t('Start {name}', { name: c.name })} onClick={() => call(c, c.state === 'paused' ? 'unpause' : 'start')}>
              <Play className="size-4" />
            </IconButton>
          )}
          <IconButton label={t('Restart {name}', { name: c.name })} onClick={() => call(c, 'restart')}>
            <RotateCw className="size-4" />
          </IconButton>
          <IconButton label={t('Logs of {name}', { name: c.name })} onClick={() => setLogs(c.id)}>
            <ScrollText className="size-4" />
          </IconButton>
          <IconButton label={t('Remove {name}', { name: c.name })} onClick={() => setRemove(c)}>
            <Trash2 className="size-4" />
          </IconButton>
        </span>
      ),
    },
  ]
  return (
    <Card>
      <CardHeader
        title={t('Containers')}
        description={t('Create containers with a Compose project; manage any container here.')}
        actions={
          <IconButton label={t('Refresh')} onClick={list.reload}>
            <RefreshCw className={cx('size-4', list.loading && 'animate-spin')} />
          </IconButton>
        }
      />
      {list.error && <div className="p-4"><Alert>{list.error}</Alert></div>}
      <DataTable rows={list.data ?? []} columns={cols} rowKey={(c) => c.id} onRowClick={(c) => setLogs(c.id)} loading={list.loading} empty={t('No containers yet.')} />
      {logs && <LogsModal id={logs} onClose={() => setLogs(null)} />}
      <ConfirmModal
        open={!!remove}
        title={t('Remove {name}?', { name: remove?.name })}
        message={t('The container is stopped and deleted. Named volumes are kept.')}
        confirmLabel={t('Remove')}
        danger
        onClose={() => setRemove(null)}
        onConfirm={() => (remove ? act(() => api.post(`/docker/containers/${encodeURIComponent(remove.id)}/remove`), 'Removed') : undefined)}
      />
    </Card>
  )
}

function ProjectEditor({ name, onClose, onSaved }: { name: string | null; onClose: () => void; onSaved: (name: string, start: boolean) => void }) {
  const tr = useT()
  const existing = useApi<{ file: string; env: string; dir: string }>(name ? `/docker/projects/${name}` : null)
  const [pname, setPname] = useState(name ?? '')
  const [file, setFile] = useState<string | null>(name ? null : sampleCompose)
  const [env, setEnv] = useState<string | null>(name ? null : '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [warning, setWarning] = useState('')
  const fileVal = file ?? existing.data?.file ?? ''
  const envVal = env ?? existing.data?.env ?? ''
  const save = async (start: boolean) => {
    setBusy(true)
    setError('')
    setWarning('')
    try {
      const r = await api.put<{ warning?: string }>(`/docker/projects/${pname.trim()}`, { file: fileVal, env: envVal })
      if (r.warning) {
        setWarning(r.warning)
        return
      }
      onSaved(pname.trim(), start)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      open
      size="lg"
      onClose={onClose}
      title={name ? tr('Edit {name}', { name }) : tr('New Compose project')}
      description={tr('Saved to /opt/kitepanel/compose/{v0}/compose.yaml. Only root can read these files.', { v0: pname || '<name>' })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button variant="secondary" loading={busy} disabled={!pname.trim() || !fileVal.trim()} onClick={() => save(false)}>
            {tr('Save')}
          </Button>
          <Button loading={busy} disabled={!pname.trim() || !fileVal.trim()} onClick={() => save(true)}>
            {tr('Save & start')}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {error && <Alert>{error}</Alert>}
        {warning && <Alert tone="warn">{warning}</Alert>}
        {existing.error && <Alert>{existing.error}</Alert>}
        {!name && (
          <Field label={tr('Project name')} htmlFor="pj-name" hint={tr('Lowercase letters, digits, - and _.')}>
            <Input id="pj-name" className="font-mono text-[13px]" value={pname} maxLength={48} onChange={(e) => setPname(e.target.value.toLowerCase())} />
          </Field>
        )}
        {name && existing.loading && !existing.data ? (
          <Loading />
        ) : (
          <>
            <Field label="compose.yaml" htmlFor="pj-file">
              <Textarea
                id="pj-file"
                spellCheck={false}
                className="h-72 font-mono text-xs"
                value={fileVal}
                onChange={(e) => setFile(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Tab') {
                    e.preventDefault()
                    const t = e.currentTarget
                    const a = t.selectionStart
                    setFile(fileVal.slice(0, a) + '  ' + fileVal.slice(t.selectionEnd))
                    requestAnimationFrame(() => t.setSelectionRange(a + 2, a + 2))
                  }
                }}
              />
            </Field>
            <Field label={tr('.env (optional)')} htmlFor="pj-env" hint={tt('KEY=value per line; referenced as ${KEY} in compose.yaml.')}>
              <Textarea id="pj-env" spellCheck={false} className="h-24 font-mono text-xs" value={envVal} onChange={(e) => setEnv(e.target.value)} />
            </Field>
          </>
        )}
      </div>
    </Modal>
  )
}

function Compose() {
  const t = useT()
  const list = useApi<Project[]>('/docker/projects')
  const queue = useJobs(list.reload)
  const act = useAction(list.reload)
  const [edit, setEdit] = useState<string | null | undefined>(undefined)
  const [del, setDel] = useState<Project | null>(null)
  const [delVolumes, setDelVolumes] = useState(false)
  const op = (p: string, o: string, body: object = {}) => act(() => queue(`/docker/projects/${p}/${o}`, body))
  const cols: Column<Project>[] = [
    {
      key: 'name',
      header: 'Project',
      primary: true,
      cell: (p) => (
        <span className="flex items-center gap-2">
          <span className="font-medium">{p.name}</span>
          {!p.managed && <Badge>external</Badge>}
        </span>
      ),
    },
    {
      key: 'state',
      header: 'Containers',
      cell: (p) => (p.containers ? <Badge tone={p.running === p.containers ? 'ok' : p.running ? 'warn' : 'neutral'}>{`${p.running}/${p.containers} running`}</Badge> : <span className="text-muted">{t('Not started')}</span>),
    },
    { key: 'modified', header: 'Edited', cell: (p) => <span className="text-muted">{p.modified ? ago(p.modified) : '-'}</span> },
    {
      key: 'actions',
      header: <span className="sr-only">{t('Actions')}</span>,
      align: 'right',
      cell: (p) =>
        p.managed ? (
          <span className="inline-flex gap-0.5">
            <IconButton label={t('Edit {name}', { name: p.name })} onClick={() => setEdit(p.name)}>
              <FileCode className="size-4" />
            </IconButton>
            <IconButton label={t('Start {name}', { name: p.name })} onClick={() => op(p.name, 'up')}>
              <Play className="size-4" />
            </IconButton>
            <IconButton label={t('Stop {name}', { name: p.name })} onClick={() => op(p.name, 'down')}>
              <Square className="size-4" />
            </IconButton>
            <IconButton label={t('Restart {name}', { name: p.name })} onClick={() => op(p.name, 'restart')}>
              <RotateCw className="size-4" />
            </IconButton>
            <IconButton label={t('Pull images for {name}', { name: p.name })} onClick={() => op(p.name, 'pull')}>
              <Download className="size-4" />
            </IconButton>
            <IconButton label={t('Delete {name}', { name: p.name })} onClick={() => setDel(p)}>
              <Trash2 className="size-4" />
            </IconButton>
          </span>
        ) : (
          <span className="text-xs text-subtle">{t('Managed outside the panel')}</span>
        ),
    },
  ]
  return (
    <Card>
      <CardHeader
        title={t('Compose projects')}
        description={t('Each project is a compose.yaml run with docker compose. Bind ports to 127.0.0.1 and put a proxy website in front.')}
        actions={
          <Button size="sm" icon={<Plus className="size-4" />} onClick={() => setEdit(null)}>
            {t('New project')}
          </Button>
        }
      />
      {list.error && <div className="p-4"><Alert>{list.error}</Alert></div>}
      {list.data && list.data.length === 0 ? (
        <EmptyState icon={<Box className="size-5" />} title={t('No projects yet')} description={t('Create one from a compose.yaml.')} />
      ) : (
        <DataTable rows={list.data ?? []} columns={cols} rowKey={(p) => p.name} onRowClick={(p) => setEdit(p.name)} loading={list.loading} />
      )}
      {edit !== undefined && (
        <ProjectEditor
          name={edit}
          onClose={() => setEdit(undefined)}
          onSaved={(n, start) => {
            setEdit(undefined)
            if (start) op(n, 'up')
            else list.reload()
          }}
        />
      )}
      <ConfirmModal
        open={!!del}
        title={t('Delete project {name}?', { name: del?.name })}
        message={
          <div className="space-y-3">
            <p>{t('Its containers are stopped and removed, and the project folder is deleted.')}</p>
            <Checkbox label={t('Also delete its volumes (data is lost)')} checked={delVolumes} onChange={(e) => setDelVolumes(e.target.checked)} />
          </div>
        }
        confirmLabel={t('Delete project')}
        danger
        onClose={() => {
          setDel(null)
          setDelVolumes(false)
        }}
        onConfirm={() => (del ? op(del.name, 'delete', { volumes: delVolumes }) : undefined)}
      />
    </Card>
  )
}

function Images() {
  const t = useT()
  const list = useApi<Image[]>('/docker/images')
  const queue = useJobs(list.reload)
  const act = useAction(list.reload)
  const [image, setImage] = useState('')
  const [del, setDel] = useState<Image | null>(null)
  const [prune, setPrune] = useState(false)
  const [pruneVolumes, setPruneVolumes] = useState(false)
  const cols: Column<Image>[] = [
    {
      key: 'tags',
      header: 'Image',
      primary: true,
      cell: (i) => <span className="font-mono text-xs">{i.tags.length ? i.tags.join(', ') : <span className="text-subtle">{t('<untagged>')}</span>}</span>,
    },
    { key: 'id', header: 'ID', cell: (i) => <span className="font-mono text-xs text-muted">{i.id}</span> },
    { key: 'size', header: 'Size', align: 'right', cell: (i) => <span className="tabular-nums">{bytes(i.size)}</span> },
    { key: 'created', header: 'Created', cell: (i) => <span className="text-muted">{ago(i.created)}</span> },
    { key: 'used', header: 'In use', cell: (i) => (i.used ? <Badge tone="ok">{t('{used} container{v1}', { used: i.used, v1: i.used > 1 ? 's' : '' })}</Badge> : <span className="text-muted">{t('No')}</span>) },
    {
      key: 'actions',
      header: <span className="sr-only">{t('Actions')}</span>,
      align: 'right',
      cell: (i) => (
        <IconButton label={t('Remove {v0}', { v0: i.tags[0] ?? i.id })} disabled={i.used > 0} onClick={() => setDel(i)}>
          <Trash2 className="size-4" />
        </IconButton>
      ),
    },
  ]
  return (
    <div className="space-y-6">
      <Card className="p-5">
        <form
          className="flex flex-wrap items-end gap-3"
          onSubmit={(e) => {
            e.preventDefault()
            act(() => queue('/docker/pull', { image: image.trim() })).then(() => setImage(''))
          }}
        >
          <Field label={t('Pull an image')} htmlFor="pull" hint={t('e.g. nginx:1.27-alpine or ghcr.io/owner/app:tag')}>
            <Input id="pull" className="w-full font-mono text-[13px] sm:w-96" value={image} onChange={(e) => setImage(e.target.value)} />
          </Field>
          <Button type="submit" icon={<Download className="size-4" />} disabled={!image.trim()}>
            {t('Pull')}
          </Button>
          <Button type="button" variant="secondary" className="sm:ml-auto" icon={<Eraser className="size-4" />} onClick={() => setPrune(true)}>
            {t('Clean up')}
          </Button>
        </form>
      </Card>
      <Card>
        <CardHeader title={t('Images')} />
        {list.error && <div className="p-4"><Alert>{list.error}</Alert></div>}
        <DataTable rows={list.data ?? []} columns={cols} rowKey={(i) => i.id} loading={list.loading} empty={t('No images.')} />
      </Card>
      <ConfirmModal
        open={!!del}
        title={t('Remove {v0}?', { v0: del?.tags[0] ?? del?.id })}
        message={t('The image is deleted from this server. It can be pulled again later.')}
        confirmLabel={t('Remove')}
        danger
        onClose={() => setDel(null)}
        onConfirm={() => (del ? act(() => api.del(`/docker/images/${encodeURIComponent(del.id)}`), 'Removed') : undefined)}
      />
      <ConfirmModal
        open={prune}
        title={t('Clean up Docker?')}
        message={
          <div className="space-y-3">
            <p>{t('Removes stopped containers, unused networks, dangling images and the build cache.')}</p>
            <Checkbox label={t('Also remove unused volumes (data is lost)')} checked={pruneVolumes} onChange={(e) => setPruneVolumes(e.target.checked)} />
          </div>
        }
        confirmLabel={t('Clean up')}
        danger
        onClose={() => {
          setPrune(false)
          setPruneVolumes(false)
        }}
        onConfirm={() => act(() => queue('/docker/prune', { volumes: pruneVolumes }))}
      />
    </div>
  )
}

function Volumes() {
  const t = useT()
  const list = useApi<Volume[]>('/docker/volumes')
  const act = useAction(list.reload)
  const [del, setDel] = useState<Volume | null>(null)
  const cols: Column<Volume>[] = [
    { key: 'name', header: 'Volume', primary: true, className: 'max-w-96 truncate', cell: (v) => <span className="font-mono text-xs" title={v.name}>{v.name}</span> },
    { key: 'driver', header: 'Driver', cell: (v) => <span className="text-muted">{v.driver}</span> },
    { key: 'project', header: 'Project', cell: (v) => <span className="text-muted">{v.project || '-'}</span> },
    { key: 'used', header: 'In use', cell: (v) => (v.used ? <Badge tone="ok">{t('Yes')}</Badge> : <span className="text-muted">{t('No')}</span>) },
    {
      key: 'actions',
      header: <span className="sr-only">{t('Actions')}</span>,
      align: 'right',
      cell: (v) => (
        <IconButton label={t('Remove {name}', { name: v.name })} disabled={v.used > 0} onClick={() => setDel(v)}>
          <Trash2 className="size-4" />
        </IconButton>
      ),
    },
  ]
  return (
    <Card>
      <CardHeader title={t('Volumes')} description={t('Persistent data of containers.')} />
      {list.error && <div className="p-4"><Alert>{list.error}</Alert></div>}
      <DataTable rows={list.data ?? []} columns={cols} rowKey={(v) => v.name} loading={list.loading} empty={t('No volumes.')} />
      <ConfirmModal
        open={!!del}
        title={t('Delete volume {name}?', { name: del?.name })}
        message={t('All data in this volume is lost. This cannot be undone.')}
        confirmLabel={t('Delete volume')}
        danger
        onClose={() => setDel(null)}
        onConfirm={() => (del ? act(() => api.del(`/docker/volumes/${encodeURIComponent(del.name)}`), 'Deleted') : undefined)}
      />
    </Card>
  )
}

function Networks() {
  const t = useT()
  const list = useApi<Network[]>('/docker/networks')
  const act = useAction(list.reload)
  const [del, setDel] = useState<Network | null>(null)
  const cols: Column<Network>[] = [
    { key: 'name', header: 'Network', primary: true, cell: (n) => <span className="font-medium">{n.name}</span> },
    { key: 'driver', header: 'Driver', cell: (n) => <span className="text-muted">{n.driver}</span> },
    { key: 'subnet', header: 'Subnet', cell: (n) => <span className="font-mono text-xs text-muted">{n.subnet || '-'}</span> },
    { key: 'used', header: 'Containers', cell: (n) => <span className="tabular-nums">{n.used}</span> },
    {
      key: 'actions',
      header: <span className="sr-only">{t('Actions')}</span>,
      align: 'right',
      cell: (n) =>
        n.builtin ? (
          <span className="text-xs text-subtle">{t('Built-in')}</span>
        ) : (
          <IconButton label={t('Remove {name}', { name: n.name })} disabled={n.used > 0} onClick={() => setDel(n)}>
            <Trash2 className="size-4" />
          </IconButton>
        ),
    },
  ]
  return (
    <Card>
      <CardHeader title={t('Networks')} />
      {list.error && <div className="p-4"><Alert>{list.error}</Alert></div>}
      <DataTable rows={list.data ?? []} columns={cols} rowKey={(n) => n.id} loading={list.loading} empty={t('No networks.')} />
      <ConfirmModal
        open={!!del}
        title={t('Remove network {name}?', { name: del?.name })}
        message={t('Containers can no longer join it.')}
        confirmLabel={t('Remove')}
        danger
        onClose={() => setDel(null)}
        onConfirm={() => (del ? act(() => api.del(`/docker/networks/${encodeURIComponent(del.id)}`), 'Removed') : undefined)}
      />
    </Card>
  )
}

function Stat({ label, value }: { label: string; value: string | number }) {
  return (
    <Card className="p-4">
      <div className="text-[13px] text-muted">{label}</div>
      <div className="mt-1 text-2xl font-semibold tabular-nums">{value}</div>
    </Card>
  )
}

export default function Docker() {
  const tr = useT()
  const { panelName } = useBranding()
  useDocumentTitle(tr('Docker'), panelName)
  const [params, setParams] = useSearchParams()
  const info = useApi<Info>('/docker/info')
  const tabs: { value: Tab; label: string }[] = [
    { value: 'containers', label: tr('Containers') },
    { value: 'compose', label: tr('Compose') },
    { value: 'images', label: tr('Images') },
    { value: 'volumes', label: tr('Volumes') },
    { value: 'networks', label: tr('Networks') },
  ]
  const asked = params.get('tab') as Tab | null
  const tab = tabs.some((t) => t.value === asked) ? (asked as Tab) : 'containers'
  const i = info.data
  return (
    <>
      <PageHeader title={tr('Docker')} description={i?.version ? tr('Docker Engine {version}', { version: i.version }) : tr('Containers, Compose projects, images, volumes and networks.')} />
      {info.loading && !i ? (
        <Loading />
      ) : info.error ? (
        <Alert>{info.error}</Alert>
      ) : !i?.installed ? (
        <Card>
          <EmptyState
            icon={<Box className="size-5" />}
            title={tr('Docker is not installed')}
            description={tr('Install Docker Engine from the App Store, then come back here.')}
            action={
              <Link to="/apps">
                <Button>{tr('Open App Store')}</Button>
              </Link>
            }
          />
        </Card>
      ) : !i.running ? (
        <Alert tone="warn">{tr('Docker is installed but not running. Start the docker service from the App Store.')}</Alert>
      ) : (
        <>
          <div className="mb-6 grid grid-cols-2 gap-4 lg:grid-cols-4">
            <Stat label={tr('Running')} value={i.running_containers ?? 0} />
            <Stat label={tr('Stopped')} value={i.stopped ?? 0} />
            <Stat label={tr('Images')} value={i.images ?? 0} />
            <Stat label={tr('Host')} value={`${i.cpus ?? 0} CPU · ${bytes(i.memory ?? 0, 0)}`} />
          </div>
          <div className="mb-6">
            <Tabs value={tab} onChange={(t) => setParams({ tab: t }, { replace: true })} tabs={tabs} />
          </div>
          {tab === 'containers' && <Containers />}
          {tab === 'compose' && <Compose />}
          {tab === 'images' && <Images />}
          {tab === 'volumes' && <Volumes />}
          {tab === 'networks' && <Networks />}
        </>
      )}
    </>
  )
}
