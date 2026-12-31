import { ApiError } from './api'

/** User-facing text; `overrides` lets a screen explain what a status means there. */
export function describe(error: unknown, overrides: Partial<Record<number, string>> = {}): string {
  if (!(error instanceof ApiError)) return 'Something went wrong in the app. Reload the page.'
  const known = overrides[error.status]
  if (known) return known
  if (error.code === 'refresh_unavailable') return 'Could not renew your sign-in. Check the connection and try again.'
  switch (error.status) {
    case 0:
      return 'Cannot reach the server. Check the connection and try again.'
    case 400:
      return 'Some of the details are not valid. Check them and try again.'
    case 401:
      return 'Your sign-in has expired. Sign in again.'
    case 403:
      return 'This account is not allowed to do that.'
    case 404:
      return 'Not found. It may have just changed.'
    case 409:
      return 'Someone else just changed this. Review it and try again.'
    case 429:
      return 'Too many attempts. Wait a moment and try again.'
    default:
      return `The server had an error (${error.status}).${error.requestId ? ` Reference: ${error.requestId}` : ''}`
  }
}
