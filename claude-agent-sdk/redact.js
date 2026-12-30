'use strict'

// Hides the secrets that our own links carry (login keys, unsubscribe keys, merge and sign-in
// parameters, session tokens) in any text, leaving the rest of the text as it was. Message text,
// emails, stored link addresses and log lines can all quote such a link, so every value that
// db_query, query_dump and the log search return goes through here. The Go API does the same to
// what it logs (misc/redact.go), with the same list; the tests share the same cases.

const HIDDEN = '[redacted]'
const NAMES = [
  'k', 'jwt', 'token', 'persistent', 'sso', 'sig', 'uid', 'partner', 'key', 'edittoken', 'proof',
  'secret', 'password', 'newpassword', 'rt', 'validatekey', 'confirmkey',
]

// Where a parameter can start: ? & or ; (which also covers &amp;), JSON's \u0026, or a ? or &
// percent-encoded, once or more, inside another address. A value runs to the next of those.
const SEP = '(?:[?&;]|\\\\u0026|%(?:25)*(?:3[Ff]|26))'
const EQ = '(?:=|%(?:25)*3[Dd])'
const VALUE = '(?:[^&#"\'\\\\\\s<>%;]|%(?:25)*(?:[013-9A-Fa-f][0-9A-Fa-f]|2[0-247-9A-Fa-f]))+'
const SLASH = '(?:/|%(?:25)*2[Ff])'
const PARAM = new RegExp(`(${SEP}(?:${NAMES.join('|')})${EQ})${VALUE}`, 'gi')
// Links that carry the key in the path.
const PATH = new RegExp(
  `(${SLASH}(?:settings${SLASH}confirmmail|clearance${SLASH}update|bulkoffer${SLASH}update|one-click-unsubscribe${SLASH}[0-9]+)${SLASH})[^/?&#"'\\\\\\s<>%]+`,
  'gi'
)
// The List-Unsubscribe address, which holds the login key.
const UNSUBSCRIBE = /(unsubscribe-[0-9]+-)[A-Za-z0-9]+(?=-)/gi
// A cheap test first: most text holds no candidate at all.
const CANDIDATE = new RegExp(`(?:${NAMES.join('|')})${EQ}|confirmmail|update|unsubscribe`, 'i')

function hideLoginKeys(text) {
  if (typeof text !== 'string' || !CANDIDATE.test(text)) return text
  return text.replace(PARAM, `$1${HIDDEN}`).replace(PATH, `$1${HIDDEN}`).replace(UNSUBSCRIBE, `$1${HIDDEN}`)
}

// Applies hideLoginKeys to every string inside rows, arrays and objects. A binary value that is
// really text is read as text first, since a key inside it would otherwise come out as a list of bytes.
function hideLoginKeysDeep(value) {
  if (typeof value === 'string') return hideLoginKeys(value)
  if (Buffer.isBuffer(value)) {
    const text = value.toString('utf8')
    return Buffer.from(text, 'utf8').equals(value) ? hideLoginKeys(text) : value
  }
  if (Array.isArray(value)) return value.map(hideLoginKeysDeep)
  if (value && typeof value === 'object' && !(value instanceof Date)) {
    const out = {}
    for (const [k, v] of Object.entries(value)) out[k] = hideLoginKeysDeep(v)
    return out
  }
  return value
}

module.exports = { hideLoginKeys, hideLoginKeysDeep }
