// Cleans what is sent to Sentry: page addresses, breadcrumbs, spans and error data. Addresses
// lose their login keys and tokens through redactSecrets, and any field whose name says it holds
// a secret (a password, a session token, an Authorization header) is replaced. Everything else is
// left as it was, so reports stay useful.
//
// The page's own objects are never changed: a console breadcrumb holds the very objects that were
// logged, so anything that needs cleaning is copied first.
import { redactSecrets } from '~/composables/redactSecrets'

const REDACTED = '[redacted]'

// Field names, in lower case, whose values are always secret.
const SECRET_FIELDS = new Set([
  'authorization',
  'authorization2',
  'cookie',
  'set-cookie',
  'password',
  'newpassword',
  'jwt',
  'persistent',
  'token',
  'credential',
  'id_token',
  'idtoken',
  'k',
  'sso',
  'sig',
  'secret',
  'edittoken',
  'proof',
  'validatekey',
  'confirmkey',
  'api_key',
  'apikey',
])

// Deeper than Sentry keeps by default; anything past it is dropped rather than sent unread.
const MAX_DEPTH = 10

function isPlainObject(v) {
  const proto = Object.getPrototypeOf(v)
  return proto === Object.prototype || proto === null
}

function scrub(value, depth, seen) {
  if (typeof value === 'string') return redactSecrets(value)
  if (!value || typeof value !== 'object') return value
  if (depth > MAX_DEPTH) return '[too deep]'
  if (seen.has(value)) return '[loop]'

  if (Array.isArray(value)) {
    seen.add(value)
    const out = value.map((v) => scrub(v, depth + 1, seen))
    seen.delete(value)
    return out
  }

  let source = value
  if (value instanceof Error) {
    // Its message and stack are not enumerable, so they are copied by name.
    source = { ...value, name: value.name, message: value.message }
    if (value.stack) source.stack = value.stack
  } else if (!isPlainObject(value)) {
    // A date, a DOM node, an event: Sentry describes these itself.
    return value
  }

  seen.add(value)
  const out = {}
  for (const [name, v] of Object.entries(source)) {
    out[name] = SECRET_FIELDS.has(name.toLowerCase())
      ? REDACTED
      : scrub(v, depth + 1, seen)
  }
  seen.delete(value)
  return out
}

// An error or transaction event. The event is Sentry's own, so it is updated and returned; what
// hangs off it is copied where it needs cleaning.
export function scrubSentryEvent(event) {
  if (!event || typeof event !== 'object') return event
  const seen = new WeakSet()
  for (const [name, v] of Object.entries(event)) {
    event[name] = SECRET_FIELDS.has(name.toLowerCase())
      ? REDACTED
      : scrub(v, 1, seen)
  }
  return event
}

export function scrubSentryBreadcrumb(breadcrumb) {
  if (!breadcrumb || typeof breadcrumb !== 'object') return breadcrumb
  return scrub(breadcrumb, 0, new WeakSet())
}
