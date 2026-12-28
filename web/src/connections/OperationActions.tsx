import { useRef, useState, type ReactNode } from 'react'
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
  return (
    <div
      className="relative"
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) setOpen(false)
      }}
      onKeyDown={(e) => {
        if (open && e.key === 'Escape') {
          e.stopPropagation()
          setOpen(false)
          trigger.current?.focus()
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
        hidden={!open}
        className={
          'absolute z-10 mt-1 w-max max-w-[80vw] surface-card p-2 shadow-floating ' +
          (name ? 'right-0' : 'left-0')
        }
        onClick={(e) => {
          if ((e.target as Element).closest('button,input')) {
            setOpen(false)
            trigger.current?.focus()
          }
        }}
      >
        <div className="grid gap-1">{children}</div>
      </div>
    </div>
  )
}
