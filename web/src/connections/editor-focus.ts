import { findField, focusField } from '../form-validation'

// Mounted fields may belong to a hidden tab or a collapsed disclosure.
export function revealEditorError(
  root: HTMLElement | null,
  field: string,
  select: (id: string) => void,
) {
  const target = findField(root, field)
  const section = target?.closest<HTMLElement>('[data-section]')?.dataset.section
  if (!target || !section) {
    focusField(root, field)
    return
  }
  select(section)
  requestAnimationFrame(() => {
    if (!target.isConnected || target.matches(':disabled')) return
    for (let node = target.parentElement; node && node !== root; node = node.parentElement) {
      if (node instanceof HTMLDetailsElement) node.open = true
    }
    focusEditorField(target)
  })
}

// Keep the outer app shell in place even when the mobile header takes up part of the viewport.
export function focusEditorField(target: HTMLElement) {
  // Chromium can defer focusability for one frame after a closed details element opens.
  const previous = document.activeElement
  target.focus({ preventScroll: true })
  if (document.activeElement !== target)
    requestAnimationFrame(() => {
      if (target.isConnected && document.activeElement === previous)
        target.focus({ preventScroll: true })
    })
  const main = target.closest('main')
  if (!main) return
  const bounds = main.getBoundingClientRect()
  const rect = target.getBoundingClientRect()
  main.scrollTo?.({
    top: main.scrollTop + rect.top - bounds.top + (rect.height - bounds.height) / 2,
    behavior: 'instant',
  })
}
