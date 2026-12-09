// What a draft reply must satisfy before a person is shown it.
//
// Hard checks drop the draft. They mirror CheckReplyText in iznik-server-go/forumreply:
// both read test/fixtures/reply_texts.json, so a draft that passes here passes there. The
// only difference is the length limit, which is tighter here (a person may add a little
// before sending). Soft checks produce warnings the reviewer sees beside the draft.

import { readdirSync } from 'node:fs'
import { join } from 'node:path'
import { safeQuote } from './text.mjs'

export const MAX_REPLY_CHARS = 1500

// The house reading limits for text a volunteer reads on a phone (.claude/pr-complexity.mjs).
export const MAX_GRADE = 11
export const MAX_SENTENCE_WORDS = 30

const BBCODE = /\[\/?(quote|details|poll|wrap|spoiler|code|date|img|url|email|b|i|u|s|size|color|center|right|left|list|table|tr|td)\b[^\]]*\]/i
const SCHEME = /\b(javascript|data|vbscript|file|mailto):/i
const URL_RE = /\b[a-z][a-z0-9+.-]*:\/\/[^\s<>[\]"']+/gi
const WWW_RE = /\bwww\.[^\s<>[\]"']+/gi
const MD_TARGET = /\]\(\s*([^)\s]*)/g
const EMAIL = /[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g
const MENTION = /(^|[^A-Za-z0-9._%+-])@[A-Za-z0-9_]/
const PHONE = /(?:\+44[\s-]?|\b0)\d(?:[\s-]?\d){8,10}\b/
const SUPPORT_PHRASE = [/\b(e-?mail|contact|write to|get in touch with|ask)\s+(the\s+)?support\b/i, /\bsupport\s+(mailbox|team)\b/i]
const OWN_DOMAIN = 'ilovefreegle.org'

const PROMISES = [/\bI['’]?ll let you know\b/i, /\bwill be fixed\b/i, /\bget back to you\b/i, /\bI['’]?ll (come|get) back\b/i, /\bwe['’]?ll (fix|look into|get back)\b/i]
const STOCK = ['I hope this helps', 'I understand your frustration', 'rest assured', 'please be advised', 'thanks for your patience']

/** Dashes used as punctuation become commas; trailing spaces and runs of blank lines go. */
export function normalise(text) {
  return String(text ?? '')
    .replace(/\s*[–—]\s*/g, ', ')
    .replace(/[ \t]+$/gm, '')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

/** Reading grade and longest sentence, by the same measures as the house prose check. */
export function readability(text) {
  const prose = text.replace(/<[^>]+>/g, ' ').replace(/\[([^\]]*)\]\([^)]*\)/g, '$1').replace(/https?:\/\/\S+/g, ' ')
  const sentences = prose.split(/(?<=[.!?:])\s+|\n+/).map((s) => s.trim()).filter((s) => /[a-z]/i.test(s))
  const words = prose.match(/[A-Za-z][A-Za-z'-]*/g) ?? []
  if (!words.length || !sentences.length) return { grade: 0, longest: 0 }
  const syll = (w) => {
    const g = (w.toLowerCase().match(/[aeiouy]+/g) ?? []).length
    return Math.max(1, w.length > 3 && /[^l]e$/i.test(w) ? g - 1 : g)
  }
  const grade = 0.39 * (words.length / sentences.length) + 11.8 * (words.reduce((n, w) => n + syll(w), 0) / words.length) - 15.59
  const longest = Math.max(...sentences.map((s) => (s.match(/\S+/g) ?? []).length))
  return { grade, longest }
}

/** What a reply quotes of the post it answers. Empty when the post has nothing to quote. */
export function quoteFor(post) {
  return safeQuote(post?.text ?? '')
}

/** A link a reply may carry: http or https, no user name, a listed host, GitHub only under /Freegle/. */
export function allowedUrl(raw, linkHosts) {
  let u
  try {
    u = new URL(raw)
  } catch {
    return false
  }
  if (u.protocol !== 'https:' && u.protocol !== 'http:') return false
  if (u.username || u.password) return false
  // A port names a different service on the same machine, which nobody has vouched for.
  if (u.port) return false
  const host = u.hostname.toLowerCase()
  if (!linkHosts.map((h) => h.toLowerCase().replace(/:\d+$/, '')).includes(host)) return false
  return host !== 'github.com' || u.pathname.startsWith('/Freegle/')
}

const trimUrl = (s) => s.replace(/[.,;:!?)]+$/, '')

/** The first hard failure in the (already normalised) text, or null. */
export function hardFailure(text, { authorInsider = false, cfg }) {
  const length = [...text].length
  if (length < 1) return 'empty'
  if (length > MAX_REPLY_CHARS) return 'too-long'
  if (/<[A-Za-z/!]/.test(text)) return 'html'
  if (BBCODE.test(text)) return 'bbcode'
  if (text.includes('![')) return 'image'
  for (const m of text.matchAll(MD_TARGET)) {
    if (!/^https?:\/\//i.test(m[1]) || !allowedUrl(trimUrl(m[1]), cfg.linkHosts)) return 'link-not-allowed'
  }
  if (SCHEME.test(text)) return 'bad-scheme'
  for (const m of text.matchAll(URL_RE)) if (!allowedUrl(trimUrl(m[0]), cfg.linkHosts)) return 'link-not-allowed'
  for (const m of text.matchAll(WWW_RE)) if (!allowedUrl(`https://${trimUrl(m[0])}`, cfg.linkHosts)) return 'link-not-allowed'
  for (const m of text.matchAll(EMAIL)) {
    const domain = m[0].slice(m[0].lastIndexOf('@') + 1).toLowerCase()
    if (domain !== OWN_DOMAIN) return 'email-address'
  }
  if (MENTION.test(text)) return 'mention'
  if (PHONE.test(text)) return 'phone-number'
  if (authorInsider) {
    if (cfg.supportAddress && text.toLowerCase().includes(cfg.supportAddress.toLowerCase())) return 'support-to-insider'
    if (SUPPORT_PHRASE.some((p) => p.test(text))) return 'support-to-insider'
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
  const { grade, longest } = readability(text)
  if (grade > MAX_GRADE || longest > MAX_SENTENCE_WORDS) warnings.push('Long or hard to read')
  if (PROMISES.some((p) => p.test(text))) warnings.push('Promises something')
  const lower = text.toLowerCase()
  for (const phrase of STOCK) if (lower.includes(phrase.toLowerCase())) warnings.push(`Stock phrase: ${phrase}`)
  return warnings
}

/**
 * Check one draft. `drop` names the hard check that failed; `text` is the normalised
 * draft either way, and `warnings` are the soft notes for the reviewer.
 */
export function checkDraft({ text, post, authorInsider = false, seen = new Set(), cfg }) {
  const clean = normalise(text)
  if (!quoteFor(post)) return { ok: false, drop: 'nothing-to-quote', text: clean, warnings: [] }
  const drop = hardFailure(clean, { authorInsider, cfg })
  if (drop) return { ok: false, drop, text: clean, warnings: [] }
  return { ok: true, text: clean, warnings: softWarnings(clean, { seen, cfg }) }
}
