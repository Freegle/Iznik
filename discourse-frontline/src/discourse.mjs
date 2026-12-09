// The only place that talks to the forum, and it only reads: nothing here posts.
//
// Every read fails loudly. A failed fetch that came back as "no new posts" would look
// exactly like a quiet day, and the service would sit there doing nothing while
// reports went unread. So an error here stops the lap and the cursor does not move.

import { cookedToText, hasImage, quotedPosts } from './text.mjs'

export class DiscourseError extends Error {
  constructor(message, status) {
    super(message)
    this.status = status
  }
}

/** A post in the shape the rest of the service uses. */
export function normalisePost(p) {
  return {
    postId: p.id,
    topicId: p.topic_id,
    postNumber: p.post_number,
    replyTo: p.reply_to_post_number ?? null,
    author: p.username,
    createdAt: p.created_at,
    version: p.version ?? 1,
    userId: p.user_id ?? null,
    forumStaff: Boolean(p.staff || p.admin || p.moderator),
    postType: p.post_type ?? 1,
    topicTitle: p.topic_title ?? p.topic?.title ?? null,
    categoryId: p.category_id ?? null,
    archetype: p.archetype ?? null,
    text: cookedToText(p.cooked ?? ''),
    hasImage: hasImage(p.cooked ?? ''),
    quotes: quotedPosts(p.cooked ?? ''),
  }
}

export function createDiscourse(cfg, { fetchFn = fetch, sleep = (ms) => new Promise((r) => setTimeout(r, ms)) } = {}) {
  function headers() {
    const h = { Accept: 'application/json' }
    if (cfg.discourseKey) h[cfg.discourseKeyHeader] = cfg.discourseKey
    if (cfg.discourseUser) h['Api-Username'] = cfg.discourseUser
    return h
  }

  async function request(path, init = {}) {
    let wait = 2000
    for (let attempt = 0; ; attempt++) {
      let resp
      try {
        // A connection that hangs must not hang the lap with it.
        resp = await fetchFn(`${cfg.discourseBase}${path}`, { ...init, headers: headers(), signal: AbortSignal.timeout(30000) })
      } catch (e) {
        throw new DiscourseError(`${path}: ${e.message}`, 0)
      }
      if (resp.status === 429 && attempt < 4) {
        const asked = Number(resp.headers.get('Retry-After'))
        await sleep(Math.min(Number.isFinite(asked) && asked > 0 ? asked * 1000 : wait, 60000))
        wait *= 2
        continue
      }
      if (!resp.ok) throw new DiscourseError(`${path}: HTTP ${resp.status}`, resp.status)
      return resp.json()
    }
  }

  return {
    /**
     * Posts newer than `afterId`, oldest first. The forum lists newest first, a page
     * at a time, so this walks back until it meets the cursor.
     */
    async postsAfter(afterId, maxPages = 100) {
      const out = []
      let before = null
      for (let page = 0; page < maxPages; page++) {
        const data = await request(`/posts.json${before ? `?before=${before}` : ''}`)
        const posts = data.latest_posts ?? []
        if (posts.length === 0) break
        for (const p of posts) if (p.id > afterId) out.push(normalisePost(p))
        const lowest = Math.min(...posts.map((p) => p.id))
        if (lowest <= afterId + 1) break
        before = lowest
        if (page === maxPages - 1) throw new DiscourseError(`more than ${maxPages} pages of unread posts: raise the page limit or move the cursor with backfill`, 0)
        await sleep(500)
      }
      return out.sort((a, b) => a.postId - b.postId)
    },

    async latestPostId() {
      const data = await request('/posts.json')
      return Math.max(0, ...(data.latest_posts ?? []).map((p) => p.id))
    },

    async post(postId) {
      return normalisePost(await request(`/posts/${postId}.json`))
    },

    /** The categories the forum lists, with whether each is restricted. A subcategory of a restricted category is restricted. */
    async categories() {
      const data = await request('/categories.json?include_subcategories=true')
      const out = []
      const walk = (c, parentRestricted) => {
        const restricted = Boolean(c.read_restricted) || parentRestricted
        out.push({ id: c.id, name: c.name, slug: c.slug, restricted })
        for (const sub of c.subcategory_list ?? []) walk(sub, restricted)
      }
      for (const c of data.category_list?.categories ?? []) walk(c, false)
      return out
    },

    /**
     * A topic with its first 20 posts and, when it is longer, its last 20, merged by
     * post number. null when the forum has no such topic or will not show it.
     */
    async topic(id) {
      if (!Number.isSafeInteger(id) || id <= 0) throw new DiscourseError('topic id must be a positive integer', 0)
      let first
      try {
        first = await request(`/t/${id}.json`)
      } catch (e) {
        if (e.status === 404 || e.status === 403 || e.status === 410) return null
        throw e
      }
      const byNumber = new Map()
      const take = (data) => {
        for (const p of data.post_stream?.posts ?? []) {
          byNumber.set(p.post_number, normalisePost({ ...p, topic_id: p.topic_id ?? id, topic_title: data.title, category_id: data.category_id, archetype: data.archetype }))
        }
      }
      take(first)
      const shown = first.post_stream?.posts?.length ?? 0
      const total = first.highest_post_number ?? shown
      if (total > shown) take(await request(`/t/${id}/last.json`))
      return {
        topicId: first.id ?? id,
        title: first.title ?? '',
        categoryId: first.category_id ?? null,
        archetype: first.archetype ?? null,
        closed: Boolean(first.closed),
        archived: Boolean(first.archived),
        highestPostNumber: total,
        posts: [...byNumber.values()].sort((a, b) => a.postNumber - b.postNumber),
      }
    },

    /** The forum's own search. Callers filter the results by the allowed categories. */
    async search(q) {
      const data = await request(`/search.json?q=${encodeURIComponent(String(q).slice(0, 200))}`)
      const topics = new Map((data.topics ?? []).map((t) => [t.id, t]))
      return (data.posts ?? []).map((p) => {
        const t = topics.get(p.topic_id) ?? {}
        return {
          topicId: p.topic_id,
          title: t.title ?? '',
          categoryId: t.category_id ?? null,
          archetype: t.archetype ?? null,
          postNumber: p.post_number,
          author: p.username,
          createdAt: p.created_at,
          blurb: p.blurb ?? '',
        }
      })
    },
  }
}
