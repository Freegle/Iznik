// What a draft reply must satisfy before a person is shown it.
//
// Hard checks drop the draft. They mirror CheckReplyText in iznik-server-go/forumreply:
// both read test/fixtures/reply_texts.json, so a draft that passes here passes there. The
// only difference is the length limit, which is tighter here (a person may add a little
// before sending). Soft checks produce warnings the reviewer sees beside the draft.

import { readdirSync } from 'node:fs'
import { join } from 'node:path'
import { PHONE, safeQuote } from './text.mjs'

export const MAX_REPLY_CHARS = 1500

// Each innermost bracket group is read, so a stray "[" earlier on the line cannot hide a tag. A
// group is forum markup when the character after it is not "(" (so a markdown link label
// never counts) and its content is a bare tag, a tag with a value, or a tag with attributes (a space,
// then something holding "="). Words in brackets such as "[list of options]" are not markup.
const BRACKET_GROUP = /\[[^[\]\n]*\]/gu
const BB_BARE = /^\/?(quote|details|poll|wrap|spoiler|code|date|img|url|email|b|i|u|s|size|color|center|right|left|list|table|tr|td)$/iu
const BB_VALUE = /^(quote|details|poll|wrap|spoiler|code|date|img|url|email|b|i|u|s|size|color|center|right|left|list|table|tr|td)=/iu
const BB_ATTRIBUTE = /^(quote|details|poll|wrap|spoiler|date|img|url|list|size|color) [^=]*=/iu
// A closing tag of any name, which is how the forum writes one: a tag it knows only through a plugin
// is caught by its closing tag too.
const BB_CLOSE_ANY = /^\/[A-Za-z]+$/u
const REF_DEFINITION = /^[ \t]{0,3}\[[^\]\n]+\]:[ \t]/mu
const REF_USE = /\]\[[^\]\n]*\]/u
const SCHEME = /\b(javascript|data|vbscript|file|mailto):/iu
const URL_RE = /\b[a-z][a-z0-9+.-]*:\/\/[^\s<>[\]"']+/giu
const WWW_RE = /\bwww\.[^\s<>[\]"']+/giu
const MD_TARGET = /\]\(\s*([^)\s]*)/gu
const PROTOCOL_RELATIVE = /(^|[\s(])\/\/[A-Za-z0-9]/u
// A bare domain is what the forum would turn into a link. Each maximal run of dotted labels (in
// letters, accents and digits of any script, since the forum links accented hosts too) is read
// in code (bareDomainCandidates), the same way as in the Go checker.
const DOMAIN_RUN = /[\p{L}\p{M}\p{N}-]+(?:\.[\p{L}\p{M}\p{N}-]+)+/gu
const BARE_TLDS = new Set(['com', 'net', 'org', 'io', 'onion', 'co', 'tv', 'ru', 'cn', 'us', 'uk', 'me', 'de', 'fr', 'fi', 'gov'])
const DOMAIN_PREFIX = /[A-Za-z0-9@._%+/:-]/u
const PATH_END = /[\t\n\f\r\v <>[\]"']/u
const EMAIL_SHAPE = /^[^@]+@[^@]+\.[^@.]{2,}$/u
const EDGE_PUNCTUATION = /^[<>()[\]"',;:.!?]+|[<>()[\]"',;:.!?]+$/gu
// An "@" directly before a letter, digit or underscore tags somebody. The first group is the forum name that
// follows. The second is set when the name does not end there: the forum drops a backslash, so "@Bob\_x" is
// "@Bob_x" to it, and it may take an accented letter as part of the name.
const TAG = /@(?=[\p{L}\p{Nd}_\\])([A-Za-z0-9_.-]*)([\p{L}\p{M}\p{N}\\]?)/gu
// A character written as a code, which the forum turns back into the character: "&#64;" is "@".
const CHARACTER_CODE = /&(?:#[0-9]+|#[xX][0-9A-Fa-f]+|[A-Za-z][A-Za-z0-9]*);/
const SUPPORT_PHRASES = [
  /\b(e-?mail|mail|contact|write to|get in touch with|ask|message|tell|drop|forward (?:it|this|that|them) to|pass (?:it|this|that|them) (?:on )?to|send (?:it|this|that|them|the details|details) to|raise (?:it|this|that) with|report (?:it|this|that) to|refer (?:it|this|that) to)\s+(?:the\s+)?support\b/iu,
  /\bsupport\s+(mailbox|team|address|inbox|email|e-mail|line|desk|volunteers)\b/iu,
  /\bsupport\s+at\s+ilovefreegle\b/iu,
]
const OWN_ADDRESS_END = '@ilovefreegle.org'

const PROMISES = [
  /\bI['’]?ll let you know\b/i,
  /\bwill be fixed\b/i,
  /\bget back to you\b/i,
  /\bI['’]?ll (come|get) back\b/i,
  /\bwe['’]?ll (fix|look into|get back)\b/i,
  /\b(someone|a developer|the team|we)(?:\s+will|\s*['’]ll)\s+(look|fix|sort|pick|get)/i,
]
const FILE_NAME = /\b[\w./[\]-]+\.(vue|js|mjs|ts|php|go|json)\b/
const LONG_NUMBER = /\b\d{5,}\b/
const STOCK = ['I hope this helps', 'I understand your frustration', 'rest assured', 'please be advised', 'thanks for your patience']

// Every invisible format character goes (Unicode category Cf, which covers zero-width, bidi and
// soft-hyphen characters), and so do U+180E and the variation selectors. Every other space but a
// line break and a tab, and the line and paragraph separators, become a plain space.
const INVISIBLE = /[\p{Cf}\u180e\ufe00-\ufe0f]/gu
const ODD_SPACE = /[\u00a0\u1680\u2000-\u200a\u202f\u205f\u3000\u0085\u000b\u000c\u2028\u2029]/g

/**
 * The text as it is stored and posted: line endings are plain, invisible characters are gone,
 * odd spaces and line separators are plain spaces and the ends are trimmed. Dashes used as punctuation become
 * commas (or a list dash at the start of a line), trailing spaces go and runs of blank lines
 * shrink. Go's NormaliseReplyText does the first four steps and the same checks follow.
 */
export function normalise(text) {
  return String(text ?? '')
    .replace(/\r\n?/g, '\n')
    .replace(INVISIBLE, '')
    .replace(ODD_SPACE, ' ')
    .replace(/^([ \t]*)[–—][ \t]+/gm, '$1- ')
    .replace(/[ \t]*[–—][ \t]*/g, ', ')
    .replace(/[ \t]+$/gm, '')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

/** What a reply quotes of the post it answers. Empty when the post has nothing to quote. */
export function quoteFor(post) {
  return safeQuote(post?.text ?? '') || (post?.hasImage ? '(a picture)' : '')
}

const URL_SHAPE = /^https?:\/\/[a-z0-9.-]+(?:[/?#]|$)/iu
// A control character in an address is refused, as Go's parser refuses it.
const CONTROL = /[\u0000-\u001f\u007f]/u

/**
 * A link a reply may carry. The text must be http or https with exactly two slashes and a plain
 * host (no port, no user name), the host must be on the list and must not end in a dot, and
 * github.com is further limited to /Freegle/ with no climbing out by "..", "." or an encoded
 * slash, dot or backslash. Judged on the text as written, not on a parsed and tidied copy.
 */
export function allowedUrl(raw, linkHosts) {
  if (typeof raw !== 'string' || !URL_SHAPE.test(raw) || raw.includes('\\') || /%(?![0-9a-f]{2})/iu.test(raw) || CONTROL.test(raw)) return false
  let u
  try {
    u = new URL(raw)
  } catch {
    return false
  }
  const host = u.hostname.toLowerCase()
  if (host.endsWith('.')) return false
  if (!linkHosts.map((h) => h.toLowerCase()).includes(host)) return false
  if (host !== 'github.com') return true
  const path = raw.replace(/^https?:\/\/[^/?#]*/iu, '').split(/[?#]/)[0]
  if (!path.startsWith('/Freegle/')) return false
  if (path.includes('%')) return false
  return !path.split('/').some((seg) => seg === '.' || seg === '..')
}

// Lowercases A to Z and nothing else. Full Unicode lowercasing would turn a look-alike such as the
// dotted capital I into an ASCII letter, and JavaScript and Go do not agree on how.
const asciiLower = (s) => s.replace(/[A-Z]/g, (c) => c.toLowerCase())

const trimUrl = (s) => s.replace(/[.,;:!?)]+$/, '')

/** Whether the text holds a forum markup tag in square brackets. */
function hasForumMarkup(text) {
  for (const m of text.matchAll(BRACKET_GROUP)) {
    const content = m[0].slice(1, -1)
    // A closing tag is markup wherever it stands, even before "(": the forum shows no tag without
    // its closing tag, so refusing every one of them leaves nothing that can take effect.
    if (content.startsWith('/') && BB_BARE.test(content)) return true
    if (text[m.index + m[0].length] === '(') continue
    if (BB_BARE.test(content) || BB_VALUE.test(content) || BB_ATTRIBUTE.test(content) || BB_CLOSE_ANY.test(content)) return true
  }
  return false
}

/**
 * What the forum would turn into a link without a scheme, each as an address without its scheme.
 * Every maximal run of dotted labels is split at the dots; each label after the first that is a link
 * top-level name ends a candidate host, and when that label is the last of the run and a "/" follows,
 * the path is added.
 */
function bareDomainCandidates(text) {
  const out = []
  for (const m of text.matchAll(DOMAIN_RUN)) {
    if (m.index > 0 && DOMAIN_PREFIX.test(text[m.index - 1])) continue
    const labels = m[0].split('.')
    const end = m.index + m[0].length
    for (let i = 1; i < labels.length; i++) {
      if (!BARE_TLDS.has(asciiLower(labels[i]))) continue
      let cand = labels.slice(0, i + 1).join('.')
      if (i === labels.length - 1 && text[end] === '/') {
        let stop = end
        while (stop < text.length && !PATH_END.test(text[stop])) stop++
        cand += trimUrl(text.slice(end, stop))
      }
      out.push(cand)
    }
  }
  return out
}

/** The forum names tagged with "@", as written. A tag that could be read as some other name is ''. */
export function tagsIn(text) {
  return [...text.matchAll(TAG)].map((m) => (m[2] ? '' : m[1].replace(/[.-]+$/, '')))
}

/** Whether `name` is one of `people`. The forum ignores capitals in a name. */
const isOneOf = (people, name) => people.some((p) => asciiLower(p) === asciiLower(name))

/**
 * The first hard failure in the (already normalised) text, or null. `people` are the forum names the text
 * may tag. A tag for anybody else fails, so a reply can never call on a whole group.
 */
export function hardFailure(text, { authorInsider = false, people = [], cfg }) {
  const length = [...text].length
  if (length < 1) return 'empty'
  if (length > MAX_REPLY_CHARS) return 'too-long'
  if (/<[A-Za-z/!]/.test(text) || CHARACTER_CODE.test(text)) return 'html'
  if (hasForumMarkup(text)) return 'bbcode'
  if (text.includes('![')) return 'image'
  if (REF_DEFINITION.test(text) || REF_USE.test(text)) return 'reference-link'
  for (const m of text.matchAll(MD_TARGET)) if (!allowedUrl(m[1], cfg.linkHosts)) return 'link-not-allowed'
  if (SCHEME.test(text)) return 'bad-scheme'
  for (const m of text.matchAll(URL_RE)) if (!allowedUrl(trimUrl(m[0]), cfg.linkHosts)) return 'link-not-allowed'
  for (const m of text.matchAll(WWW_RE)) if (!allowedUrl(`https://${trimUrl(m[0])}`, cfg.linkHosts)) return 'link-not-allowed'
  if (PROTOCOL_RELATIVE.test(text)) return 'link-not-allowed'
  for (const cand of bareDomainCandidates(text)) if (!allowedUrl(`https://${cand}`, cfg.linkHosts)) return 'link-not-allowed'

  // Addresses: any token that looks like one must be ours. The ones that are ours are blanked
  // before the tags are read, so that a mailbox address is not taken for one.
  // Only the address's own place in the text is blanked, as the Go checker does it.
  let rest = ''
  let last = 0
  for (const m of text.matchAll(/[^\t\n\f\r ]+/g)) {
    const token = m[0]
    if (!token.includes('@')) continue
    const bare = token.replace(EDGE_PUNCTUATION, '')
    if (!EMAIL_SHAPE.test(bare)) continue
    if (!asciiLower(bare).endsWith(OWN_ADDRESS_END)) return 'email-address'
    const at = m.index + token.indexOf(bare)
    rest += text.slice(last, at) + ' '.repeat(bare.length)
    last = at + bare.length
  }
  rest += text.slice(last)
  if (tagsIn(rest).some((name) => !isOneOf(people, name))) return 'mention'
  if (PHONE.test(text)) return 'phone-number'
  if (authorInsider) {
    if (cfg.supportAddress && asciiLower(text).includes(asciiLower(cfg.supportAddress))) return 'support-to-insider'
    if (SUPPORT_PHRASES.some((p) => p.test(text))) return 'support-to-insider'
  }
  return null
}

// Whether a path names a page under a pages folder: each segment is a folder or file of that
// name, or a [param] folder or file standing for any one segment.
function pageAt(dir, parts) {
  let names
  try {
    names = readdirSync(dir)
  } catch {
    return false
  }
  if (!parts.length) return names.includes('index.vue')
  const [head, ...rest] = parts
  return names.some((n) => {
    const base = n.replace(/\.vue$/, '')
    if (base !== head && !/^\[.+\]$/.test(base)) return false
    if (n.endsWith('.vue')) return !rest.length
    return pageAt(join(dir, n), rest)
  })
}

// Whether a link on the member site or ModTools names a page that exists in the code tree.
function pageExists(url, cfg) {
  if (!cfg.codeDir) return false
  let u
  try {
    u = new URL(url)
  } catch {
    return false
  }
  const host = u.hostname.toLowerCase()
  const root = host.endsWith('modtools.org') ? 'iznik-nuxt3/modtools/pages' : host.endsWith('ilovefreegle.org') ? 'iznik-nuxt3/pages' : null
  return root ? pageAt(join(cfg.codeDir, root), u.pathname.split('/').filter(Boolean)) : false
}

/** Notes for the reviewer. None of these stops a draft. */
export function softWarnings(text, { seen = new Set(), cfg }) {
  const warnings = []
  const links = new Set()
  for (const m of text.matchAll(URL_RE)) links.add(trimUrl(m[0]))
  for (const link of links) {
    if (!seen.has(link) && !pageExists(link, cfg)) warnings.push(`Check this link: ${link}`)
  }
  if (PROMISES.some((p) => p.test(text))) warnings.push('Promises something')
  if (FILE_NAME.test(text)) warnings.push('Names a file')
  // A member's or a post's number, that is: the number in a link is the forum's own.
  if (LONG_NUMBER.test(text.replace(URL_RE, ' '))) warnings.push('Contains a long number')
  const lower = text.toLowerCase()
  for (const phrase of STOCK) if (lower.includes(phrase.toLowerCase())) warnings.push(`Stock phrase: ${phrase}`)
  return warnings
}

/**
 * Check the question a fault card carries. It goes to the AI Support Helper and is never posted, but it
 * was written from forum text, so it keeps to the same rules: no links but ours, no addresses, no markup.
 * It tags nobody.
 */
export function checkFault({ text, cfg }) {
  const clean = normalise(text)
  const drop = hardFailure(clean, { cfg })
  return drop ? { ok: false, drop, text: clean } : { ok: true, text: clean }
}

/**
 * The reply with the writer it answers tagged at the start, unless it tags them already. A tag is what tells
 * somebody that they have been answered. `people` are those who may be tagged. An underscore the model has
 * escaped in a tag, as markdown allows, is put back.
 */
export function tagWriter(reply, writer, people) {
  const text = reply.replace(/@[A-Za-z0-9_.\\-]+/g, (tag) => tag.replaceAll('\\_', '_'))
  if (!writer || !isOneOf(people, writer) || isOneOf(tagsIn(text), writer)) return text
  return `@${writer} ${text}`
}

/**
 * Check one draft. `drop` names the hard check that failed; `text` is the normalised
 * draft either way, and `warnings` are the soft notes for the reviewer. `people` are the forum
 * names it may tag.
 */
export function checkDraft({ text, post, authorInsider = false, people = [], seen = new Set(), cfg }) {
  const clean = normalise(text)
  if (!quoteFor(post)) return { ok: false, drop: 'nothing-to-quote', text: clean, warnings: [] }
  const drop = hardFailure(clean, { authorInsider, people, cfg })
  if (drop) return { ok: false, drop, text: clean, warnings: [] }
  return { ok: true, text: clean, warnings: softWarnings(clean, { seen, cfg }) }
}
