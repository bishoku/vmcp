import { useChangeMode } from './changes'
import { useState, useEffect } from 'react'
import { api } from './api'
import type { ChangeRequest } from './changes'
export function useOpenRequest(kind: ChangeRequest['kind'], slug: string) {
  const supported = useChangeMode() !== undefined
  const [open, set] = useState<ChangeRequest>()
  useEffect(() => {
    if (!slug || !supported) return
    let live = true
    function load() {
      api.changes(new URLSearchParams({ kind, slug, status: 'open' }).toString()).then(
        (data) => {
          if (live) set(data.items[0])
        },
        () => {},
      )
    }
    load()
    window.addEventListener('vmcp:requests', load)
    return () => {
      live = false
      window.removeEventListener('vmcp:requests', load)
    }
  }, [kind, slug, supported])
  return open?.slug === slug ? open : undefined
}
