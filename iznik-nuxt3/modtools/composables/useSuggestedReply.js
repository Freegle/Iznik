// Finds the reply in an answer from the AI Support Helper, and gets it ready for Discourse.

const REPLY_HEADING = /^\s*(#{1,6}\s*)?(\*\*|__)?\s*suggested reply\b.*$/i
const ANY_HEADING = /^\s*(#{1,6}\s+\S.*|\*\*[^*]+\*\*:?|__[^_]+__:?|-{3,})\s*$/
const QUOTED = /^\s{0,3}>\s?/

// The words after a heading: the blockquote that follows it, which is how the helper is told to write a reply,
// or everything up to the next heading when it has not used one.
function under(lines) {
  const start = lines.findIndex((l) => l.trim())
  if (start < 0) return ''
  const rest = lines.slice(start)

  if (!QUOTED.test(rest[0])) {
    const end = rest.findIndex((l) => ANY_HEADING.test(l))
    return (end < 0 ? rest : rest.slice(0, end)).join('\n').trim()
  }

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
