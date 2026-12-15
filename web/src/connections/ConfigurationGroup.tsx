import type { ReactNode, Ref } from 'react'

/** Native disclosure keeps draft controls mounted and supports keyboard navigation. */
export default function ConfigurationGroup({
  title,
  description,
  children,
  region = false,
  plain = false,
  compact = false,
  modified = false,
  defaultOpen = false,
  summaryRef,
}: {
  title: string
  description: string
  children: ReactNode
  region?: boolean
  plain?: boolean
  compact?: boolean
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
        className={`scroll-mt-32 cursor-pointer marker:text-accent-700 ${compact ? 'panel-inset py-3' : 'panel-header'}`}
      >
        <span className="ml-2 font-semibold text-sm">{title}</span>
        {modified && <span className="ml-2 text-xs font-medium text-amber-800">Modified</span>}
        <span
          className={`text-xs text-ink-muted ${compact ? 'sr-only sm:not-sr-only sm:ml-2 sm:inline-block' : 'mt-1 block'}`}
        >
          {description}
        </span>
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
