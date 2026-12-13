import { Modal } from './ui'
import { primary } from './styles'
import { ShieldCheck } from 'lucide-react'

export default function SessionRecovery() {
  return (
    <Modal title="Session expired">
      <section
        aria-label="Continue your work"
        className="surface-card layout-stack panel-body text-sm"
      >
        <p role="alert">
          Sign in again to continue. Your unsaved drafts have been cleared. Failed requests will not
          be retried automatically.
        </p>
        <a href="/auth/login" className={primary + ' w-full'}>
          <ShieldCheck aria-hidden className="icon-control" />
          Sign in with SSO
        </a>
      </section>
    </Modal>
  )
}
