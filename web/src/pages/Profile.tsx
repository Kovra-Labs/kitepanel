import { useEffect, useState } from 'react'
import { renderSVG } from 'uqr'
import { ShieldCheck, ShieldOff } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useAuth } from '../lib/auth'
import { useBranding } from '../lib/branding'
import { useDocumentTitle } from '../lib/hooks'
import { Alert, Badge, Button, Card, CardHeader, Field, Input, PageHeader, useToast } from '../components/ui'
import { useT } from '../lib/i18n'

function TwoFactor() {
  const t = useT()
  const { me, refresh } = useAuth()
  const toast = useToast()
  const [setup, setSetup] = useState<{ secret: string; url: string } | null>(null)
  const [code, setCode] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const enabled = me?.user.totp_enabled

  const run = async (fn: () => Promise<void>) => {
    setBusy(true)
    setError('')
    try {
      await fn()
    } catch (e) {
      setError(errorMessage(e))
      toast('danger', errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card>
      <CardHeader
        title={t('Two-factor authentication')}
        description={t('Require a code from an authenticator app at sign-in.')}
        actions={enabled ? <Badge tone="ok"><ShieldCheck className="size-3.5" /> {t('Enabled')}</Badge> : <Badge tone="warn"><ShieldOff className="size-3.5" /> {t('Disabled')}</Badge>}
      />
      <div className="space-y-4 p-5">
        {error && <Alert>{error}</Alert>}
        {enabled ? (
          <form
            className="flex flex-wrap items-end gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              run(async () => {
                await api.post('/auth/2fa/disable', { password })
                setPassword('')
                await refresh()
                toast('ok', t('Two-factor authentication disabled'))
              })
            }}
          >
            <div className="min-w-56 flex-1">
              <Field label={t('Confirm with your password')} htmlFor="tfa-pass">
                <Input id="tfa-pass" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
              </Field>
            </div>
            <Button type="submit" variant="danger" loading={busy} disabled={!password}>
              {t('Disable 2FA')}
            </Button>
          </form>
        ) : setup ? (
          <div className="grid grid-cols-1 items-start gap-6 sm:grid-cols-[180px_1fr]">
            {/* QR rendered locally as SVG; the secret never leaves the browser/panel. */}
            <div className="rounded-lg bg-white p-2" dangerouslySetInnerHTML={{ __html: renderSVG(setup.url, { border: 1 }) }} aria-label={t('QR code for authenticator app')} role="img" />
            <form
              className="space-y-4"
              onSubmit={(e) => {
                e.preventDefault()
                run(async () => {
                  await api.post('/auth/2fa/enable', { code })
                  setSetup(null)
                  setCode('')
                  await refresh()
                  toast('ok', t('Two-factor authentication enabled'))
                })
              }}
            >
              <p className="text-[13px] text-muted">
                {t('Scan the QR code with Google Authenticator, 1Password, Authy or similar. Can\'t scan? Enter this key:')} <code className="font-mono break-all text-fg">{setup.secret}</code>
              </p>
              <Field label={t('6-digit code')} htmlFor="tfa-code">
                <Input id="tfa-code" inputMode="numeric" autoComplete="one-time-code" maxLength={6} className="w-40 font-mono tracking-widest" value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, ''))} />
              </Field>
              <div className="flex gap-2">
                <Button type="submit" loading={busy} disabled={code.length !== 6}>
                  {t('Verify & enable')}
                </Button>
                <Button variant="ghost" onClick={() => setSetup(null)}>
                  {t('Cancel')}
                </Button>
              </div>
            </form>
          </div>
        ) : (
          <Button loading={busy} onClick={() => run(async () => setSetup(await api.post('/auth/2fa/setup')))}>
            {t('Set up 2FA')}
          </Button>
        )}
      </div>
    </Card>
  )
}

export default function Profile() {
  const t = useT()
  const { me, refresh } = useAuth()
  const { panelName } = useBranding()
  useDocumentTitle(t('Profile'), panelName)
  const toast = useToast()
  const [email, setEmail] = useState('')
  const [pw, setPw] = useState({ current: '', next: '', confirm: '' })
  const [pwError, setPwError] = useState('')
  const [busy, setBusy] = useState('')
  useEffect(() => setEmail(me?.user.email ?? ''), [me])
  if (!me) return null

  return (
    <>
      <PageHeader title={t('Profile & security')} description={t('Signed in as {username} ({role}).', { username: me.user.username, role: t(me.user.role) })} />
      <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
        <Card>
          <CardHeader title={t('Account')} />
          <form
            className="space-y-4 p-5"
            onSubmit={async (e) => {
              e.preventDefault()
              setBusy('email')
              try {
                await api.put('/auth/me', { email, theme: me.user.theme })
                await refresh()
                toast('ok', t('Profile saved'))
              } catch (err) {
                toast('danger', errorMessage(err))
              } finally {
                setBusy('')
              }
            }}
          >
            <Field label={t('Username')}>
              <Input value={me.user.username} disabled />
            </Field>
            <Field label={t('Email')} htmlFor="p-email" hint={t('Used for notifications in a future release.')}>
              <Input id="p-email" type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
            </Field>
            <Button type="submit" loading={busy === 'email'} disabled={email === me.user.email}>
              {t('Save')}
            </Button>
          </form>
        </Card>
        <Card>
          <CardHeader title={t('Change password')} description={t('Other devices are signed out after the change.')} />
          <form
            className="space-y-4 p-5"
            onSubmit={async (e) => {
              e.preventDefault()
              setPwError('')
              if (pw.next !== pw.confirm) return setPwError('New passwords do not match')
              setBusy('pw')
              try {
                await api.post('/auth/password', { current: pw.current, new: pw.next })
                setPw({ current: '', next: '', confirm: '' })
                toast('ok', t('Password changed'))
              } catch (err) {
                setPwError(errorMessage(err))
                toast('danger', errorMessage(err))
              } finally {
                setBusy('')
              }
            }}
          >
            {pwError && <Alert>{pwError}</Alert>}
            <Field label={t('Current password')} htmlFor="p-cur">
              <Input id="p-cur" type="password" autoComplete="current-password" value={pw.current} onChange={(e) => setPw({ ...pw, current: e.target.value })} />
            </Field>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Field label={t('New password')} htmlFor="p-new" hint={t('10+ characters, letters and digits.')}>
                <Input id="p-new" type="password" autoComplete="new-password" value={pw.next} onChange={(e) => setPw({ ...pw, next: e.target.value })} />
              </Field>
              <Field label={t('Confirm new password')} htmlFor="p-conf">
                <Input id="p-conf" type="password" autoComplete="new-password" value={pw.confirm} onChange={(e) => setPw({ ...pw, confirm: e.target.value })} />
              </Field>
            </div>
            <Button type="submit" loading={busy === 'pw'} disabled={!pw.current || !pw.next}>
              {t('Change password')}
            </Button>
          </form>
        </Card>
        <div className="xl:col-span-2">
          <TwoFactor />
        </div>
      </div>
    </>
  )
}
