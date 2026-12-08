import { Link } from 'react-router'
import { useEffect, useState } from 'react'
import { Pencil, Plus, Tags, Trash2, ArrowLeft } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import { useBranding } from '../lib/branding'
import { useApi, useDocumentTitle } from '../lib/hooks'
import type { Category } from '../lib/types'
import { Alert, Button, Card, ConfirmModal, EmptyState, Field, IconButton, Input, Loading, Modal, PageHeader, Textarea, useToast } from '../components/ui'
import { useT } from '../lib/i18n'

const SWATCHES = ['#6162b4', '#2563eb', '#0f8b8d', '#2f7d4f', '#b7791f', '#c2416b', '#7c3aed', '#4b5563']

export default function Categories() {
  const t = useT()
  const { panelName } = useBranding()
  useDocumentTitle(t('Categories'), panelName)
  const toast = useToast()
  const { data, loading, error, reload } = useApi<Category[]>('/categories')
  const [editing, setEditing] = useState<Category | 'new' | null>(null)
  const [deleting, setDeleting] = useState<Category | null>(null)
  const [form, setForm] = useState({ name: '', color: SWATCHES[0], description: '' })
  const [formError, setFormError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    if (editing === 'new') setForm({ name: '', color: SWATCHES[(data?.length ?? 0) % SWATCHES.length], description: '' })
    else if (editing) setForm({ name: editing.name, color: editing.color, description: editing.description })
    setFormError('')
  }, [editing, data?.length])

  const save = async () => {
    setBusy(true)
    setFormError('')
    try {
      if (editing === 'new') await api.post('/categories', form)
      else if (editing) await api.put(`/categories/${editing.id}`, form)
      setEditing(null)
      toast('ok', t('Category saved'))
      reload()
    } catch (e) {
      setFormError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  if (loading && !data) return <Loading />

  return (
    <>
      <Link to="/websites" className="mb-4 inline-flex items-center gap-1.5 text-[13px] text-muted hover:text-fg">
        <ArrowLeft className="size-4" aria-hidden /> {t('Websites')}
      </Link>
      <PageHeader
        title={t('Categories')}
        description={t('Group websites by kind — e.g. WordPress, Laravel, Node.js or Staging — to filter them and assign them to developers.')}
        actions={
          <Button icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>
            {t('New category')}
          </Button>
        }
      />
      {error && <Alert>{error}</Alert>}
      {data && data.length === 0 ? (
        <Card>
          <EmptyState icon={<Tags className="size-6" />} title={t('No categories yet')} description={t('Categories make it easy to filter websites and give developers access to a group of websites.')} />
        </Card>
      ) : (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3">
          {data?.map((c) => (
            <Card key={c.id} className="flex h-full flex-col p-5">
              <div className="flex items-start justify-between gap-3">
                <div className="flex min-w-0 items-center gap-3">
                  <span className="size-10 shrink-0 rounded-xl" style={{ background: c.color }} aria-hidden />
                  <div className="min-w-0">
                    <h3 className="truncate font-semibold">{c.name}</h3>
                    <p className="text-xs text-subtle">
                      {c.site_count} website{c.site_count === 1 ? '' : 's'}
                    </p>
                  </div>
                </div>
                <div className="flex gap-1">
                  <IconButton label={t('Edit {name}', { name: c.name })} onClick={() => setEditing(c)}>
                    <Pencil className="size-4" />
                  </IconButton>
                  <IconButton label={t('Delete {name}', { name: c.name })} onClick={() => setDeleting(c)} className="hover:text-danger-text">
                    <Trash2 className="size-4" />
                  </IconButton>
                </div>
              </div>
              <p className="mt-3 line-clamp-2 min-h-10 text-[13px] text-muted">{c.description || t('No description')}</p>
            </Card>
          ))}
        </div>
      )}
      <Modal
        open={editing !== null}
        onClose={() => setEditing(null)}
        title={editing === 'new' ? t('New category') : t('Edit category')}
        footer={
          <>
            <Button variant="secondary" onClick={() => setEditing(null)}>
              {t('Cancel')}
            </Button>
            <Button loading={busy} disabled={!form.name.trim()} onClick={save}>
              {t('Save')}
            </Button>
          </>
        }
      >
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            save()
          }}
        >
          {formError && <Alert>{formError}</Alert>}
          <Field label={t('Name')} htmlFor="cat-name">
            <Input id="cat-name" maxLength={64} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder={t('WordPress sites')} />
          </Field>
          <Field label={t('Colour')}>
            <div className="flex flex-wrap items-center gap-2">
              {SWATCHES.map((s) => (
                <button
                  key={s}
                  type="button"
                  aria-label={t('Colour {s}', { s })}
                  aria-pressed={form.color === s}
                  onClick={() => setForm({ ...form, color: s })}
                  className="size-8 rounded-lg ring-offset-2 ring-offset-surface aria-pressed:ring-2 aria-pressed:ring-fg"
                  style={{ background: s }}
                />
              ))}
              <input type="color" aria-label={t('Custom colour')} value={form.color} onChange={(e) => setForm({ ...form, color: e.target.value })} className="h-8 w-10 cursor-pointer rounded-lg border border-border bg-surface" />
            </div>
          </Field>
          <Field label={t('Description')} htmlFor="cat-desc">
            <Textarea id="cat-desc" rows={3} maxLength={255} value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} />
          </Field>
        </form>
      </Modal>
      <ConfirmModal
        open={!!deleting}
        title={t('Delete category?')}
        danger
        confirmLabel={t('Delete')}
        message={t('Websites in "{name}" are kept and become uncategorised.', { name: deleting?.name })}
        onClose={() => setDeleting(null)}
        onConfirm={async () => {
          try {
            await api.del(`/categories/${deleting!.id}`)
            toast('ok', t('Category deleted'))
            reload()
          } catch (e) {
            toast('danger', errorMessage(e))
          }
        }}
      />
    </>
  )
}
