import { Link } from 'react-router'
import { Compass } from 'lucide-react'
import { buttonClass, Card, EmptyState } from '../components/ui'
import { useT } from '../lib/i18n'

export default function NotFound() {
  const t = useT()
  return (
    <Card>
      <EmptyState
        icon={<Compass className="size-6" />}
        title={t('Page not found')}
        description={t('The page you are looking for does not exist or you do not have access to it.')}
        action={
          <Link to="/" className={buttonClass()}>
            {t('Back to dashboard')}
          </Link>
        }
      />
    </Card>
  )
}
