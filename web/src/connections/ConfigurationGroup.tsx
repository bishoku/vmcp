import type { ReactNode, Ref } from 'react'

/** Native disclosure keeps draft controls mounted and supports keyboard navigation. */
export default function ConfigurationGroup({
  title,
  description,
  children,
  region = false,
  plain = false,
  modified = false,
  defaultOpen = false,
  summaryRef,
}: {
  title: string
  description: string
  children: ReactNode
  region?: boolean
  plain?: boolean
  modified?: boolean
  defaultOpen?: boolean
  summaryRef?: Ref<HTMLElement>
}) {
  if (plain) return <>{children}</>
  return (
    <details
      className="min-w-0 surface-card group"
      open={defaultOpen || undefined}
      onInvalidCapture={(event) => {
        event.currentTarget.open = true
      }}
    >
      <summary
        ref={summaryRef}
        className="scroll-mt-32 cursor-pointer panel-header marker:text-accent-700"
      >
        <span className="ml-2 font-semibold text-sm">{title}</span>
        {modified && <span className="ml-2 text-xs font-medium text-amber-800">Modified</span>}
        <span className="mt-1 block text-xs text-ink-muted">{description}</span>
      </summary>
      <div
        role={region ? 'region' : undefined}
        aria-label={region ? title : undefined}
        className="layout-stack border-t border-line panel-body"
      >
        {children}
      </div>
    </details>
  )
}
