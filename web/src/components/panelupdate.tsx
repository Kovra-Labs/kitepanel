import { useEffect, useState } from 'react'
import { ArrowUpCircle, Download, Info, RefreshCw, RotateCcw } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { useApi } from '../lib/hooks'
import { duration } from '../lib/format'
import { Alert, Button, ConfirmModal, CopyField, Modal, cx, useToast } from './ui'
import { useT } from '../lib/i18n'

const CACHE_KEY = 'kp-update-check'
const CACHE_MS = 6 * 3600_000

async function fetchUpdate(): Promise<UpdateInfo> {
  const r = await api.get<UpdateInfo>('/system/update')
  sessionStorage.setItem(CACHE_KEY, JSON.stringify({ at: Date.now(), r }))
  return r
}

function cachedUpdate(): UpdateInfo | null {
  try {
    const c = JSON.parse(sessionStorage.getItem(CACHE_KEY) ?? 'null') as { at: number; r: UpdateInfo } | null
    return c && Date.now() - c.at < CACHE_MS ? c.r : null
  } catch {
    return null
  }
}

/** Version button in the top bar: checks for panel updates in the background and opens the update dialog. */
export function UpdateMenu() {
  const t = useT()
  const { can } = useAuth()
  const allowed = can('panel.update')
  const [check, setCheck] = useState<UpdateInfo | null>(cachedUpdate)
  const [open, setOpen] = useState(false)
  useEffect(() => {
    if (allowed && !check) fetchUpdate().then(setCheck, () => {})
  }, [allowed, check])
  if (!allowed) return null
  const available = !!check?.available
  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className={cx(
          'inline-flex h-8 items-center gap-1.5 rounded-lg border px-2 text-xs font-medium transition-colors sm:px-2.5',
          available ? 'border-primary bg-primary-soft text-primary-text hover:bg-primary-soft-2' : 'border-border text-muted hover:bg-surface-2 hover:text-fg',
        )}
        aria-label={available ? t('Update available: {version}', { version: check?.release?.version }) : t('Panel version and updates')}
      >
        {available ? <ArrowUpCircle className="size-3.5" aria-hidden /> : <Info className="size-3.5 sm:hidden" aria-hidden />}
        <span className={available ? undefined : 'hidden sm:inline'}>{available ? t('Update {version}', { version: check?.release?.version }) : check?.current ? `v${check.current.replace(/^v/, '')}` : t('Updates')}</span>
      </button>
      <Modal open={open} onClose={() => setOpen(false)} title={t('KitePanel updates')} description={t('Signed releases from GitHub. The panel restarts for a few seconds; websites keep running.')}>
        <UpdatesPanel check={check} setCheck={setCheck} />
      </Modal>
    </>
  )
}

interface UpdateInfo {
  current: string
  available: boolean
  signed?: boolean
  error?: string
  release?: { version: string; notes: string; url: string; published_at: string }
}

interface Release {
  version: string
  date: string
  sections: { title: string; items: string[] }[]
}

/** Renders **bold** and `code` from changelog lines as React nodes (no HTML injection). */
function Inline({ text }: { text: string }) {
  return (
    <>
      {text.split(/(\*\*[^*]+\*\*|`[^`]+`)/g).map((part, i) =>
        part.startsWith('**') ? (
          <strong key={i} className="font-semibold text-fg">
            {part.slice(2, -2)}
          </strong>
        ) : part.startsWith('`') ? (
          <code key={i} className="rounded bg-surface-2 px-1 font-mono text-[12px]">
            {part.slice(1, -1)}
          </code>
        ) : (
          part
        ),
      )}
    </>
  )
}

const sectionTone: Record<string, string> = { Added: 'text-ok-text', Changed: 'text-primary-text', Fixed: 'text-warn-text', Security: 'text-danger-text', Removed: 'text-danger-text', Deprecated: 'text-warn-text' }

function WhatsNew() {
  const t = useT()
  const res = useApi<{ current: string; releases: Release[] }>('/changelog')
  const [all, setAll] = useState(false)
  const list = res.data?.releases ?? []
  return (
    <section aria-labelledby="whats-new" className="border-t border-border pt-4">
      <h3 id="whats-new" className="mb-3 text-sm font-semibold">
        {t('What’s new')}
      </h3>
      <div className="space-y-5">
        {(all ? list : list.slice(0, 1)).map((r) => (
          <article key={r.version}>
            <div className="mb-2 flex items-baseline gap-2">
              <span className="font-semibold tabular-nums">v{r.version}</span>
              {r.date && <span className="text-xs text-subtle">{r.date}</span>}
              {r.version === res.data?.current && <span className="rounded bg-primary-soft px-1.5 text-[11px] text-primary-text">installed</span>}
            </div>
            {r.sections.map((sec) => (
              <div key={sec.title} className="mb-2">
                <div className={`text-xs font-semibold tracking-wide uppercase ${sectionTone[sec.title] ?? 'text-muted'}`}>{sec.title}</div>
                <ul className="mt-1 list-disc space-y-1 pl-5 text-[13px] text-muted">
                  {sec.items.map((it, i) => (
                    <li key={i}>
                      <Inline text={it} />
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </article>
        ))}
      </div>
      {list.length > 1 && (
        <button type="button" className="mt-2 text-[13px] text-primary-text hover:underline" onClick={() => setAll((a) => !a)}>
          {all ? t('Show less') : t('Show earlier versions ({v0})', { v0: list.length - 1 })}
        </button>
      )}
    </section>
  )
}

const major = (v: string) => Number(v.replace(/^v/, '').split('.')[0])

/** Compares "1.2.3" style versions; a "-suffix" sorts before the release (like the server). */
export function compareVersions(a: string, b: string) {
  const [an, ap = ''] = a.replace(/^v/, '').split('-')
  const [bn, bp = ''] = b.replace(/^v/, '').split('-')
  const x = an.split('.').map(Number)
  const y = bn.split('.').map(Number)
  for (let i = 0; i < 3; i++) if ((x[i] || 0) !== (y[i] || 0)) return (x[i] || 0) > (y[i] || 0) ? 1 : -1
  if (ap === bp) return 0
  return ap === '' ? 1 : bp === '' ? -1 : ap > bp ? 1 : -1
}

interface SystemInfo {
  version: string
  uptime: number
  signed_updates: boolean
  update_repo: string
  go: string
  arch: string
  agent_version: string
  agent_self_update: string
}

/** Shows the agent version and brings an older agent up to the panel's version. */
function AgentStatus({ info, reload }: { info: SystemInfo; reload: () => void }) {
  const t = useT()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const panel = info.version.replace(/-dev$/, '')
  if (!info.agent_version) return <Alert tone="warn">{t('The server agent is offline.')}</Alert>
  if (compareVersions(info.agent_version, panel) >= 0) return null
  if (compareVersions(info.agent_version, info.agent_self_update) < 0) {
    const base = `https://github.com/${info.update_repo}/releases/download/v${panel}/kitepanel_linux_${info.arch}.tar.gz`
    const cmd = [
      `cd /tmp && curl -fsSLO ${base} \\`,
      `  && curl -fsSL ${base}.sha256 | sed 's/$/  kitepanel_linux_${info.arch}.tar.gz/' | sha256sum -c - \\`,
      `  && tar -xzf kitepanel_linux_${info.arch}.tar.gz kite-agent-linux-${info.arch} \\`,
      `  && sudo install -o root -g root -m 0755 kite-agent-linux-${info.arch} /opt/kitepanel/bin/kite-agent \\`,
      `  && sudo systemctl restart kite-agent`,
    ].join('\n')
    return (
      <Alert tone="warn">
        <div className="space-y-2">
          <p>{t('The server agent ({agent}) is too old to update itself. Run this once on the server; later updates happen from the panel.', { agent: info.agent_version })}</p>
          <CopyField value={cmd} multiline />
        </div>
      </Alert>
    )
  }
  return (
    <Alert tone="info">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <span>{t('The server agent runs {agent}, the panel {panel}.', { agent: info.agent_version, panel })}</span>
        <Button
          size="sm"
          loading={busy}
          disabled={!info.signed_updates}
          onClick={async () => {
            setBusy(true)
            try {
              await api.post('/system/agent-update')
              toast('ok', t('Server agent updated to {version}', { version: panel }))
              reload()
            } catch (e) {
              toast('danger', errorMessage(e))
            } finally {
              setBusy(false)
            }
          }}
        >
          {t('Update agent')}
        </Button>
      </div>
    </Alert>
  )
}

function UpdatesPanel({ check, setCheck }: { check: UpdateInfo | null; setCheck: (c: UpdateInfo) => void }) {
  const t = useT()
  const toast = useToast()
  const info = useApi<SystemInfo>('/system/info')
  const [checking, setChecking] = useState(false)
  const [confirm, setConfirm] = useState<'update' | 'rollback' | null>(null)

  const runCheck = async () => {
    setChecking(true)
    try {
      setCheck(await fetchUpdate())
    } catch (e) {
      toast('danger', errorMessage(e))
    } finally {
      setChecking(false)
    }
  }

  const waitForRestart = () => {
    toast('info', t('Panel is restarting…'))
    const started = Date.now()
    const poll = async () => {
      try {
        await api.get('/health')
        location.reload()
      } catch {
        if (Date.now() - started < 90_000) setTimeout(poll, 2000)
      }
    }
    setTimeout(poll, 3000)
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <div className="text-[13px] text-muted">{t('Installed version')}</div>
          <div className="text-lg font-semibold tabular-nums">{info.data?.version ?? '…'}</div>
          {info.data && (
            <div className="text-xs text-subtle">
              {t('{go} · {arch} · up {duration} · source github.com/{update_repo}', { go: info.data.go, arch: info.data.arch, duration: duration(info.data.uptime), update_repo: info.data.update_repo })}
            </div>
          )}
          {info.data?.agent_version && <div className="text-xs text-subtle">{t('Server agent {version}', { version: info.data.agent_version })}</div>}
        </div>
        <div className="flex gap-2">
          <Button variant="secondary" icon={<RotateCcw className="size-4" />} onClick={() => setConfirm('rollback')}>
            {t('Roll back')}
          </Button>
          <Button variant="secondary" loading={checking} icon={<RefreshCw className="size-4" />} onClick={runCheck}>
            {t('Check for updates')}
          </Button>
        </div>
      </div>
      {info.data && <AgentStatus info={info.data} reload={info.reload} />}
      {info.data && !info.data.signed_updates && <Alert tone="warn">{t('This is an unsigned development build, so self-update is disabled. Official release builds verify every update with an ed25519 signature.')}</Alert>}
      {check?.error && <Alert tone="warn">{check.error}</Alert>}
      {check && !check.error && !check.available && <Alert tone="ok">{t('You are on the latest version.')}</Alert>}
      {check?.available && check.release && (
        <div className="rounded-lg border border-primary-soft-2 bg-primary-soft p-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <div className="font-semibold">{t('Version {version} is available', { version: check.release.version })}</div>
              {major(check.release.version) > major(check.current) && (
                <div className="text-[13px] text-warn-text">{t('Major update: read the release notes first; it may need manual steps.')}</div>
              )}
              <a href={check.release.url} target="_blank" rel="noopener noreferrer" className="text-[13px] text-primary-text underline">
                {t('Release notes')}
              </a>
            </div>
            <Button icon={<Download className="size-4" />} disabled={!check.signed} onClick={() => setConfirm('update')}>
              {t('Update now')}
            </Button>
          </div>
        </div>
      )}
      <WhatsNew />
      <ConfirmModal
        open={!!confirm}
        title={confirm === 'update' ? t('Update KitePanel?') : t('Roll back to the previous version?')}
        confirmLabel={confirm === 'update' ? t('Update & restart') : t('Roll back & restart')}
        message={
          confirm === 'update'
            ? t('The server agent is updated first, then the panel restarts for a few seconds. Websites keep running.')
            : t('The panel restarts for a few seconds. Agents reconnect automatically and running servers are not affected.')
        }
        onClose={() => setConfirm(null)}
        onConfirm={async () => {
          try {
            await api.post(confirm === 'update' ? '/system/update' : '/system/rollback')
            waitForRestart()
          } catch (e) {
            toast('danger', errorMessage(e))
          }
        }}
      />
    </div>
  )
}

