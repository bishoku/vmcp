import { useState, useEffect } from 'react'
import { api } from '../api'
import { useConfigurationChecks } from '../configuration-access'
export function usePendingGrants(upstream = '') {
  const access = useConfigurationChecks([{ method: 'GET', path: '/tool-grants' }])
  const allowed = access.allowed[0] === true
  const [counts, setCounts] = useState<Record<string, number>>({})
  const [revision, setRevision] = useState(0)
  useEffect(() => {
    const refresh = () => setRevision((v) => v + 1)
    window.addEventListener('vmcp:ownership-changed', refresh)
    return () => window.removeEventListener('vmcp:ownership-changed', refresh)
  }, [])
  useEffect(() => {
    if (!allowed) return
    const c = new AbortController()
    void api
      .pendingGrants(upstream, c.signal)
      .then((r) => {
        if (!c.signal.aborted) setCounts(r.pending ?? {})
      })
      .catch(() => {
        if (!c.signal.aborted) setCounts({})
      })
    return () => c.abort()
  }, [allowed, upstream, revision])
  return { allowed, counts, refresh: () => setRevision((v) => v + 1) }
}
