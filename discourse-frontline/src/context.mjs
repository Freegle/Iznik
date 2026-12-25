// What the model is shown beside the post it is asked about: the thread so far, a few
// related posts from other topics, and a list of what has been going on this month.
//
// All of it comes from the service's own store of the last month of posts. Nothing is
// fetched here, so building the context costs no model tokens and no forum requests.

import { contentTerms, ftsQuery, getKv } from './db.mjs'
import { clip } from './text.mjs'

const DAY = 86400000
const THREAD_FIRST = 1
const THREAD_LAST = 14
const POST_CLIP = 1200
const RELATED = 5
const RECENT = 40

/** The category's name from the list the forum gave, or an empty string. */
export function categoryName(db, id) {
  const cats = getKv(db, 'categories', { allowed: [] }).allowed ?? []
  return cats.find((c) => c.id === id)?.name ?? ''
}

// What a post quotes that the model cannot already see in the thread it is shown.
const unseenQuotes = (quotes, topicId, shown) => (quotes ?? []).filter((q) => q.topic !== topicId || !shown.has(q.post))

export const topicUrl = (cfg, topicId, postNumber) => `${cfg.discourseBase}/t/${topicId}${postNumber ? `/${postNumber}` : ''}`

/**
 * Stored posts that share enough words with `text`, best first, one per topic. A weak
 * match shown to a model becomes a confident wrong answer, so a post has to share some
 * of the words and not merely rank first.
 * @param opts excludeTopic, sinceIso, limit, minShared
 */
export function searchStored(db, cfg, text, { excludeTopic = null, sinceIso, limit = RELATED, minShared = 3 } = {}) {
  const terms = contentTerms(text)
  const q = ftsQuery(text)
  if (!q) return []
  const stems = terms.map((t) => t.slice(0, Math.max(4, Math.ceil(t.length * 0.6))))
  const need = Math.min(minShared, terms.length)
  const rows = db.prepare(`
    SELECT p.* FROM post_fts JOIN post p ON p.id = post_fts.rowid
    WHERE post_fts MATCH ? AND p.topic_id IS NOT ? AND p.created_at >= ? AND p.disposition <> 'own'
    ORDER BY bm25(post_fts, 3.0, 1.0) LIMIT ?`).all(q, excludeTopic, sinceIso, limit * 6)
  const seenTopics = new Set()
  const out = []
  for (const r of rows) {
    if (seenTopics.has(r.topic_id)) continue
    const hay = `${r.topic_title ?? ''} ${r.text}`.toLowerCase()
    if (stems.filter((s) => hay.includes(s)).length < need) continue
    seenTopics.add(r.topic_id)
    out.push(r)
    if (out.length >= limit) break
  }
  return out
}

/**
 * @param {object} args
 * @param post    the post being looked at (the shape discourse.mjs returns)
 * @param insider whether its writer is on the support team or the Geeks
 * @param now     a Date or a time in milliseconds
 */
export function buildContext({ db, cfg, post, insider, now }) {
  const nowMs = new Date(now ?? Date.now()).getTime()
  const sinceIso = new Date(nowMs - cfg.retentionDays * DAY).toISOString()
  const writer = (post.author ?? '').toLowerCase()

  const known = (row) => {
    if (cfg.team.includes(row.author.toLowerCase()) || row.forum_staff) return true
    return row.user_id != null && getKv(db, `poster:${row.user_id}`, null)?.insider === true
  }
  const roleOf = (row) => {
    if (row.disposition === 'own' || (cfg.botUsername && row.author.toLowerCase() === cfg.botUsername)) return 'helper'
    if (row.post_id === post.postId || row.author.toLowerCase() === writer) return 'writer'
    return known(row) ? 'team' : 'other'
  }

  const rows = db.prepare('SELECT * FROM post WHERE topic_id = ? ORDER BY post_number').all(post.topicId)
  const shown = rows.length > THREAD_FIRST + THREAD_LAST ? [...rows.slice(0, THREAD_FIRST), ...rows.slice(-THREAD_LAST)] : rows
  const numbers = new Set(shown.map((r) => r.post_number))
  const thread = shown.map((r) => ({ postNumber: r.post_number, author: r.author, role: roleOf(r), createdAt: r.created_at, hasImage: Boolean(r.has_image), text: clip(r.text, POST_CLIP), quotes: unseenQuotes(JSON.parse(r.quoted), post.topicId, numbers) }))
  const helperReplies = rows.filter((r) => roleOf(r) === 'helper').length

  const related = searchStored(db, cfg, `${post.topicTitle ?? ''} ${post.text ?? ''}`, { excludeTopic: post.topicId, sinceIso })
    .map((r) => ({
      topicId: r.topic_id,
      title: r.topic_title ?? '',
      postNumber: r.post_number,
      author: r.author,
      createdAt: r.created_at,
      snippet: clip(r.text.replace(/\s+/g, ' '), 300),
      url: topicUrl(cfg, r.topic_id, r.post_number),
    }))

  const recent = db.prepare(`
    SELECT topic_id, MAX(created_at) AS last_at, COUNT(*) AS posts, topic_title, category_id
    FROM post WHERE created_at >= ? AND topic_id <> ?
    GROUP BY topic_id ORDER BY last_at DESC LIMIT ?`).all(sinceIso, post.topicId, RECENT)
    .map((r) => ({ topicId: r.topic_id, title: r.topic_title ?? '', category: categoryName(db, r.category_id), posts: r.posts, lastAt: r.last_at, url: topicUrl(cfg, r.topic_id) }))

  return {
    post: { ...post, quotes: unseenQuotes(post.quotes, post.topicId, numbers) },
    category: categoryName(db, post.categoryId),
    authorInsider: Boolean(insider),
    thread,
    helperReplies,
    related,
    recent,
    supportAddress: cfg.supportAddress,
    now: new Date(nowMs),
  }
}
