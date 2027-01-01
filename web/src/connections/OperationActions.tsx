import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { ChevronDown, Ellipsis } from 'lucide-react'
import { btn } from '../styles'

export default function OperationActions({
  name,
  children,
}: {
  name?: string
  children: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (!open) return
    const panel = menu.current!
    const button = trigger.current!
    // The operations list scrolls independently. Keep the menu in the top layer.
    if (panel.showPopover) panel.showPopover()
    else panel.removeAttribute('popover')
    const position = () => {
      const rect = button.getBoundingClientRect()
      const gap = 4
      const inset = 8
      const above = rect.top - inset - gap
      const below = innerHeight - rect.bottom - inset - gap
      panel.style.maxHeight = Math.max(0, above, below) + 'px'
      const { width, height } = panel.getBoundingClientRect()
      const left = name ? rect.right - width : rect.left
      panel.style.left = Math.max(inset, Math.min(left, innerWidth - width - inset)) + 'px'
      panel.style.top =
        (height > below && above > below ? rect.top - gap - height : rect.bottom + gap) + 'px'
    }
    const outside = (e: PointerEvent) => {
      if (!panel.contains(e.target as Node) && !button.contains(e.target as Node)) setOpen(false)
    }
    position()
    const observer =
      typeof IntersectionObserver === 'undefined'
        ? null
        : new IntersectionObserver(([entry]) => {
            if (!entry.isIntersecting) setOpen(false)
          })
    observer?.observe(button)
    document.addEventListener('pointerdown', outside)
    window.addEventListener('resize', position)
    window.addEventListener('scroll', position, true)
    return () => {
      observer?.disconnect()
      panel.hidePopover?.()
      document.removeEventListener('pointerdown', outside)
      window.removeEventListener('resize', position)
      window.removeEventListener('scroll', position, true)
    }
  }, [open, name])
  return (
    <div
      className="relative"
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) setOpen(false)
      }}
      onKeyDown={(e) => {
        if (open && e.key === 'Escape') {
          e.preventDefault()
          e.stopPropagation()
          setOpen(false)
          trigger.current?.focus({ preventScroll: true })
        }
      }}
    >
      <button
        ref={trigger}
        type="button"
        aria-expanded={open}
        aria-label={name ? 'More actions for ' + name : undefined}
        className={btn}
        onClick={() => setOpen(!open)}
      >
        {name ? (
          <Ellipsis className="icon-control" aria-hidden />
        ) : (
          <>
            Import / export <ChevronDown className="icon-inline" aria-hidden />
          </>
        )}
      </button>
      <div
        ref={menu}
        hidden={!open}
        popover="manual"
        className="fixed inset-auto m-0 z-10 w-max max-w-[80vw] overflow-auto surface-card p-2 shadow-floating"
        onClickCapture={(e) => {
          // Confirmation dialogs capture document.activeElement in the action handler.
          if (!(e.target as Element).closest('button,input')) return
          trigger.current?.focus({ preventScroll: true })
          setOpen(false)
        }}
      >
        <div className="grid gap-1">{children}</div>
      </div>
    </div>
  )
}
