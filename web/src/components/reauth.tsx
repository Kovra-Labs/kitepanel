import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { api, errorMessage, setReauthHandler, setSetup2FAHandler } from '../lib/api'
import { useAuth } from '../lib/auth'
import { useT } from '../lib/i18n'
import { Alert, Button, Field, Input, Modal } from './ui'

/**
 * Sensitive actions (database passwords, users, settings, terminal, panel backups) need a
 * recent confirmation. The API answers 403 + reauth; this dialog asks once and the call repeats.
 */
export function ReauthProvider({ children }: { children: ReactNode }) {
  const t = useT()
  const { me } = useAuth()
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const pending = useRef<{ promise: Promise<boolean>; resolve: (ok: boolean) => void } | null>(null)

  useEffect(() => {
    setReauthHandler(() => {
      // Requests that fail together share one dialog.
      if (pending.current) return pending.current.promise
      let resolve!: (ok: boolean) => void
      const promise = new Promise<boolean>((r) => (resolve = r))
      pending.current = { promise, resolve }
      setPassword('')
      setCode('')
      setError('')
      setOpen(true)
      return promise
    })
    setSetup2FAHandler(() => navigate('/profile'))
    return () => {
      setReauthHandler(null)
      setSetup2FAHandler(null)
    }
  }, [navigate])

  const settle = (ok: boolean) => {
    pending.current?.resolve(ok)
    pending.current = null
    setOpen(false)
  }

  const totp = !!me?.user.totp_enabled
  return (
    <>
      {children}
      <Modal
        open={open}
        onClose={() => settle(false)}
        title={t('Confirm it is you')}
        description={
          me?.user.reauth_once
            ? t('This action is sensitive. Confirm your identity; it stays unlocked until you sign out.')
            : t('This action is sensitive. Confirm your identity; it stays unlocked for 15 minutes.')
        }
        size="sm"
        footer={
          <>
            <Button variant="secondary" onClick={() => settle(false)}>
              {t('Cancel')}
            </Button>
            <Button type="submit" form="reauth-form" loading={busy} disabled={!password || (totp && !code)}>
              {t('Confirm')}
            </Button>
          </>
        }
      >
        <form
          id="reauth-form"
          className="space-y-4"
          onSubmit={async (e) => {
            e.preventDefault()
            setBusy(true)
            setError('')
            try {
              await api.post('/auth/reauth', { password, code })
              settle(true)
            } catch (err) {
              setError(errorMessage(err))
            } finally {
              setBusy(false)
            }
          }}
        >
          {error && <Alert>{error}</Alert>}
          <Field label={t('Password')} htmlFor="reauth-pass">
            <Input id="reauth-pass" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          {totp && (
            <Field label={t('Two-factor code')} htmlFor="reauth-code" hint={t('6-digit code from your app, or a recovery code.')}>
              <Input id="reauth-code" autoComplete="one-time-code" maxLength={11} className="w-48 font-mono tracking-widest" value={code} onChange={(e) => setCode(e.target.value.trim())} />
            </Field>
          )}
        </form>
      </Modal>
    </>
  )
}
