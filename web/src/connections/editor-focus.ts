// Keep the outer app shell in place even when the mobile header takes up part of the viewport.
export function focusEditorField(target: HTMLElement) {
  target.focus({ preventScroll: true })
  const main = target.closest('main')
  if (!main) return
  const bounds = main.getBoundingClientRect()
  const rect = target.getBoundingClientRect()
  main.scrollTo?.({
    top: main.scrollTop + rect.top - bounds.top + (rect.height - bounds.height) / 2,
    behavior: 'instant',
  })
}
