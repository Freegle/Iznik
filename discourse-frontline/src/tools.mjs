// The lookups the model may make: the forum, the wiki and the guides. All read-only.
//
// Each tool returns text, never throws, and never returns a post from a category
// outside the allowed list, whether it came from the local store or the live forum.
// Every link a tool prints is added to `seen`, so the checks can tell a link the
// service built from one that only appeared in somebody's words.

import { searchKb } from './kb/index.mjs'
import { categoryName, searchStored, topicUrl } from './context.mjs'
import { clip } from './text.mjs'

export const MAX_OUTPUT = 12000
const MAX_QUERY = 200
const DAY = 86400000

const cap = (s) => (s.length > MAX_OUTPUT ? `${s.slice(0, MAX_OUTPUT - 20)}\n[output cut short]` : s)
const flat = (s) => String(s ?? '').replace(/\s+/g, ' ').trim()

function validQuery(args) {
  const q = typeof args?.query === 'string' ? args.query.trim() : ''
  return q.length >= 1 && q.length <= MAX_QUERY ? q : null
}

/**
 * @param {object} deps
 * @param allowed a Set of category ids that anybody may read
 * @param seen    a Set the tools add every link they print to
 * @param live    false (replay, eval) makes the forum tools answer from the local store only
 * @returns {{name: string, description: string, params: object, handler: (args: object) => Promise<string>}[]}
 */
export function buildTools({ db, cfg, discourse, allowed, seen, live = true, now = () => new Date() }) {
  const show = (url) => {
    seen.add(url)
    return url
  }

  async function forumSearch(args) {
    const q = validQuery(args)
    if (!q) return `Give a search of 1 to ${MAX_QUERY} characters.`
    const sinceIso = new Date(now().getTime() - cfg.retentionDays * DAY).toISOString()
    const hits = []
    const have = new Set()
    const add = (h) => {
      const key = `${h.topicId}/${h.postNumber}`
      if (have.has(key) || hits.length >= 8) return
      have.add(key)
      hits.push(h)
    }
    for (const r of searchStored(db, cfg, q, { sinceIso, limit: 8, minShared: 1 })) {
      if (!allowed.has(r.category_id)) continue
      add({ topicId: r.topic_id, postNumber: r.post_number, title: r.topic_title ?? '', date: r.created_at, author: r.author, snippet: r.text })
    }
    if (live) {
      let found = []
      try {
        found = await discourse.search(q)
      } catch {
        // The stored month still answers.
      }
      for (const f of found) {
        if (!allowed.has(f.categoryId) || f.archetype !== 'regular') continue
        add({ topicId: f.topicId, postNumber: f.postNumber, title: f.title, date: f.createdAt, author: f.author, snippet: f.blurb })
      }
    }
    if (!hits.length) return 'No posts found.'
    return cap(JSON.stringify(hits.map((h) => ({ title: clip(flat(h.title), 160), date: h.date, author: h.author, snippet: clip(flat(h.snippet), 300), url: show(topicUrl(cfg, h.topicId, h.postNumber)) })), null, 1))
  }

  async function forumTopic(args) {
    const id = Number(args?.topic_id)
    if (!Number.isSafeInteger(id) || id <= 0) return 'Give the number of a topic.'
    const refused = 'That topic is not available.'
    let title = ''
    let categoryId = null
    let posts
    const stored = db.prepare('SELECT * FROM post WHERE topic_id = ? ORDER BY post_number').all(id)
    if (stored.length) {
      if (!allowed.has(stored[0].category_id)) return refused
      title = stored[0].topic_title ?? ''
      categoryId = stored[0].category_id
      posts = stored.map((r) => ({ postNumber: r.post_number, author: r.author, date: r.created_at, text: r.text }))
    } else if (live) {
      const t = await discourse.topic(id)
      if (!t || !allowed.has(t.categoryId) || t.archetype !== 'regular') return refused
      title = t.title
      categoryId = t.categoryId
      posts = t.posts.map((p) => ({ postNumber: p.postNumber, author: p.author, date: p.createdAt, text: p.text }))
    } else {
      return refused
    }
    const total = posts.length
    const shown = total > 20 ? [...posts.slice(0, 10), ...posts.slice(-10)] : posts
    // Up to 1500 characters a post, less when there are many, so that the latest posts are never cut off the end.
    const each = Math.max(300, Math.min(1500, Math.floor(10000 / shown.length)))
    return cap(JSON.stringify({
      title: clip(flat(title), 160),
      category: categoryName(db, categoryId),
      url: show(topicUrl(cfg, id)),
      posts: total,
      shown: shown.map((p) => ({ number: p.postNumber, author: p.author, date: p.date, text: clip(p.text, each) })),
    }))
  }

  async function kbSearch(args) {
    const q = validQuery(args)
    if (!q) return `Give a search of 1 to ${MAX_QUERY} characters.`
    const rows = searchKb(db, q, { limit: 5, minShared: 1 })
    if (!rows.length) return 'Nothing found in the wiki or the guides.'
    return cap(JSON.stringify(rows.map((r) => ({ title: r.title, heading: r.heading, url: show(r.url), text: clip(r.body, 1800) })), null, 1))
  }

  // A failed lookup is a short message for the model, never an exception for the run.
  const safe = (fn) => async (args) => {
    try {
      return await fn(args)
    } catch {
      return 'That lookup failed.'
    }
  }

  return [
    {
      name: 'forum_search',
      description: 'Search the volunteer forum for posts about a subject. Returns up to 8 posts from the last month and the forum, each with a title, date, author, a short extract and a link.',
      params: { query: { type: 'string', describe: 'What to look for, in a few plain words.' } },
      handler: safe(forumSearch),
    },
    {
      name: 'forum_topic',
      description: 'Read one forum topic: its first and latest posts. Use the topic number from a link such as .../t/123/4.',
      params: { topic_id: { type: 'number', describe: 'The number of the topic.' } },
      handler: safe(forumTopic),
    },
    {
      name: 'kb_search',
      description: 'Search the volunteer wiki and the user guides. Returns up to 5 sections with a title, heading, link and text.',
      params: { query: { type: 'string', describe: 'What to look for, in a few plain words.' } },
      handler: safe(kbSearch),
    },
  ]
}
