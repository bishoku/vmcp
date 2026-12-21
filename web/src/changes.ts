import { createContext, useContext } from 'react'
// Undefined means the server does not expose the change request API.
export const ChangeMode = createContext<boolean | undefined>(undefined)
export function useChangeMode() {
  return useContext(ChangeMode)
}
export type ChangeRequest = {
  id: string
  kind: 'upstream' | 'virtual_server'
  slug: string
  status: string
  requestedBy: string
  reason: string
  operation: string
  applyAt: string
  createdAt: string
  appliedAt?: string
  canApprove: boolean
  canManage: boolean
  canCancel: boolean
  changes?: Record<string, { old?: unknown; new?: unknown; redacted?: boolean }>
  events?: {
    action: string
    actor: string
    at: string
    comment: string
    externalReference: string
  }[]
}
export type Review = {
  preview: ChangeRequest
  submit: (reason: string, at: string) => Promise<ChangeRequest>
  finish: (submitted: boolean) => void
}
export class ReviewClosed extends Error {
  readonly submitted: boolean
  constructor(submitted: boolean) {
    super(submitted ? 'Change request submitted.' : 'Review cancelled.')
    this.submitted = submitted
  }
}
let reviewer: ((review: Review) => void) | undefined
export function registerReviewer(fn: (review: Review) => void) {
  reviewer = fn
  return () => {
    reviewer = undefined
  }
}
export function requiresReview() {
  return !!reviewer
}
export async function reviewWrite(
  send: (headers: Record<string, string>) => Promise<ChangeRequest>,
): Promise<never> {
  const show = reviewer
  if (!show) throw new Error('Reload before submitting.')
  const preview = await send({ 'X-VMCP-Change-Preview': 'true' })
  if (show !== reviewer) throw new Error('Session changed. Reload before submitting.')
  const submitted = await new Promise<boolean>((finish) =>
    show({
      preview,
      finish,
      submit: (reason, at) =>
        send({
          'X-VMCP-Change-Reason': btoa(
            Array.from(new TextEncoder().encode(reason), (b) => String.fromCharCode(b)).join(''),
          ),
          'X-VMCP-Apply-At': at,
        }),
    }),
  )
  throw new ReviewClosed(submitted)
}
