import { ChangeMode } from './changes'
import { ChangeReview, Requests, RequestDetail } from './ChangeRequests'
import { Link } from 'react-router-dom'
import { Modal as CertificateNotice } from './ui'
import ToolAccess from './ownership/ToolAccess'
import History from './pages/History'
import { ConfigurationRoute } from './ConfigurationRoute'
import KeyboardNavigation from './KeyboardNavigation'
import TooltipProvider from './TooltipProvider'
import NotificationsProvider from './NotificationsProvider'
import { LoadingState } from './Feedback'
import Connections from './pages/Connections'
import ConnectionSetup from './pages/ConnectionSetup'
import VirtualServerDetail from './pages/VirtualServerDetail'
import VirtualServerEdit from './pages/VirtualServerEdit'
import UpstreamDetail from './pages/UpstreamDetail'
import ManagementRoute from './connections/ManagementRoute'
import {
  createBrowserRouter,
  RouterProvider,
  Navigate,
  Route,
  Routes,
  useSearchParams,
} from 'react-router-dom'
import { LogOut } from 'lucide-react'
import AppNavigation from './AppNavigation'
import ConfirmationProvider from './ConfirmationProvider'
import { discardConfirmation, useConfirm } from './confirmation'
import { btn } from './styles'
import { useContext, useEffect, useRef, useState } from 'react'
import { api, signOut, resetConfigurationIdentity, type Me } from './api'
import SignIn from './SignIn'
import SessionRecovery from './SessionRecovery'
import ClaimSessionNotice from './ClaimSessionNotice'
import InteractionProvider from './InteractionProvider'
import { RoleContext, Drafts, useOperation } from './interaction'
import Upstreams from './pages/Upstreams'
import Plugins from './pages/Plugins'
import VirtualServers from './pages/VirtualServers'
import AgentKeys from './pages/AgentKeys'
import Identities from './pages/Identities'
import Audit from './pages/Audit'
import Ownership from './pages/Ownership'
import Authorization from './pages/Authorization'
import Omni from './pages/Omni'
import SettingsPage from './pages/Settings'
import InvocationSecurity from './pages/InvocationSecurity'

function SignOut({ onDone }: { onDone: () => void }) {
  const confirm = useConfirm()
  const drafts = useContext(Drafts)
  const { busy, run } = useOperation()
  return (
    <button
      className={`${btn} w-full justify-start border-transparent bg-transparent text-xs text-ink-muted`}
      disabled={busy}
      onClick={async () => {
        if (drafts && [...drafts.values()].includes('busy')) return
        if (
          drafts &&
          [...drafts.values()].includes('dirty') &&
          !(await confirm(discardConfirmation))
        )
          return
        void run(async () => {
          const url = await signOut()
          if (url) window.location.assign(url)
          else onDone()
        })
      }}
    >
      <LogOut aria-hidden="true" className="icon-inline" />
      {busy ? 'Signing out…' : 'Sign out'}
    </button>
  )
}

function Application() {
  // undefined = still checking; null = signed out.
  const [me, setMe] = useState<Me | null | undefined>(undefined)
  const [notice, setNotice] = useState('')
  const notifyExpiry = (identity: Me) => {
    setNotice('')
    if (identity.role !== 'admin') return
    const revision = refreshNumber.current
    void api
      .certificateExpiry()
      .then(({ enabled, expired = 0, expiring = 0 }) => {
        if (revision === refreshNumber.current && enabled && (expired || expiring))
          setNotice(`${expired} expired · ${expiring} expiring in the next 30 days`)
      })
      .catch(() => {})
  }
  const [expired, setExpired] = useState(false)
  const [configurationRevision, setConfigurationRevision] = useState(0)
  const claimsExpirationHandled = useRef(false)
  const refreshNumber = useRef(0)
  const refresh = () => {
    const current = ++refreshNumber.current
    resetConfigurationIdentity()
    return api.me().then(
      (value) => {
        if (current !== refreshNumber.current) return
        resetConfigurationIdentity(value.permissionDiscovery)
        const location = new URL(window.location.href)
        if (location.searchParams.has('signed-in')) {
          location.searchParams.delete('signed-in')
          window.history.replaceState(window.history.state, '', location)
          if (value.via === 'oidc') notifyExpiry(value)
        }
        setMe(value)
        setExpired(false)
      },
      () => {
        if (current === refreshNumber.current) setMe(null)
      },
    )
  }
  useEffect(() => {
    void refresh()
    const expired = () => {
      resetConfigurationIdentity()
      setExpired(true)
    }
    window.addEventListener('vmcp:session-expired', expired)
    const denied = () => {
      setMe(undefined)
      setConfigurationRevision((value) => value + 1)
      void refresh()
    }
    window.addEventListener('vmcp:configuration-denied', denied)
    const claimsExpired = () => {
      if (claimsExpirationHandled.current) return
      claimsExpirationHandled.current = true
      denied()
    }
    window.addEventListener('vmcp:claims-expired', claimsExpired)
    return () => {
      window.removeEventListener('vmcp:session-expired', expired)
      window.removeEventListener('vmcp:configuration-denied', denied)
      window.removeEventListener('vmcp:claims-expired', claimsExpired)
    }
  }, [])
  const signedIn = (identity: Me) => {
    claimsExpirationHandled.current = false
    resetConfigurationIdentity(identity.permissionDiscovery)
    notifyExpiry(identity)
    setMe(identity)
    setExpired(false)
  }
  if (me === undefined)
    return (
      <div className="grid h-full place-items-center p-6">
        <LoadingState label="Checking session…" detail="Verifying access to your workspace." />
      </div>
    )
  if (me === null || (expired && me.via !== 'oidc'))
    return <SignIn onDone={signedIn} expired={!!me && expired} />
  return (
    <RoleContext.Provider value={me.role === 'viewer' && me.teamMember ? 'team' : me.role}>
      <ChangeMode.Provider value={me.changeManagement}>
        <ConfirmationProvider>
          <InteractionProvider
            key={
              expired
                ? 'expired'
                : JSON.stringify([me.id, me.issuer, me.name, me.role, configurationRevision])
            }
          >
            {notice && me.role === 'admin' && (
              <CertificateNotice
                title="Certificate expiry"
                tone="warning"
                description="Review managed certificates that need renewal."
                onClose={() => setNotice('')}
                footer={
                  <Link
                    to="/settings/certificates"
                    className="action-button action-primary"
                    onClick={() => setNotice('')}
                  >
                    View certificates
                  </Link>
                }
              >
                <p className="surface-card panel-body font-medium">{notice}</p>
              </CertificateNotice>
            )}
            {expired && <SessionRecovery />}
            <div className="flex h-full min-h-0 flex-col md:flex-row">
              <AppNavigation
                me={me}
                sessionExpired={expired}
                signOut={<SignOut onDone={() => setMe(null)} />}
              />
              <KeyboardNavigation />
              <ChangeReview enabled={!!me.changeManagement && !expired} />
              <main
                id="main-content"
                tabIndex={-1}
                className="min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-y-contain"
              >
                <ClaimSessionNotice me={me} />
                {configurationRevision > 0 && (
                  <p role="status" className="mx-4 mt-4 text-sm">
                    Configuration permissions changed. The view was reloaded.
                  </p>
                )}

                {expired ? (
                  <p role="status" className="page-layout">
                    Sign in again to reload your permitted configuration.
                  </p>
                ) : (
                  <Routes>
                    <Route
                      path="/change-requests"
                      element={me.manageChanges ? <Requests /> : <Navigate to="/" replace />}
                    />
                    <Route path="/change-requests/:id" element={<RequestDetail />} />
                    <Route
                      path="/plugins/*"
                      element={
                        <ConfigurationRoute>
                          <Plugins />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/omni"
                      element={
                        <ConfigurationRoute>
                          <Omni />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/tool-grants"
                      element={
                        <ConfigurationRoute>
                          <ToolAccess />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/ownership"
                      element={
                        <ConfigurationRoute>
                          <Ownership />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/connections"
                      element={
                        <ConfigurationRoute>
                          <Connections />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/setup"
                      element={
                        <ConfigurationRoute>
                          <ConnectionSetup />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/upstreams/new"
                      element={
                        <ConfigurationRoute>
                          <UpstreamDetail key="new" create />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/upstreams/:slug"
                      element={
                        <ConfigurationRoute>
                          <UpstreamDetail key="detail" showHistory={me.role === 'admin'} />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/virtual-servers/new"
                      element={
                        <ConfigurationRoute>
                          <VirtualServerEdit create />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/virtual-servers/:slug/edit"
                      element={
                        <ConfigurationRoute>
                          <VirtualServerEdit />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/virtual-servers/:slug/:view?"
                      element={
                        <ConfigurationRoute>
                          <VirtualServerDetail showHistory={me.role === 'admin'} />
                        </ConfigurationRoute>
                      }
                    />
                    <Route path="/" element={<Navigate to="/connections" replace />} />
                    <Route
                      path="/upstreams"
                      element={
                        <ConfigurationRoute>
                          <ManagementRoute page={Upstreams} detailBase="/upstreams" />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/virtual-servers"
                      element={
                        <ConfigurationRoute>
                          <ManagementRoute page={VirtualServers} detailBase="/virtual-servers" />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/changes"
                      element={
                        me.role === 'admin' ? <History /> : <p>Administrator access required.</p>
                      }
                    />
                    <Route
                      path="/audit"
                      element={<AuditRoute owner={JSON.stringify([me.issuer, me.id, me.name])} />}
                    />
                    <Route
                      path="/agent-keys"
                      element={
                        <ConfigurationRoute>
                          <ManagementRoute page={AgentKeys} />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/identities"
                      element={
                        <ConfigurationRoute>
                          <ManagementRoute page={Identities} />
                        </ConfigurationRoute>
                      }
                    />
                    <Route
                      path="/invocation-security"
                      element={
                        <ConfigurationRoute>
                          <InvocationSecurity />
                        </ConfigurationRoute>
                      }
                    />
                    <Route path="/settings/*" element={<SettingsPage role={me.role} />} />
                    <Route
                      path="/access"
                      element={
                        <Authorization key={expired ? 'expired' : 'current'} active={!expired} />
                      }
                    />
                  </Routes>
                )}
              </main>
            </div>
          </InteractionProvider>
        </ConfirmationProvider>
      </ChangeMode.Provider>
    </RoleContext.Provider>
  )
}

const router = createBrowserRouter([{ path: '*', element: <Application /> }])
export default function App() {
  return (
    <TooltipProvider>
      <NotificationsProvider>
        <RouterProvider router={router} />
      </NotificationsProvider>
    </TooltipProvider>
  )
}

function AuditRoute({ owner }: { owner: string }) {
  const [params] = useSearchParams()
  return <Audit owner={owner} params={params} key={params.toString()} />
}
