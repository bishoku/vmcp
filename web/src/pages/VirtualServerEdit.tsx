import { useOpenRequest } from '../useOpenRequest'
import { Locked } from '../ChangeRequests'
import { useLocation, useNavigate, useParams } from 'react-router-dom'
import VirtualServerEditor from './VirtualServerEditor'
import { serverPath } from '../connections/model'
export default function VirtualServerEdit({ create = false }: { create?: boolean }) {
  const { slug = '' } = useParams()
  const navigate = useNavigate()
  const pending = useOpenRequest('virtual_server', create ? '' : slug)
  const { state } = useLocation()
  if (pending)
    return (
      <div className="page-layout">
        <Locked change={pending} />
      </div>
    )
  const source =
    state?.slug === slug &&
    ['capabilities', 'guidance', 'protection', 'connect', 'access', 'activity', 'changes'].includes(
      state.fromView,
    )
      ? state.fromView
      : 'overview'
  const back = serverPath(slug, source)
  return (
    <VirtualServerEditor
      sourceView={source}
      key={create ? 'new' : slug}
      initialSelection={create ? undefined : slug}
      onSaved={(saved) => navigate(create ? serverPath(saved) : back)}
      onCancel={() => navigate(create ? '/virtual-servers' : back)}
    />
  )
}
