// The site is public, so post text is shown with email addresses and phone numbers hidden, using the
// same patterns and replacements as the main API does for anyone not logged in (EMAIL_REGEXP and
// PHONE_REGEXP in iznik-server-go/utils/utils.go).
const EMAIL = /[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b/g
const PHONE = /[0-9]{4,}/g

export function maskContact(text: string | null | undefined): string | null {
  if (text === null || text === undefined) return null
  return text.replace(EMAIL, '***@***.com').replace(PHONE, '***')
}
