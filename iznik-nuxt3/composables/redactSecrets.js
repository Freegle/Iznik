// Takes the login key and the other secrets our own links carry out of an address before
// it is logged. The server does the same to everything it writes (misc.RedactSecrets in the
// Go API); this keeps them from leaving the browser at all. The user id, src, utm_* and the
// rest of the address stay, because the reports use them.

const REDACTED = '[redacted]'

// Query names whose values are secrets: the login key, session tokens, Discourse sign-in,
// merge offer and partner keys (partner, key, api_key, apikey). The same list as misc/redact.go.
const SECRET_NAMES = [
  'k',
  'jwt',
  'token',
  'persistent',
  'sso',
  'sig',
  'uid',
  'partner',
  'key',
  'edittoken',
  'proof',
  'secret',
  'password',
  'newpassword',
  'rt',
  'validatekey',
  'confirmkey',
  'api_key',
  'apikey',
]

const SEP = '(?:[?&;]|\\\\u0026|%(?:25)*(?:3[Ff]|26))'
const EQ = '(?:=|%(?:25)*3[Dd])'
const VALUE =
  '(?:[^&#"\'\\\\\\s<>%;]|%(?:25)*(?:[013-9A-Fa-f][0-9A-Fa-f]|2[0-247-9A-Fa-f]))+'
const SLASH = '(?:/|%(?:25)*2[Ff])'

const QUERY_RE = new RegExp(
  `(${SEP}(?:${SECRET_NAMES.join('|')})${EQ})${VALUE}`,
  'gi'
)
const PATH_RE = new RegExp(
  `(${SLASH}(?:settings${SLASH}confirmmail|clearance${SLASH}update|bulkoffer${SLASH}update|one-click-unsubscribe${SLASH}[0-9]+)${SLASH})[^/?&#"'\\\\\\s<>%]+`,
  'gi'
)

// The List-Unsubscribe address, which holds the login key.
const UNSUBSCRIBE_RE = /(unsubscribe-[0-9]+-)[A-Za-z0-9]+(?=-)/gi

export function redactSecrets(s) {
  if (typeof s !== 'string' || !s) return s
  return s
    .replace(QUERY_RE, `$1${REDACTED}`)
    .replace(PATH_RE, `$1${REDACTED}`)
    .replace(UNSUBSCRIBE_RE, `$1${REDACTED}`)
}

// A route's query object, with secret values hidden and addresses in other values cleaned.
export function redactQuery(query) {
  if (!query || typeof query !== 'object') return query
  const out = {}
  for (const [name, value] of Object.entries(query)) {
    if (SECRET_NAMES.includes(name.toLowerCase())) {
      out[name] = REDACTED
    } else if (Array.isArray(value)) {
      out[name] = value.map(redactSecrets)
    } else {
      out[name] = redactSecrets(value)
    }
  }
  return out
}
