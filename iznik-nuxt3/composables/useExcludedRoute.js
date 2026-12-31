import { initialSearchParams } from '~/composables/initialSearch'

// Pages where a modal on arrival would be in the way of something the member came to do, or that
// do not suit a promotion. Prefixes, matched on whole path segments.
const EXCLUDED = [
  // Arrived at from an email to finish something.
  '/unsubscribe',
  '/forgot',
  '/marketing-optout',
  '/merge',
  '/chats',
  // Partway through posting, or returning from a payment.
  '/give',
  '/ask',
  '/post',
  '/donate',
  '/donated',
  '/giftaid',
  // Legal and privacy.
  '/privacy',
  '/terms',
  '/disclaimer',
  '/mydata',
  '/security',
  // About the app already, or not the member site.
  '/mobile',
  '/modtools',
]

export function excludedRoute(path, query = {}) {
  // A login link from an email carries the member's key.
  if (query?.k || initialSearchParams().has('k')) return true
  const p = String(path || '/')
  return EXCLUDED.some((e) => p === e || p.startsWith(e + '/'))
}
