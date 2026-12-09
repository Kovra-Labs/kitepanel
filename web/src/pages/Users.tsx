import { useEffect, useState } from 'react'
import { KeyRound, Pencil, Plus, ShieldCheck, Trash2, Users as UsersIcon } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { useBranding } from '../lib/branding'
import { useApi, useDocumentTitle } from '../lib/hooks'
import { ago } from '../lib/format'
import type { Category, Role, Site, User } from '../lib/types'
import {
  Alert,
  Badge,
  Button,
  Card,
  Checkbox,
  ConfirmModal,
  EmptyState,
  Field,
  IconButton,
  Input,
  Loading,
  Modal,
  PageHeader,
  Select,
  Table,
  useToast,
} from '../components/ui'
import { tt, useT } from '../lib/i18n'
import { rowProps } from '../components/datatable'

const roleInfo: Record<Role, { label: string; tone: 'primary' | 'ok' | 'neutral' | 'warn'; desc: string }> = {
  owner: { label: 'Owner', tone: 'primary', desc: 'Full access, including managing admins.' },
  admin: { label: 'Admin', tone: 'primary', desc: 'Manages all websites, apps, the terminal, users (except owners/admins) and settings.' },
  developer: { label: 'Developer', tone: 'ok', desc: 'Manages assigned websites: settings, SSL, databases and cron jobs.' },
  viewer: { label: 'Viewer', tone: 'neutral', desc: 'Read-only access to assigned websites and server monitoring.' },
}

function genPassword() {
  const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'
  const a = crypto.getRandomValues(new Uint32Array(16))
  return Array.from(a, (n) => chars[n % chars.length]).join('') + (a[0] % 10)
}

function UserForm({ user, sites, categories, onClose, onSaved }: { user: User | 'new'; sites: Site[]; categories: Category[]; onClose: () => void; onSaved: () => void }) {
  const t = useT()
  const { me } = useAuth()
  const isNew = user === 'new'
  const [form, setForm] = useState({ username: '', email: '', password: '', role: 'developer' as Role, disabled: false, site_ids: [] as string[] })
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (user === 'new') setForm({ username: '', email: '', password: genPassword(), role: 'developer', disabled: false, site_ids: [] })
    else setForm({ username: user.username, email: user.email, password: '', role: user.role, disabled: user.disabled, site_ids: user.site_ids ?? [] })
  }, [user])
  const owner = me?.user.role === 'owner'
  const roles: Role[] = owner ? ['owner', 'admin', 'developer', 'viewer'] : ['developer', 'viewer']
  const scoped = form.role === 'developer' || form.role === 'viewer'

  const toggleSites = (ids: string[], on: boolean) =>
    setForm((f) => ({ ...f, site_ids: on ? Array.from(new Set([...f.site_ids, ...ids])) : f.site_ids.filter((x) => !ids.includes(x)) }))

  const groups = [...categories.map((c) => ({ key: String(c.id), name: c.name, color: c.color, sites: sites.filter((s) => s.category_id === c.id) })), { key: 'none', name: 'Uncategorised', color: '', sites: sites.filter((s) => !s.category_id) }].filter((g) => g.sites.length)

  const save = async () => {
    setBusy(true)
    setError('')
    try {
      const body = { ...form, site_ids: scoped ? form.site_ids : [] }
      if (isNew) await api.post('/users', body)
      else await api.put(`/users/${user.id}`, { ...body, password: '' })
      onSaved()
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
      title={isNew ? t('Add user') : t('Edit {username}', { username: form.username })}
      size="lg"
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('Cancel')}
          </Button>
          <Button loading={busy} onClick={save} disabled={isNew && (!form.username || !form.password)}>
            {t('Save')}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {error && <Alert>{error}</Alert>}
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label={t('Username')} htmlFor="u-name">
            <Input id="u-name" disabled={!isNew} autoComplete="off" value={form.username} onChange={(e) => setForm({ ...form, username: e.target.value })} />
          </Field>
          <Field label={t('Email (optional)')} htmlFor="u-email">
            <Input id="u-email" type="email" value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} />
          </Field>
        </div>
        {isNew && (
          <Field label={t('Initial password')} htmlFor="u-pass" hint={t('Share it securely; the user can change it under Profile. Min. 10 characters with letters and digits.')}>
            <Input id="u-pass" autoComplete="new-password" className="font-mono" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} />
          </Field>
        )}
        <Field label={t('Role')} htmlFor="u-role" hint={tt(roleInfo[form.role].desc)}>
          <Select id="u-role" value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value as Role })}>
            {roles.map((r) => (
              <option key={r} value={r}>
                {tt(roleInfo[r].label)}
              </option>
            ))}
          </Select>
        </Field>
        {scoped && (
          <fieldset className="rounded-lg border border-border p-3">
            <legend className="px-1 text-[13px] font-medium">{t('Website access')}</legend>
            {groups.length === 0 ? (
              <p className="p-1 text-[13px] text-muted">{t('No websites yet.')}</p>
            ) : (
              <div className="max-h-64 space-y-3 overflow-y-auto">
                {groups.map((g) => {
                  const ids = g.sites.map((s) => s.id)
                  const all = ids.every((id) => form.site_ids.includes(id))
                  return (
                    <div key={g.key}>
                      <Checkbox
                        label={
                          <span className="inline-flex items-center gap-1.5 font-medium">
                            {g.color && <span className="size-2 rounded-sm" style={{ background: g.color }} aria-hidden />}
                            {g.name} <span className="font-normal text-subtle">{t('· all')} {ids.length}</span>
                          </span>
                        }
                        checked={all}
                        onChange={(e) => toggleSites(ids, e.target.checked)}
                      />
                      <div className="ml-6 grid grid-cols-1 sm:grid-cols-2">
                        {g.sites.map((s) => (
                          <Checkbox key={s.id} label={s.domain} checked={form.site_ids.includes(s.id)} onChange={(e) => toggleSites([s.id], e.target.checked)} />
                        ))}
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </fieldset>
        )}
        {!isNew && <Checkbox label={t('Disable account')} description={t('Signs the user out and blocks login.')} checked={form.disabled} onChange={(e) => setForm({ ...form, disabled: e.target.checked })} />}
      </div>
    </Modal>
  )
}

export default function Users() {
  const t = useT()
  const { panelName } = useBranding()
  useDocumentTitle(t('Users'), panelName)
  const { me } = useAuth()
  const toast = useToast()
  const users = useApi<User[]>('/users')
  const sites = useApi<Site[]>('/sites')
  const categories = useApi<Category[]>('/categories')
  const [editing, setEditing] = useState<User | 'new' | null>(null)
  const [deleting, setDeleting] = useState<User | null>(null)
  const [resetFor, setResetFor] = useState<User | null>(null)
  const [newPass, setNewPass] = useState('')

  if (users.loading && !users.data) return <Loading />
  const canTouch = (u: User) => me?.user.role === 'owner' || u.role === 'developer' || u.role === 'viewer'

  return (
    <>
      <PageHeader
        title={t('Users')}
        description={t('Invite your team. Developers and viewers only see the websites you assign to them.')}
        actions={
          <Button icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>
            {t('Add user')}
          </Button>
        }
      />
      {users.error && <Alert>{users.error}</Alert>}
      <Card>
        {!users.data?.length ? (
          <EmptyState icon={<UsersIcon className="size-6" />} title={t('No users')} />
        ) : (
          <Table>
            <thead>
              <tr>
                <th>{t('User')}</th>
                <th>{t('Role')}</th>
                <th>{t('Access')}</th>
                <th>{t('Last login')}</th>
                <th className="w-px" aria-label={t('Actions')} />
              </tr>
            </thead>
            <tbody>
              {users.data.map((u) => (
                <tr key={u.id} {...rowProps(canTouch(u) ? () => setEditing(u) : undefined)}>
                  <td>
                    <div className="flex items-center gap-3">
                      <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-primary-soft text-xs font-semibold text-primary-text uppercase">{u.username[0]}</span>
                      <div className="min-w-0">
                        <div className="flex items-center gap-1.5 font-medium">
                          {u.username}
                          {u.id === me?.user.id && <span className="text-xs font-normal text-subtle">{t('(you)')}</span>}
                          {u.totp_enabled && <ShieldCheck className="size-3.5 text-ok-text" aria-label={t('2FA enabled')} />}
                        </div>
                        <div className="truncate text-xs text-subtle">{u.email || '-'}</div>
                      </div>
                    </div>
                  </td>
                  <td>
                    <Badge tone={roleInfo[u.role].tone}>{tt(roleInfo[u.role].label)}</Badge>
                    {u.disabled && (
                      <Badge tone="danger" className="ml-1.5">
                        {t('Disabled')}
                      </Badge>
                    )}
                  </td>
                  <td className="text-muted">{u.role === 'owner' || u.role === 'admin' ? t('All websites') : t('{v0} website{v1}', { v0: u.site_ids?.length ?? 0, v1: u.site_ids?.length === 1 ? '' : 's' })}</td>
                  <td className="text-muted">{ago(u.last_login_at)}</td>
                  <td>
                    {canTouch(u) && (
                      <div className="flex justify-end gap-1">
                        <IconButton label={t('Reset password')} onClick={() => {
                          setResetFor(u)
                          setNewPass(genPassword())
                        }}>
                          <KeyRound className="size-4" />
                        </IconButton>
                        <IconButton label={t('Edit')} onClick={() => setEditing(u)}>
                          <Pencil className="size-4" />
                        </IconButton>
                        {u.id !== me?.user.id && (
                          <IconButton label={t('Delete')} onClick={() => setDeleting(u)} className="hover:text-danger-text">
                            <Trash2 className="size-4" />
                          </IconButton>
                        )}
                      </div>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>
      {editing && (
        <UserForm
          user={editing}
          sites={sites.data ?? []}
          categories={categories.data ?? []}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null)
            toast('ok', t('User saved'))
            users.reload()
          }}
        />
      )}
      <ConfirmModal
        open={!!resetFor}
        title={t('Reset password for {username}?', { username: resetFor?.username })}
        confirmLabel={t('Set password')}
        message={
          <div className="space-y-2">
            <p>{t('The user is signed out everywhere. New password:')}</p>
            <Input aria-label={t('New password')} className="font-mono" value={newPass} onChange={(e) => setNewPass(e.target.value)} />
          </div>
        }
        onClose={() => setResetFor(null)}
        onConfirm={async () => {
          try {
            await api.post(`/users/${resetFor!.id}/password`, { password: newPass })
            toast('ok', t('Password updated'))
          } catch (e) {
            toast('danger', errorMessage(e))
          }
        }}
      />
      <ConfirmModal
        open={!!deleting}
        title={t('Delete user?')}
        danger
        confirmLabel={t('Delete')}
        message={t('{username} loses access immediately. Their audit history is kept.', { username: deleting?.username })}
        onClose={() => setDeleting(null)}
        onConfirm={async () => {
          try {
            await api.del(`/users/${deleting!.id}`)
            toast('ok', t('User deleted'))
            users.reload()
          } catch (e) {
            toast('danger', errorMessage(e))
          }
        }}
      />
    </>
  )
}
