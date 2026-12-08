import type { Database } from '../lib/types'
import { useT } from '../lib/i18n'
import { Button, CopyField, Field, Modal } from './ui'

/** Shows a new database's login once: KitePanel does not store the password. */
export function Credentials({ info, onClose }: { info: { db: Database; password: string; port?: number } | null; onClose: () => void }) {
  const t = useT()
  if (!info) return null
  const { db, password } = info
  const host = '127.0.0.1'
  const port = info.port || (db.engine === 'mysql' ? 3306 : 5432)
  return (
    <Modal open onClose={onClose} title={t('Save these credentials')} description={t('The password is shown only now: KitePanel does not store it.')} footer={<Button onClick={onClose}>{t('Done')}</Button>}>
      <div className="space-y-3">
        <Field label={t('Database')}>
          <CopyField value={db.name} />
        </Field>
        <Field label={t('Username')}>
          <CopyField value={db.username} />
        </Field>
        <Field label={t('Password')}>
          <CopyField value={password} />
        </Field>
        <Field label={t('Host / port')}>
          <CopyField value={`${host}:${port}`} />
        </Field>
      </div>
    </Modal>
  )
}
