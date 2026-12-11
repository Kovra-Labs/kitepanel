import { useEffect, useState, type ReactNode } from 'react'
import { Shuffle } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useBranding } from '../lib/branding'
import { useApi, useDocumentTitle } from '../lib/hooks'
import { applyPrimary, contrast, DEFAULT_PRIMARY, PRESET_COLORS } from '../lib/theme'
import type { Server, Settings as SettingsMap } from '../lib/types'
import { Alert, Badge, Button, Card, Field, Input, Loading, Meter, PageHeader, Select, Textarea, useToast } from '../components/ui'
import { useT } from '../lib/i18n'

function Section({ title, description, children, onSave, saving, dirty }: { title: string; description: string; children: ReactNode; onSave?: () => void; saving?: boolean; dirty?: boolean }) {
  const t = useT()
  return (
    <div className="grid grid-cols-1 gap-4 border-b border-border py-8 first:pt-0 last:border-0 lg:grid-cols-3 lg:gap-8">
      <div>
        <h2 className="text-base font-semibold">{title}</h2>
        <p className="mt-1 text-[13px] text-muted">{description}</p>
      </div>
      <Card className="lg:col-span-2">
        <div className="space-y-5 p-5">{children}</div>
        {onSave && (
          <div className="flex justify-end border-t border-border px-5 py-3">
            <Button loading={saving} disabled={!dirty} onClick={onSave}>
              {t('Save changes')}
            </Button>
          </div>
        )}
      </Card>
    </div>
  )
}

const RUNTIMES = [
  { key: 'runtime_php', app: 'php', name: 'PHP' },
  { key: 'runtime_nodejs', app: 'nodejs', name: 'Node.js' },
  { key: 'runtime_python', app: 'python', name: 'Python' },
  { key: 'runtime_go', app: 'go', name: 'Go' },
]

export default function Settings() {
  const t = useT()
  const branding = useBranding()
  useDocumentTitle(t('Settings'), branding.panelName)
  const toast = useToast()
  const { data, loading, error, setData } = useApi<SettingsMap>('/settings')
  const [form, setForm] = useState<SettingsMap>({})
  const [saving, setSaving] = useState('')
  const server = useApi<Server>('/server')

  useEffect(() => {
    if (data) setForm(data)
  }, [data])

  // Live preview while picking a colour; revert if the page is left unsaved.
  useEffect(() => {
    if (form.primary_color && /^#[0-9a-f]{6}$/i.test(form.primary_color)) applyPrimary(form.primary_color)
  }, [form.primary_color])
  useEffect(() => () => applyPrimary(branding.primary), [branding.primary])

  if (loading && !data) return <Loading />
  if (error) return <Alert>{error}</Alert>

  const set = (k: string, v: string) => setForm((f) => ({ ...f, [k]: v }))
  const dirty = (keys: string[]) => keys.some((k) => form[k] !== data?.[k])
  const save = (section: string, keys: string[]) => async () => {
    setSaving(section)
    try {
      const body = Object.fromEntries(keys.map((k) => [k, form[k] ?? '']))
      const next = await api.put<SettingsMap>('/settings', body)
      setData(next)
      await branding.reload()
      toast('ok', t('Settings saved'))
    } catch (e) {
      toast('danger', errorMessage(e))
    } finally {
      setSaving('')
    }
  }

  const color = form.primary_color ?? DEFAULT_PRIMARY
  const cr = /^#[0-9a-f]{6}$/i.test(color) ? Math.min(contrast(color, '#ffffff'), contrast(color, '#17182f')) : 0

  return (
    <>
      <PageHeader title={t('Settings')} description={t('Panel-wide configuration. Changes are recorded in the audit log.')} />


      <Section title={t('Appearance')} description={t('Theme colour for every user. Light/dark mode is chosen per user in the top bar.')} onSave={save('appearance', ['primary_color'])} saving={saving === 'appearance'} dirty={dirty(['primary_color'])}>
        <Field label={t('Theme colour')}>
          <div className="flex flex-wrap items-center gap-2">
            {PRESET_COLORS.map((p) => (
              <button
                key={p.hex}
                type="button"
                title={p.name}
                aria-label={p.name}
                aria-pressed={color.toLowerCase() === p.hex}
                onClick={() => set('primary_color', p.hex)}
                className="size-9 rounded-lg ring-offset-2 ring-offset-surface aria-pressed:ring-2 aria-pressed:ring-fg"
                style={{ background: p.hex }}
              />
            ))}
            <input type="color" aria-label={t('Custom colour')} value={color} onChange={(e) => set('primary_color', e.target.value)} className="h-9 w-12 cursor-pointer rounded-lg border border-border bg-surface" />
            <Input aria-label={t('Hex colour')} className="w-28 font-mono" maxLength={7} value={color} onChange={(e) => set('primary_color', e.target.value)} />
            <Button variant="ghost" size="sm" onClick={() => set('primary_color', DEFAULT_PRIMARY)}>
              {t('Reset to logo colour')}
            </Button>
          </div>
        </Field>
        {cr > 0 && cr < 3 && <Alert tone="warn">{t('This colour has low contrast ({v1}:1) on light or dark backgrounds. Text on primary buttons stays readable, but accents may be hard to see.', { v1: cr.toFixed(1) })}</Alert>}
        <div className="rounded-lg border border-border bg-bg p-4">
          <div className="mb-3 text-xs font-medium text-subtle uppercase">{t('Preview')}</div>
          <div className="flex flex-wrap items-center gap-3">
            <Button>{t('Primary action')}</Button>
            <Button variant="secondary">{t('Secondary')}</Button>
            <Badge tone="primary">{t('Badge')}</Badge>
            <span className="text-primary-text font-medium">{t('Link text')}</span>
          </div>
          <div className="mt-4 max-w-sm">
            <Meter label="CPU" value={42} />
          </div>
        </div>
      </Section>

      <Section
        title={t('Security')}
        description={t('Hide the panel and limit who can reach it. Agents are not affected by these rules.')}
        onSave={save('security', ['entry_path', 'ip_whitelist', 'session_hours', 'session_idle_minutes', 'require_2fa'])}
        saving={saving === 'security'}
        dirty={dirty(['entry_path', 'ip_whitelist', 'session_hours', 'session_idle_minutes', 'require_2fa'])}
      >
        <Field label={t('Security entrance')} htmlFor="s-entry" hint={form.entry_path ? t('Visit {origin}/{entry_path} once to unlock the panel in a browser. Keep it secret.', { origin: location.origin, entry_path: form.entry_path }) : t('Optional secret path (6–32 letters, digits, - or _). Without it, the login page is public.')}>
          <div className="flex gap-2">
            <Input id="s-entry" className="font-mono" value={form.entry_path ?? ''} onChange={(e) => set('entry_path', e.target.value.trim())} placeholder="disabled" />
            <Button
              variant="secondary"
              icon={<Shuffle className="size-4" />}
              onClick={() => set('entry_path', Array.from(crypto.getRandomValues(new Uint8Array(6)), (b) => b.toString(16).padStart(2, '0')).join(''))}
            >
              {t('Generate')}
            </Button>
          </div>
        </Field>
        <Field label={t('IP allow-list')} htmlFor="s-ips" hint={t('Comma-separated IPs or CIDR ranges. Leave empty to allow all. Your current IP must be included.')}>
          <Textarea id="s-ips" rows={2} className="font-mono" value={form.ip_whitelist ?? ''} onChange={(e) => set('ip_whitelist', e.target.value)} placeholder="203.0.113.10, 10.0.0.0/8" />
        </Field>
        <Field label={t('Session lifetime')} htmlFor="s-sess">
          <Select id="s-sess" value={form.session_hours} onChange={(e) => set('session_hours', e.target.value)}>
            {['1', '4', '8', '12', '24', '72', '168'].map((h) => (
              <option key={h} value={h}>
                {Number(h) < 24 ? t('{h} hours', { h }) : t('{v0} day{v1}', { v0: Number(h) / 24, v1: h === '24' ? '' : 's' })}
              </option>
            ))}
          </Select>
        </Field>
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label={t('Sign out when idle')} htmlFor="s-idle" hint={t('Ends a session after this long without any request.')}>
            <Select id="s-idle" value={form.session_idle_minutes} onChange={(e) => set('session_idle_minutes', e.target.value)}>
              <option value="0">{t('Never')}</option>
              {['15', '30', '60', '120', '240', '480'].map((m) => (
                <option key={m} value={m}>
                  {Number(m) < 60 ? t('{m} minutes', { m }) : t('{h} hours', { h: Number(m) / 60 })}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('Require two-factor authentication')} htmlFor="s-2fa" hint={t('Users in scope must set up 2FA before they can use the panel. Turn it on for your own account first.')}>
            <Select id="s-2fa" value={form.require_2fa} onChange={(e) => set('require_2fa', e.target.value)}>
              <option value="off">{t('Not required')}</option>
              <option value="admins">{t('Owners and admins')}</option>
              <option value="all">{t('Everyone')}</option>
            </Select>
          </Field>
        </div>
      </Section>

      <Section
        title={t('Updates')}
        description={t('Keep the panel and every installed environment current with their official upstream releases.')}
        onSave={save('updates', ['update_channel', 'app_auto_update', 'auto_update_hour'])}
        saving={saving === 'updates'}
        dirty={dirty(['update_channel', 'app_auto_update', 'auto_update_hour'])}
      >
        <p className="text-[13px] text-muted">{t('Panel updates are checked automatically: use the version button in the top bar to update or roll back.')}</p>
        <div className="grid grid-cols-1 gap-4 border-t border-border pt-5 sm:grid-cols-3">
          <Field label={t('Panel channel')} htmlFor="s-chan">
            <Select id="s-chan" value={form.update_channel} onChange={(e) => set('update_channel', e.target.value)}>
              <option value="stable">{t('Stable')}</option>
              <option value="beta">{t('Beta')}</option>
            </Select>
          </Field>
          <Field label={t('Environment auto-update')} htmlFor="s-auto" hint={t('Installs patch releases of the installed branch.')}>
            <Select id="s-auto" value={form.app_auto_update} onChange={(e) => set('app_auto_update', e.target.value)}>
              <option value="off">{t('Off (manual)')}</option>
              <option value="patch">{t('Daily patch updates')}</option>
            </Select>
          </Field>
          <Field label={t('Run at (server time)')} htmlFor="s-hour">
            <Select id="s-hour" value={form.auto_update_hour} disabled={form.app_auto_update !== 'patch'} onChange={(e) => set('auto_update_hour', e.target.value)}>
              {Array.from({ length: 24 }, (_, h) => (
                <option key={h} value={String(h)}>
                  {String(h).padStart(2, '0')}:00
                </option>
              ))}
            </Select>
          </Field>
        </div>
      </Section>

      <Section
        title={t('Default runtimes')}
        description={t('Versions terminals and cron jobs use for php, node, python and go. A website always uses its own version for its own type (a PHP website its PHP version); for the others, and on the server, these apply. Not chosen: the newest installed version.')}
        onSave={save('runtimes', RUNTIMES.map((r) => r.key))}
        saving={saving === 'runtimes'}
        dirty={dirty(RUNTIMES.map((r) => r.key))}
      >
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          {RUNTIMES.map((r) => {
            const installed = (server.data?.apps ?? []).filter((a) => a.id === r.app).map((a) => a.version)
            const cur = form[r.key] ?? ''
            const versions = cur && !installed.includes(cur) ? [...installed, cur] : installed
            return (
              <Field key={r.key} label={r.name} htmlFor={`s-${r.key}`}>
                <Select id={`s-${r.key}`} value={cur} onChange={(e) => set(r.key, e.target.value)}>
                  <option value="">{t('Newest installed')}</option>
                  {versions.map((v) => (
                    <option key={v} value={v}>
                      {r.name} {v}
                      {installed.includes(v) ? '' : t(' (not installed)')}
                    </option>
                  ))}
                </Select>
              </Field>
            )
          })}
        </div>
      </Section>

      <Section
        title={t('Monitoring')}
        description={t('How long metric history and the websites\' raw log files are kept. The WAF history is kept for good.')}
        onSave={save('monitoring', ['metrics_retention_days', 'log_retention_days'])}
        saving={saving === 'monitoring'}
        dirty={dirty(['metrics_retention_days', 'log_retention_days'])}
      >
        <Field label={t('Metric history')} htmlFor="s-ret" hint={t('One sample per server per minute.')}>
          <Select id="s-ret" value={form.metrics_retention_days} onChange={(e) => set('metrics_retention_days', e.target.value)}>
            {['7', '14', '30', '90', '180', '365'].map((d) => (
              <option key={d} value={d}>
                {t('{n} days', { n: d })}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={t('Website log files')} htmlFor="s-logret" hint={t('Access, error and WAF logs, one gzip file per day. Older files are deleted at the daily rotation.')}>
          <Select id="s-logret" value={form.log_retention_days} onChange={(e) => set('log_retention_days', e.target.value)}>
            {['7', '14', '31', '90', '180', '366'].map((d) => (
              <option key={d} value={d}>
                {t('{n} days', { n: d })}
              </option>
            ))}
          </Select>
        </Field>
      </Section>
    </>
  )
}
