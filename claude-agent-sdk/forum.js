'use strict'

/**
 * Reads the volunteer forum (Discourse) for the agent's two forum tools: a search, and one topic.
 *
 * Only what every volunteer can read is returned. Private messages, and topics in a category that the
 * forum restricts, are left out whatever the key could see, because the answer goes to whoever asked.
 *
 * Only Node built-ins, so CI's bare `node --test` can load it.
 */

const BASE = 'https://discourse.ilovefreegle.org'
const TIMEOUT_MS = 20000
// How long the list of categories is kept. They change a few times a year.
const KNOWN_MS = 10 * 60 * 1000
// The forum's page of posts is 20. A longer topic is read a page at a time, around the post asked for.
const POST_CHARS = 3000
const TOPIC_CHARS = 40000

class ForumError extends Error {}

/**
 * The sign-in for the forum, or null when there is none. SUPPORT_DISCOURSE_KEY is a key an admin made for one
 * account, which needs no name beside it. DISCOURSE_API_KEY is a person's own key, used in development.
 */
function forumHeaders(env = process.env) {
  if (env.SUPPORT_DISCOURSE_KEY) return { 'Api-Key': env.SUPPORT_DISCOURSE_KEY }
  if (env.DISCOURSE_API_KEY) return { 'User-Api-Key': env.DISCOURSE_API_KEY }
  return null
}

/** The topic, and the post if one is named, in a forum link or a bare number. null when it is neither. */
function parseTopic(ref) {
  const s = String(ref == null ? '' : ref).trim()
  if (/^\d{1,9}$/.test(s)) return { topic: Number(s), post: null }
  let u
  try {
    u = new URL(s)
  } catch (_) {
    return null
  }
  if (u.origin !== BASE) return null
  // /t/ID, /t/ID/POST, /t/slug/ID or /t/slug/ID/POST. A slug is never only digits.
  const m = u.pathname.match(/^\/t\/(?:[^/]*[^/\d][^/]*\/)?(\d{1,9})(?:\/(\d{1,9}))?\/?$/)
  return m ? { topic: Number(m[1]), post: m[2] ? Number(m[2]) : null } : null
}

const clip = (s, n) => (s.length > n ? `${s.slice(0, n)} [cut]` : s)

function createForum({ env = process.env, fetchFn = fetch, now = () => Date.now(), sleep = (ms) => new Promise((r) => setTimeout(r, ms)) } = {}) {
  let known = null // { at, open: Map(category id -> name), whispers }

  async function get(path) {
    const headers = forumHeaders(env)
    if (!headers) throw new ForumError('The forum is not set up here (SUPPORT_DISCOURSE_KEY)')
    for (let attempt = 0; ; attempt++) {
      // A redirect is refused, because the key would go with it.
      const res = await fetchFn(`${BASE}${path}`, { headers: { ...headers, Accept: 'application/json' }, redirect: 'error', signal: AbortSignal.timeout(TIMEOUT_MS) })
      // All our keys share one allowance. The forum says how long to wait, in the body.
      if (res.status === 429 && attempt < 2) {
        const body = await res.json().catch(() => null)
        const asked = Number(body && body.extras && body.extras.wait_seconds)
        await sleep(Math.min(asked > 0 ? asked : 5, 15) * 1000)
        continue
      }
      if (!res.ok) throw Object.assign(new ForumError(`The forum answered ${res.status}`), { status: res.status })
      return res.json()
    }
  }

  // The categories anybody may read, by id, and whether the key's account can see whispers, which are notes for
  // staff. A subcategory of a restricted category is restricted, and so is one whose parent is not listed.
  async function look() {
    if (known && now() - known.at < KNOWN_MS) return known
    const [site, me] = [await get('/site.json'), await get('/session/current.json')]
    const all = new Map((site.categories || []).map((c) => [c.id, c]))
    const closed = (c) => !c || Boolean(c.read_restricted) || (c.parent_category_id ? closed(all.get(c.parent_category_id)) : false)
    const open = new Map([...all.values()].filter((c) => !closed(c)).map((c) => [c.id, c.name]))
    if (!open.size) throw new ForumError('The forum gave no list of categories, so nothing can be shown from it')
    known = { at: now(), open, whispers: !me.current_user || me.current_user.whisperer !== false }
    return known
  }

  const readable = (t, open) => t.archetype === 'regular' && open.has(t.category_id)

  async function search(query, limit = 10) {
    const { open, whispers } = await look()
    const d = await get(`/search.json?q=${encodeURIComponent(query)}`)
    const topics = (d.topics || []).filter((t) => readable(t, open))
    const shown = new Map(topics.map((t) => [t.id, t]))
    return {
      topics: topics.slice(0, limit).map((t) => ({ id: t.id, title: t.title, category: open.get(t.category_id), url: `${BASE}/t/${t.id}` })),
      // A post whose topic is not in the answer cannot be checked, so it is left out. Nor does the answer say
      // which posts are whispers, so an account that can see them is given none.
      ...(whispers ? { note: 'Open a topic to read its posts.' } : {}),
      posts: (whispers ? [] : d.posts || []).filter((p) => shown.has(p.topic_id)).slice(0, limit).map((p) => ({
        topic_id: p.topic_id, post_number: p.post_number, username: p.username, created_at: p.created_at,
        blurb: String(p.blurb || '').slice(0, 200),
      })),
    }
  }

  /** One topic: its posts around `post`, or from the start and at the end when none is named. */
  async function topic(ref, post = null) {
    const named = parseTopic(ref)
    if (!named) throw new ForumError('Give a topic number, or a link to a topic on the forum')
    const near = post || named.post
    const { open } = await look()
    const page = async (where) => {
      try {
        return await get(`/t/${named.topic}${where}.json?include_raw=true`)
      } catch (e) {
        if ([403, 404, 410].includes(e.status)) return null
        throw e
      }
    }
    const none = () => new ForumError(`Topic ${named.topic} is not there, or not every volunteer can read it`)
    const first = await page(near ? `/${near}` : '')
    if (!first || !readable(first, open)) throw none()
    const pages = [first]
    const last = first.highest_post_number || 0
    if (!near && !(first.post_stream.posts || []).some((p) => p.post_number === last)) pages.push(await page('/last'))

    const byNumber = new Map()
    for (const p of pages.flatMap((d) => (d && d.post_stream && d.post_stream.posts) || [])) {
      // Whispers and notes such as "closed the topic" are not regular posts.
      if (p.post_type !== 1 || p.hidden || p.deleted_at || p.user_deleted) continue
      byNumber.set(p.post_number, {
        post_number: p.post_number, username: p.username, created_at: p.created_at,
        reply_to: p.reply_to_post_number || null, text: clip(String(p.raw || ''), POST_CHARS),
      })
    }
    // Nearest the post asked for first, so that a cut takes the furthest away.
    const order = [...byNumber.values()].sort((a, b) => (near ? Math.abs(a.post_number - near) - Math.abs(b.post_number - near) : a.post_number - b.post_number))
    const posts = []
    let used = 0
    for (const p of order) {
      if (posts.length && used + p.text.length > TOPIC_CHARS) break
      used += p.text.length
      posts.push(p)
    }
    posts.sort((a, b) => a.post_number - b.post_number)
    return {
      id: named.topic, title: first.title, category: open.get(first.category_id), url: `${BASE}/t/${named.topic}`,
      closed: Boolean(first.closed || first.archived), highest_post_number: last,
      // Said plainly, so that nobody takes part of a topic for all of it.
      shown:
        (posts.length ? `posts ${posts.map((p) => p.post_number).join(', ')}` : 'no posts') +
        (near && !byNumber.has(near) ? `. Post ${near} is not here to be read` : ''),
      posts,
    }
  }

  return { search, topic }
}

module.exports = { createForum, forumHeaders, parseTopic, ForumError }
