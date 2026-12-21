import { createContext, useContext } from 'react'
import { Settings, Wrench, ShieldCheck, History } from 'lucide-react'
export const sections = [
  ['configuration', 'Configuration', Settings],
  ['tools', 'Tools', Wrench],
  ['access', 'Tool access', ShieldCheck],
  ['requests', 'Change Requests', History],
  ['changes', 'Changes', History],
] as const
type View = (typeof sections)[number][0]
export const Context = createContext<{
  active: View
  go: (view: View) => void
  slug: string
  history: boolean
  access: boolean
  pending: number
}>({ active: 'configuration', go: () => {}, slug: '', history: false, access: false, pending: 0 })
export const useUpstreamView = () => useContext(Context)
