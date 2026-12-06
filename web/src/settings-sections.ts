import { Code2, Gauge, KeyRound, Server, ShieldCheck, FileSearch } from 'lucide-react'

export const settingsSections = [
  {
    group: 'Access and security',
    to: '/settings/tokens',
    path: '/admin-tokens',
    title: 'Admin API tokens',
    description: 'Create, rotate and revoke control-plane credentials.',
    icon: KeyRound,
  },
  {
    group: 'Access and security',
    to: '/invocation-security',
    path: '/invocation-security',
    title: 'Shared invocation services',
    description: 'Manage verification and approval services for upstreams.',
    icon: ShieldCheck,
  },
  {
    group: 'Access and security',
    to: '/settings/audit',
    path: '/audit-settings',
    title: 'Audit capture & masking',
    description: 'Set audit durability, payload retention and masking rules.',
    icon: FileSearch,
  },
  {
    group: 'Gateway and configuration',
    to: '/settings/runtime',
    path: '/admission-settings',
    title: 'Runtime protection',
    description: 'Limit concurrent requests per pod, virtual server and principal.',
    icon: Gauge,
  },
  {
    group: 'Gateway and configuration',
    to: '/settings/configuration',
    path: '/export',
    title: 'Configuration as code',
    description: 'Export configuration, preview changes and apply imports.',
    icon: Code2,
  },
  {
    group: 'Gateway and configuration',
    to: '/settings/gateway',
    path: '/info',
    title: 'Gateway and API',
    description: 'View version, tenant and revision or download the OpenAPI specification.',
    icon: Server,
  },
] as const
