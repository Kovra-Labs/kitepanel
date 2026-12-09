import { useState } from 'react'
import { ChevronLeft, ChevronRight, ScrollText } from 'lucide-react'
import { useBranding } from '../lib/branding'
import { useApi, useDocumentTitle } from '../lib/hooks'
import { dateTime } from '../lib/format'
import type { AuditEntry } from '../lib/types'
import { Alert, Badge, Card, EmptyState, IconButton, Loading, PageHeader, Table } from '../components/ui'
import { useT } from '../lib/i18n'

export default function Audit() {
  const t = useT()
  const { panelName } = useBranding()
  useDocumentTitle(t('Audit log'), panelName)
  const [page, setPage] = useState(1)
  const { data, loading, error } = useApi<{ items: AuditEntry[]; total: number; per_page: number }>(`/audit?page=${page}`)
  const pages = data ? Math.max(1, Math.ceil(data.total / data.per_page)) : 1

  return (
    <>
      <PageHeader title={t('Audit log')} description={t('Who did what, from where. Entries cannot be edited from the panel.')} />
      {error && <Alert>{error}</Alert>}
      <Card>
        {loading && !data ? (
          <Loading />
        ) : !data?.items.length ? (
          <EmptyState icon={<ScrollText className="size-6" />} title={t('No entries yet')} />
        ) : (
          <>
            <Table>
              <thead>
                <tr>
                  <th>{t('Time')}</th>
                  <th>{t('User')}</th>
                  <th>{t('Action')}</th>
                  <th>{t('Target')}</th>
                  <th>IP</th>
                </tr>
              </thead>
              <tbody>
                {data.items.map((e) => (
                  <tr key={e.id}>
                    <td className="whitespace-nowrap text-muted tabular-nums">{dateTime(e.created_at)}</td>
                    <td className="font-medium">{e.username || '-'}</td>
                    <td>
                      <Badge tone={e.action.includes('failed') ? 'danger' : 'neutral'}>{e.action}</Badge>
                    </td>
                    <td className="max-w-80 truncate text-muted" title={e.target}>
                      {e.target || '-'}
                    </td>
                    <td className="font-mono text-xs text-muted">{e.ip || '-'}</td>
                  </tr>
                ))}
              </tbody>
            </Table>
            <div className="flex items-center justify-between border-t border-border px-5 py-3 text-[13px] text-muted">
              <span>
                {t('Page {page} of {pages} · {total} entries', { page, pages, total: data.total })}
              </span>
              <div className="flex gap-1">
                <IconButton label={t('Previous page')} disabled={page <= 1} onClick={() => setPage((p) => p - 1)}>
                  <ChevronLeft className="size-4" />
                </IconButton>
                <IconButton label={t('Next page')} disabled={page >= pages} onClick={() => setPage((p) => p + 1)}>
                  <ChevronRight className="size-4" />
                </IconButton>
              </div>
            </div>
          </>
        )}
      </Card>
    </>
  )
}
