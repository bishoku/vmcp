import { ApiError } from '../api'
export function problem(e: unknown) {
  if (e instanceof ApiError && e.errors.length)
    return e.errors.map((x) => [x.field, x.message].filter(Boolean).join(' ')).join('. ')
  return e instanceof Error ? e.message : 'Request failed. Try again.'
}
