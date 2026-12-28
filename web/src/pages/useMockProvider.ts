import { useEffect, useState } from 'react'
import { api } from '../api'
export function useMockProvider() {
  const [provider, setProvider] = useState<{ enabled: boolean; url: string; error?: boolean }>()
  useEffect(() => {
    const controller = new AbortController()
    void api
      .mockProvider(controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) setProvider(value)
      })
      .catch(() => {
        if (!controller.signal.aborted) setProvider({ enabled: false, url: '', error: true })
      })
    return () => controller.abort()
  }, [])
  return provider
}
