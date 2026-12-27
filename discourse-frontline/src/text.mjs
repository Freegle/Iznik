// Turning a Discourse post into the words its author wrote.
//
// Discourse gives each post as rendered HTML ("cooked"). Quotes of other people are
// inside it, and a report judged on somebody else's quoted words is judged wrong, so
// they come out first.

const ENTITIES = { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: ' ', hellip: '...', rsquo: "'", lsquo: "'", ldquo: '"', rdquo: '"', ndash: '-', mdash: '-', pound: '£' }

export function decodeEntities(s) {
  return s
    .replace(/&#x([0-9a-f]+);/gi, (_, h) => String.fromCodePoint(Number.parseInt(h, 16)))
    .replace(/&#(\d+);/g, (_, d) => String.fromCodePoint(Number(d)))
    .replace(/&([a-z]+);/gi, (m, name) => ENTITIES[name.toLowerCase()] ?? m)
}

// Emoji, people's faces and the icon beside a link are images too, and say nothing.
const NOT_A_PICTURE = /\bclass="[^"]*\b(?:emoji|avatar|site-icon)\b/i

/**
 * The addresses of the pictures the writer put in a post. One in a quote or a link preview is somebody
 * else's. The forum offers each in several sizes, up to about 1400 pixels wide: the largest is given,
 * which is as much as the model can make use of. The original can be any size.
 */
export function picturesIn(cooked) {
  let s = cooked ?? ''
  for (const tag of ['aside', 'blockquote']) {
    const innermost = new RegExp(`<${tag}\\b[^>]*>(?:(?!<${tag}\\b)[\\s\\S])*?</${tag}>`, 'gi')
    for (let i = 0; i < 6 && innermost.test(s); i++) s = s.replace(innermost, ' ')
  }
  const out = []
  for (const [img] of s.matchAll(/<img\b[^>]*>/gi)) {
    if (NOT_A_PICTURE.test(img)) continue
    const attr = (name) => decodeEntities(new RegExp(`\\s${name}="([^"]*)"`, 'i').exec(img)?.[1] ?? '')
    let url = attr('src')
    let most = 1
    for (const [, sized, times] of attr('srcset').matchAll(/(\S+)\s+([\d.]+)x/g)) {
      if (Number(times) > most) [url, most] = [sized, Number(times)]
    }
    if (url && !out.includes(url)) out.push(url)
  }
  return out
}

export function hasImage(cooked) {
  return picturesIn(cooked).length > 0
}

// A phone number as people in the UK write one. checks.mjs refuses one in a reply.
export const PHONE = /(?:\+44[\t\n\f\r ()-]*|\b0)\d(?:[\t\n\f\r ()-]*\d){8,10}\b/u
// For masking, a number has to look like one: 0 and at least two more digits together, so a date is left alone.
const PHONES = /(?:(?:\+|\b00)44[ ()-]*(?:0[ ()-]*)?\d|\b0[1-9]\d)(?:[ ()-]*\d){7,9}\b/g
// The last part of the domain is letters, so a package version such as vue@3.4.21 is left alone.
const EMAILS = /[\w.+%'-]+@((?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,})\b/g
// Role and community addresses. A member's own address, at users.ilovefreegle.org, is personal.
const OUR_DOMAINS = new Set(['ilovefreegle.org', 'groups.ilovefreegle.org'])

/**
 * The text with email addresses and phone numbers masked. Volunteers paste members' details into
 * posts, and nothing here needs them. Our role and community addresses are not personal and stay.
 */
export function maskContacts(s) {
  return String(s ?? '')
    .replace(EMAILS, (m, domain) => (OUR_DOMAINS.has(domain.toLowerCase()) ? m : '(email address)'))
    .replace(PHONES, '(phone number)')
}

const QUOTES_MAX = 4
const QUOTE_CLIP = 600

// Quotes are peeled from the inside out, each leaving a mark where it stood. One whose mark is inside
// another was quoted by the person being quoted, and is left out.
const mark = (i) => `\u0001${i}\u0001`
function outerQuotes(found) {
  const inner = new Set(found.flatMap((q) => [...q.text.matchAll(/\u0001(\d+)\u0001/g)].map((m) => Number(m[1]))))
  return found
    .filter((q, i) => !inner.has(i))
    .map((q) => ({ ...q, text: clip(q.clean(q.text.replace(/\u0001\d+\u0001/g, ' ')), QUOTE_CLIP) }))
    .map(({ clean, ...q }) => q)
    .filter((q) => q.text)
    .slice(0, QUOTES_MAX)
}

/**
 * What a post quotes, as `[{author, post, topic, text}]`. A plain quoted passage, such as an email
 * pasted in, has no author, post or topic.
 */
export function quotedParts(cooked) {
  let s = cooked ?? ''
  const found = []
  for (let i = 0; i < 6 && /<aside\b[^>]*\bquote\b/i.test(s); i++) {
    s = s.replace(/<aside\b[^>]*\bquote\b[^>]*>(?:(?!<aside\b)[\s\S])*?<\/aside>/gi, (m) => {
      const tag = /^<[^>]*>/.exec(m)[0]
      const attr = (name) => new RegExp(`data-${name}="([^"]*)"`, 'i').exec(tag)?.[1]
      const text = /<blockquote\b[^>]*>([\s\S]*)<\/blockquote>/i.exec(m)?.[1] ?? ''
      found.push({ author: attr('username') ? decodeEntities(attr('username')) : null, post: Number(attr('post')) || null, topic: Number(attr('topic')) || null, text, clean: cookedToText })
      return mark(found.length - 1)
    })
  }
  for (let i = 0; i < 6 && /<blockquote\b/i.test(s); i++) {
    s = s.replace(/<blockquote\b[^>]*>((?:(?!<blockquote\b)[\s\S])*?)<\/blockquote>/gi, (_, text) => {
      found.push({ author: null, post: null, topic: null, text, clean: cookedToText })
      return mark(found.length - 1)
    })
  }
  return outerQuotes(found)
}

/** The author's own words as plain text. Quotes, code fences and markup are gone. */
export function cookedToText(cooked) {
  let s = cooked ?? ''
  // Quotes can nest, so peel from the inside until none are left.
  for (let i = 0; i < 6 && /<aside\b[^>]*\bquote\b/i.test(s); i++) {
    s = s.replace(/<aside\b[^>]*\bquote\b[^>]*>(?:(?!<aside\b)[\s\S])*?<\/aside>/gi, ' ')
  }
  for (let i = 0; i < 6 && /<blockquote\b/i.test(s); i++) {
    s = s.replace(/<blockquote\b[^>]*>(?:(?!<blockquote\b)[\s\S])*?<\/blockquote>/gi, ' ')
  }
  s = s
    .replace(/<img\b[^>]*\bclass="[^"]*\bemoji\b[^>]*>/gi, '')
    .replace(/<a\b[^>]*href="([^"]+)"[^>]*>([\s\S]*?)<\/a>/gi, (_, href, label) => {
      const t = label.replace(/<[^>]+>/g, '').trim()
      if (/^mailto:/i.test(href)) return t || href.slice(7)
      return !t || t === href || href.startsWith('#') || href.startsWith('/u/') ? (t || href) : `${t} (${href})`
    })
    .replace(/<li\b[^>]*>/gi, '\n- ')
    .replace(/<br\s*\/?>(\n)?/gi, '\n')
    .replace(/<\/(p|div|h\d|ul|ol|pre|tr)>/gi, '\n')
    .replace(/<[^>]+>/g, '')
  return decodeEntities(s).replace(/[ \t]+/g, ' ').replace(/ ?\n ?/g, '\n').replace(/\n{3,}/g, '\n\n').trim()
}

// Raw markdown as plain text, once the quotes are out.
function rawToText(s) {
  const plain = s
    .replace(/!\[[^\]]*\]\([^)]*\)/g, '')
    .replace(/\[([^\]]+)\]\(mailto:[^)]*\)/gi, '$1')
    .replace(/\[([^\]]+)\]\((https?:[^)]+)\)/g, '$1 ($2)')
    // Real tags only. "a < b and c > d" and "<anonymous>" in a pasted error are theirs.
    .replace(/<\/?(?:p|br|div|span|b|i|u|em|strong|small|a|img|details|summary|kbd|sub|sup|hr)\b[^<>]{0,300}>/gi, '')
  return decodeEntities(plain).replace(/[ \t]+/g, ' ').replace(/\n{3,}/g, '\n\n').trim()
}

/**
 * The same three readings from a post's raw markdown, for an archive that kept the
 * raw text and not the rendered page.
 */
export function rawToParts(raw) {
  // Long enough for any real post. A cap keeps a pathological one from stalling a replay.
  let s = (raw ?? '').slice(0, 30000)
  const found = []
  for (let i = 0; i < 6 && /\[quote/i.test(s); i++) {
    s = s.replace(/\[quote([^\][]*)\]((?:(?!\[quote)[\s\S])*?)\[\/quote\]/gi, (_, attrs, text) => {
      const at = /^="?([^",]*)(?:.*?post:(\d+))?(?:.*?topic:(\d+))?/i.exec(attrs)
      found.push({ author: at?.[1]?.trim() || null, post: Number(at?.[2]) || null, topic: Number(at?.[3]) || null, text, clean: rawToText })
      return mark(found.length - 1)
    })
  }
  s = s.replace(/^>.*(?:\n>.*)*$/gm, (m) => {
    found.push({ author: null, post: null, topic: null, text: m.replace(/^> ?/gm, ''), clean: rawToText })
    return mark(found.length - 1)
  })
  const image = /!\[[^\]]*\]\((?:upload:|https?:)[^)]*\)|<img\b/i.test(s)
  return { text: rawToText(s.replace(/\u0001\d+\u0001/g, '')), hasImage: image, quotes: outerQuotes(found) }
}

export function wordCount(s) {
  return (s.match(/\S+/g) ?? []).length
}

/** Cut at a word, and say so. Nothing is shortened without the mark. */
export function clip(s, max) {
  if (s.length <= max) return s
  const cut = s.slice(0, max)
  const at = cut.lastIndexOf(' ')
  return `${cut.slice(0, at > max * 0.6 ? at : max).trimEnd()} [...]`
}

// A zero-width space: it breaks an @name so that nobody is notified, and shows as nothing.
const GAP = String.fromCharCode(0x200b)

/**
 * Somebody else's words, made safe to put inside a [quote] block in our own post.
 * A closing tag in their text would otherwise end the quote early and put the rest
 * in the service's voice, an @name would notify someone, and a link or an email
 * address would be published a second time under the service's name.
 */
export function safeQuote(s, max = 280) {
  return clip(s.replace(/\s+/g, ' ').trim(), max)
    .replace(/[\w.+-]+@[\w-]+\.[\w.-]+/g, '(email address)')
    .replace(/\b[a-z][a-z0-9+.-]*:\/\/\S+|\/\/[a-z0-9-]+\.\S+|\bwww\.\S+|\b[a-z0-9-]+(?:\.[a-z0-9-]+)*\.[a-z]{2,}\/\S*/gi, '(link)')
    // Square brackets carry every Discourse tag and every markdown link, and angle
    // brackets carry HTML. None of them is needed to read what somebody said.
    .replace(/\[/g, '(').replace(/\]/g, ')').replace(/[<>`]/g, '')
    .replace(/@(\w)/g, `@${GAP}$1`)
    .replace(/^[#>\-*\s]+/, '')
}
