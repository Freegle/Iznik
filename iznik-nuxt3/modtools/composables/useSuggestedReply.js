// Finds the reply in an answer from the AI Support Helper, and gets it ready for Discourse.

// A heading: a line that starts with the words in bold or after hashes, or that is only the words. A sentence that
// happens to start with them is part of the analysis.
const REPLY_HEADING =
  /^\s*((#{1,6}\s*(\*\*|__)?|\*\*|__)\s*suggested reply\b.*|suggested reply:?\s*)$/i
const ANY_HEADING = /^\s*(#{1,6}\s|\*\*|__|-{3,})/
const QUOTED = /^\s{0,3}>\s?/

// The blockquote straight after a heading, without its marks, which is how the helper is told to write a reply.
// Anything else after the heading could be analysis meant only for the volunteer, so it is not guessed at.
function under(lines) {
  const start = lines.findIndex((l) => l.trim())
  if (start < 0 || !QUOTED.test(lines[start])) return ''
  const rest = lines.slice(start)

  const words = []
  for (let i = 0; i < rest.length; i++) {
    if (QUOTED.test(rest[i])) {
      words.push(rest[i].replace(QUOTED, ''))
    } else if (rest[i].trim()) {
      // Markdown lets a quoted paragraph run on without the mark.
      if (!rest[i - 1].trim() || ANY_HEADING.test(rest[i])) break
      words.push(rest[i].trim())
    } else {
      // A gap between two quoted paragraphs is still the same reply.
      const next = rest.slice(i).find((l) => l.trim())
      if (!next || !QUOTED.test(next)) break
      words.push('')
    }
  }
  return words.join('\n').trim()
}

// The last suggested reply in the answer, or '' when there is none.
export function suggestedReply(markdown) {
  const lines = String(markdown || '')
    .replace(/\r\n?/g, '\n')
    .split('\n')
  let found = ''
  lines.forEach((line, i) => {
    if (REPLY_HEADING.test(line)) found = under(lines.slice(i + 1)) || found
  })
  return found
}

// The reply as it goes on Discourse: tagged for the person it answers, which is what tells them, and without
// the sign-off that ends an email.
export function forDiscourse(reply, author) {
  const words = reply
    .replace(/\n\s*(best wishes|kind regards)[,.!]?\s*$/i, '')
    .trim()
  const name = author.replace(/[.*+?^${}()|[\]\\-]/g, '\\$&')
  if (new RegExp(`(^|[^\\w@])@${name}(?![\\w-]|\\.\\w)`, 'i').test(words)) {
    return words
  }
  const greeting = /^(hi|hello|dear)( [^\n,.!]{1,40})?[,.!]?[ \t]*(?=\n)/i
  return greeting.test(words)
    ? words.replace(greeting, () => `Hi @${author}`)
    : `@${author} ${words}`
}
