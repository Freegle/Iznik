import twemoji from 'twemoji'

// The code points of an escape such as "1f44d-1f3fb", or null when it is not an emoji. Each part
// must be 1 to 6 hex digits naming a real character, not half of a surrogate pair. Only characters
// outside plain ASCII are decoded, apart from a digit, # or * that starts a keycap (followed by
// FE0F or 20E3), so the escape cannot be used to spell out ordinary text. The same rule as
// EmojiUtils::decodeEmojis on the server.
function emojiCodePoints(escape) {
  const codePoints = []
  for (const part of escape.split('-')) {
    if (!/^[0-9a-f]{1,6}$/i.test(part)) return null
    const value = parseInt(part, 16)
    if (value > 0x10ffff || (value >= 0xd800 && value <= 0xdfff)) return null
    codePoints.push(value)
  }

  for (let i = 0; i < codePoints.length; i++) {
    const value = codePoints[i]
    if (value >= 0x80) continue
    const next = codePoints[i + 1]
    const keycap =
      (value === 0x23 || value === 0x2a || (value >= 0x30 && value <= 0x39)) &&
      (next === 0xfe0f || next === 0x20e3)
    if (!keycap) return null
  }

  return codePoints
}

export function twem(msg) {
  if (typeof msg === 'number') {
    // This can happen if people post just numeric values.
    msg += ''
  }

  if (typeof msg === 'string') {
    msg = msg.replace(/\\\\u(.*?)\\\\u/g, function (match, contents) {
      const codePoints = emojiCodePoints(contents)
      return codePoints ? String.fromCodePoint(...codePoints) : match
    })
  }

  return msg
}

export function untwem(msg) {
  msg = twemoji.replace(msg, function (emoji) {
    return '\\\\u' + twemoji.convert.toCodePoint(emoji) + '\\\\u'
  })

  return msg
}
