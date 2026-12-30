'use strict'

// Hides the secrets that our own links carry (login keys, unsubscribe keys, merge and sign-in
// parameters, session tokens) in any text, leaving the rest of the text as it was. Message text,
// emails, stored link addresses and log lines can all quote such a link, so every value that
// db_query, query_dump and the log search return goes through here. The Go API's misc package does
// the same for what it logs.

const NAMES = 'k|key|uid|sso|sig|jwt|token|persistent|validatekey|confirmkey|edittoken'

// Where a parameter can start: ? or &, written plainly, as &amp; or \u0026, or percent-encoded
// inside another address.
const PARAM = new RegExp(
  `((?:[?&]|&amp;|\\\\u0026|%3F|%26)(?:${NAMES})(?:=|%3D))((?:[^&#\\s"'<>\\\\%]|%(?!26|23)[0-9A-F]{2})+)`,
  'gi'
)
// The one-click unsubscribe link carries its key in the path.
const PATH = /(one-click-unsubscribe(?:\/|%2F)\d+(?:\/|%2F))([^/?#&\s"'<>\\%]+)/gi
// A cheap test first: most text holds no candidate at all.
const CANDIDATE = new RegExp(`(?:${NAMES})(?:=|%3D)|one-click-unsubscribe`, 'i')

function hideLoginKeys(text) {
  if (typeof text !== 'string' || !CANDIDATE.test(text)) return text
  return text.replace(PARAM, '$1REDACTED').replace(PATH, '$1REDACTED')
}

// Applies hideLoginKeys to every string inside rows, arrays and objects. A binary value is read as
// text first, since a key inside it would otherwise come out as a list of bytes.
function hideLoginKeysDeep(value) {
  if (typeof value === 'string') return hideLoginKeys(value)
  if (Buffer.isBuffer(value)) return hideLoginKeys(value.toString('utf8'))
  if (Array.isArray(value)) return value.map(hideLoginKeysDeep)
  if (value && typeof value === 'object' && !(value instanceof Date)) {
    const out = {}
    for (const [k, v] of Object.entries(value)) out[k] = hideLoginKeysDeep(v)
    return out
  }
  return value
}

module.exports = { hideLoginKeys, hideLoginKeysDeep }
