import { useState, useEffect } from 'react'
import { api, type ManagementMCPSettings } from '../api'
import Button from '../Button'
import { ErrorBox } from '../ui'
import { LoadingState } from '../Feedback'

const tools = ['search', 'inspect', 'diagnose']
export default function ManagementMCP() {
  const [settings, setSettings] = useState<ManagementMCPSettings>()
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const [revision, reload] = useState(0)
  useEffect(() => {
    let active = true
    api
      .managementMCP()
      .then((v) => {
        if (active) setSettings(v)
      })
      .catch((e) => {
        if (active) setError(e.message)
      })
    return () => {
      active = false
    }
  }, [revision])
  async function save() {
    if (!settings) return
    setBusy(true)
    setMessage('')
    setError('')
    try {
      const grants = Object.fromEntries(
        settings.roles
          .filter((r) => settings.grants[r.id]?.length)
          .map((r) => [r.id, settings.grants[r.id]]),
      )
      await api.saveManagementMCP(grants, settings.version)
      setSettings({ ...settings, version: settings.version + 1, grants })
      setMessage('Access saved. Changes apply on the next request.')
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not save access.')
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <h1 className="page-title">MCP for VMCP</h1>
      <p className="page-description">
        Allow named management API tokens to use read-only tools. Each tool follows the permissions
        and scope of the roles selected for it. New roles start with no access.
      </p>
      {error && (
        <ErrorBox title="MCP settings unavailable">
          {error}{' '}
          <Button
            onClick={() => {
              setError('')
              setSettings(undefined)
              reload(revision + 1)
            }}
          >
            Reload
          </Button>
        </ErrorBox>
      )}
      {!settings && !error && <LoadingState label="Loading access…" />}
      {settings && (
        <>
          <section className="surface-card panel-body space-y-3">
            <h2 className="section-title">
              Control plane · {settings.enabled ? 'Enabled' : 'Disabled'}
            </h2>
            <p className="text-sm">
              <code>POST /api/v1/mcp</code> · MCP 2026-07-28
            </p>
            {!settings.enabled && (
              <p className="text-sm text-ink-muted">
                You can prepare access now. Set <code>VMCP_MANAGEMENT_MCP_ENABLED=true</code> on the
                control plane to serve requests.
              </p>
            )}
          </section>
          <div className="surface-card overflow-x-auto">
            <table className="w-full text-sm">
              <caption className="sr-only">Management tools by role</caption>
              <thead>
                <tr>
                  <th className="p-4 text-left" scope="col">
                    Role
                  </th>
                  {tools.map((t) => (
                    <th className="p-4" key={t} scope="col">
                      {t}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {settings.roles.map((role) => {
                  const selected = settings.grants[role.id] ?? []
                  return (
                    <tr key={role.id} className="border-t">
                      <th className="p-4 text-left" scope="row">
                        {role.name}
                      </th>
                      {tools.map((t) => (
                        <td key={t} className="text-center">
                          <input
                            type="checkbox"
                            disabled={busy}
                            aria-label={role.name + ' ' + t}
                            checked={selected.includes(t)}
                            onChange={(e) => {
                              setMessage('')
                              setSettings({
                                ...settings,
                                grants: {
                                  ...settings.grants,
                                  [role.id]: e.target.checked
                                    ? [...selected, t]
                                    : selected.filter((k) => k !== t),
                                },
                              })
                            }}
                          />
                        </td>
                      ))}
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
          <div className="flex items-center gap-3">
            <Button variant="primary" loading={busy} onClick={save}>
              Save access
            </Button>
            <span role="status">{message}</span>
          </div>
        </>
      )}
    </>
  )
}
