// One lap: read what is new on the forum, then look at the threads that have gone quiet.
//
// Reading costs nothing: each new post is kept or set aside by rule, and the cursor moves
// past it in the same transaction. Looking costs a model call, so it waits until a thread
// has settled, looks at its newest post once with the whole thread in view, and stays
// within a daily budget. A reply is checked by a second run that tries to prove it wrong, then
// kept in the store and deposited with Freegle for a person to read. Nothing here posts to the forum.

import { getKv, setKv, tx, prune as pruneStore } from './db.mjs'
import { FORUM_ACCOUNTS, prefilter } from './prefilter.mjs'
import { buildContext } from './context.mjs'
import { countPictures, fetchPictures, pickPictures } from './pictures.mjs'
import { buildTools } from './tools.mjs'
import { SYSTEM, OUTPUT_SCHEMA, buildUserMessage, checkForm } from './llm/prompt.mjs'
import { CHECK_SYSTEM, CHECK_SCHEMA, buildCheckMessage, buildRewriteMessage, checkNote, readCheck } from './llm/factcheck.mjs'
import { allowedUrl, checkDraft, checkFault, quoteFor, tagWriter } from './checks.mjs'
import { ModelFailed, ModelUnavailable } from './llm/agent.mjs'
import { clip } from './text.mjs'
import { statSync } from 'node:fs'
import { join } from 'node:path'

const MINUTE = 60000
const HOUR = 3600000
const DAY = 24 * HOUR
const MAX_ATTEMPTS = 3
// How many times a reply may be written for one look at a thread: the first, and two more if the fact check
// finds something. Each go is two runs of the model, and a reply not right by then is not worth more.
const MAX_VERSIONS = 3
// What the API keeps of the notes on a suggestion.
const NOTES_LIMIT = 2000
// How many forum names the API takes with a suggestion.
const MOST_PEOPLE = 100
// An answer the API will never change its mind about: a client error other than "too slow" and "too many".
const isPermanent = (status) => status >= 400 && status < 500 && status !== 408 && status !== 429
const KIND = { answer: 'Answer', question: 'Question', escalate: 'Escalate' }
// A suggestion is a reply to post or a fault for the support volunteers to look into. A thread may have
// one of each open, and neither ends or replaces the other.
const REPLY = 0
const FAULT = 1
const ONLY = ['reply', 'fault']

const POST_COLUMNS = 'post_id, topic_id, post_number, reply_to, author, user_id, forum_staff, created_at, version, topic_title, text, quoted, has_image, category_id, disposition'

/**
 * Keep a post, with its search row. A post already kept is brought up to date (its words, version,
 * title and category) and keeps its disposition and its attempts; its search row is made again
 * only when the words or the title changed. true when the post was new.
 */
export function storePost(db, post, disposition) {
  const text = clip(post.text ?? '', 20000)
  const title = post.topicTitle ?? null
  const quoted = JSON.stringify(post.quotes ?? [])
  const existing = db.prepare('SELECT id, text, topic_title FROM post WHERE post_id = ?').get(post.postId)
  if (!existing) {
    const r = db.prepare(`INSERT INTO post (${POST_COLUMNS}) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`).run(
      post.postId, post.topicId, post.postNumber, post.replyTo ?? null, post.author, post.userId ?? null, post.forumStaff ? 1 : 0,
      post.createdAt, post.version ?? 1, title, text, quoted, post.hasImage ? 1 : 0, post.categoryId ?? null, disposition
    )
    db.prepare('INSERT INTO post_fts (rowid, title, body) VALUES (?, ?, ?)').run(r.lastInsertRowid, title ?? '', text)
    return true
  }
  db.prepare('UPDATE post SET version = ?, topic_title = ?, text = ?, quoted = ?, has_image = ?, category_id = ?, forum_staff = ? WHERE id = ?').run(
    post.version ?? 1, title, text, quoted, post.hasImage ? 1 : 0, post.categoryId ?? null, post.forumStaff ? 1 : 0, existing.id
  )
  if (existing.text !== text || existing.topic_title !== title) {
    db.prepare('DELETE FROM post_fts WHERE rowid = ?').run(existing.id)
    db.prepare('INSERT INTO post_fts (rowid, title, body) VALUES (?, ?, ?)').run(existing.id, title ?? '', text)
  }
  return false
}

/** Forget posts, with their search rows. `where` is the SQL after WHERE, over the post table. */
function deletePosts(db, where, ...args) {
  db.prepare(`DELETE FROM post_fts WHERE rowid IN (SELECT id FROM post WHERE ${where})`).run(...args)
  db.prepare(`DELETE FROM post WHERE ${where}`).run(...args)
}

/**
 * Move the cursor back to `postId` so that the posts after it are read again as if new. The
 * stored copies of those posts are forgotten first: a post that is already stored keeps what was
 * made of it, so without this a post kept as background would never be looked at.
 */
export function rewind(db, postId) {
  tx(db, () => {
    deletePosts(db, 'post_id > ?', postId)
    setKv(db, 'cursor', postId)
  })
}

/**
 * The page in the public repository for a file in the exported code tree, or '' when the
 * name is not a file there. The name comes from the model, so it is checked, not trusted.
 */
export function codeFileUrl(cfg, name) {
  const rel = String(name ?? '').trim().replace(/^\.?\/+/, '').replace(/:\d+(-\d+)?$/, '')
  if (!rel || rel.split('/').some((seg) => seg === '..' || seg.startsWith('.'))) return ''
  try {
    if (!statSync(join(cfg.codeDir, rel)).isFile()) return ''
  } catch {
    return ''
  }
  return `${cfg.codeUrlBase}/${rel.split('/').map(encodeURIComponent).join('/')}`
}

/** A stored row as the post shape the rest of the service uses. */
export function rowToPost(r) {
  return {
    postId: r.post_id,
    topicId: r.topic_id,
    postNumber: r.post_number,
    replyTo: r.reply_to,
    author: r.author,
    userId: r.user_id,
    forumStaff: Boolean(r.forum_staff),
    createdAt: r.created_at,
    version: r.version,
    topicTitle: r.topic_title,
    text: r.text,
    quotes: JSON.parse(r.quoted),
    hasImage: Boolean(r.has_image),
    categoryId: r.category_id,
  }
}

/**
 * The categories anybody may read: those the forum does not restrict, less the ones named
 * in the settings. Kept in the store for a day. Posts already stored from a category that
 * is no longer on the list are deleted.
 */
export async function refreshCategories({ db, cfg, discourse, now = () => new Date(), force = false, log = () => {} }) {
  const stored = getKv(db, 'categories', null)
  if (!force && stored && now().getTime() - Date.parse(stored.at) < DAY) return stored
  let fetched
  try {
    fetched = await discourse.categories()
  } catch (e) {
    if (!stored) throw new Error(`the forum's category list could not be read: ${e.message}`)
    log({ event: 'categories-stale', error: e.message })
    return stored
  }
  const allowed = fetched.filter((c) => !c.restricted && !cfg.skipCategories.includes(c.id)).map((c) => ({ id: c.id, name: c.name }))
  if (!allowed.length) {
    if (!stored) throw new Error('the forum listed no readable categories')
    log({ event: 'categories-empty' })
    return stored
  }
  const fresh = { at: now().toISOString(), allowed }
  tx(db, () => {
    setKv(db, 'categories', fresh)
    const marks = allowed.map(() => '?').join(',')
    const ids = allowed.map((c) => c.id)
    db.prepare(`DELETE FROM post_fts WHERE rowid IN (SELECT id FROM post WHERE category_id IS NULL OR category_id NOT IN (${marks}))`).run(...ids)
    db.prepare(`DELETE FROM post WHERE category_id IS NULL OR category_id NOT IN (${marks})`).run(...ids)
  })
  return fresh
}

/**
 * @param {object} deps
 * @param sink   the API client (src/sink.mjs); unconfigured, suggestions stay in the store
 * @param model  `{draft({system, user, schema, tools, codeDir})}` (src/llm/agent.mjs)
 * @param now    a function returning a Date, so a replay can run on its own clock
 * @param live   false (replay, eval) keeps the forum tools to the local store
 * @param only   when given, a post it answers false for is kept as context and never looked at;
 *               a replay uses it to split a long archive across several processes
 */
export function createPipeline({ db, cfg, discourse, sink, model, now = () => new Date(), log = () => {}, live = true, only = null }) {
  const iso = (ms) => new Date(ms).toISOString()
  const startOfToday = () => `${now().toISOString().slice(0, 10)}T00:00:00.000Z`
  const botName = cfg.botUsername

  const tokensOn = (postId) => db.prepare('SELECT COALESCE(SUM(input_tokens + cache_read + cache_write + output_tokens), 0) AS n FROM usage WHERE post_id = ?').get(postId).n
  const tokensToday = () => db.prepare('SELECT COALESCE(SUM(input_tokens + cache_read + cache_write + output_tokens), 0) AS n FROM usage WHERE at >= ?').get(startOfToday()).n
  // Looks that made something. One look can make a reply and a fault, and counts once.
  const draftsToday = (topicId) => (topicId == null
    ? db.prepare('SELECT COUNT(DISTINCT post_id) AS n FROM suggestion WHERE created_at >= ?').get(startOfToday()).n
    : db.prepare('SELECT COUNT(DISTINCT post_id) AS n FROM suggestion WHERE created_at >= ? AND topic_id = ?').get(startOfToday(), topicId).n)

  /** Delete what is older than the retention window, and the cached poster answers with it. */
  function prune() {
    const cutoff = iso(now().getTime() - cfg.retentionDays * DAY)
    const counts = pruneStore(db, cutoff)
    for (const { k, v } of db.prepare("SELECT k, v FROM kv WHERE k LIKE 'poster:%'").all()) {
      if (JSON.parse(v).at < cutoff) db.prepare('DELETE FROM kv WHERE k = ?').run(k)
    }
    setKv(db, 'pruned', { at: now().toISOString() })
    return counts
  }

  /**
   * End what is open for a topic, or only its reply or its fault when `only` is given: take it back
   * from Freegle and mark it here. A suggestion that Freegle holds, when Freegle cannot be reached, goes to `closing` with the
   * reason, and each lap tries again until the API has been told.
   */
  async function closeOpen(topicId, reason, only = null) {
    const open = db.prepare("SELECT id, state FROM suggestion WHERE topic_id = ? AND fault IN (?, ?) AND state IN ('held', 'deposited')").all(topicId, only ?? REPLY, only ?? FAULT)
    if (!open.length) return 0
    let withdrawn = false
    if (open.some((s) => s.state === 'deposited') && sink?.configured) {
      try {
        await sink.withdraw(topicId, reason, ONLY[only])
        withdrawn = true
      } catch (e) {
        log({ event: 'withdraw-failed', topicId, error: e.message })
      }
    }
    for (const s of open) {
      if (s.state === 'held' || withdrawn) db.prepare("UPDATE suggestion SET state = 'withdrawn' WHERE id = ?").run(s.id)
      else db.prepare("UPDATE suggestion SET state = 'closing', reason = ? WHERE id = ?").run(clip(reason, 500), s.id)
    }
    return open.length
  }

  /** Tell Freegle about the suggestions that are waiting to be taken back. */
  async function retryClosing() {
    if (!sink?.configured) return
    for (const { topic_id: topicId, fault, reason } of db.prepare("SELECT topic_id, fault, MAX(reason) AS reason FROM suggestion WHERE state = 'closing' GROUP BY topic_id, fault ORDER BY topic_id, fault").all()) {
      try {
        await sink.withdraw(topicId, reason ?? 'The conversation moved on', ONLY[fault])
        db.prepare("UPDATE suggestion SET state = 'withdrawn' WHERE topic_id = ? AND fault = ? AND state = 'closing'").run(topicId, fault)
      } catch (e) {
        log({ event: 'withdraw-failed', topicId, error: e.message })
        if (!isPermanent(e.status)) break
        db.prepare("UPDATE suggestion SET state = 'refused', reason = ? WHERE topic_id = ? AND fault = ? AND state = 'closing'").run(clip(e.message, 500), topicId, fault)
      }
    }
  }

  /** Close the waiting reply for every topic where the helper account has posted since it was written. */
  async function closeAfterHelper() {
    const topics = db.prepare(`
      SELECT DISTINCT s.topic_id AS topic_id FROM suggestion s
      WHERE s.fault = ${REPLY} AND s.state IN ('held', 'deposited')
        AND EXISTS (SELECT 1 FROM post p WHERE p.topic_id = s.topic_id AND p.disposition = 'own' AND p.post_number > s.last_post_number)`).all()
    for (const { topic_id: topicId } of topics) await closeOpen(topicId, 'The helper account posted in the topic', REPLY)
  }

  /**
   * Take back a waiting reply once its thread has been quiet for `freshHours`. By then the moment has
   * usually passed, and a reply to a thread everybody has left is not wanted. A fault stays: it still
   * needs looking into. The API refuses to send such a reply too, for when this service is not running.
   */
  async function closeQuiet() {
    // With no API nobody can send it, and held is where it rests.
    if (!sink?.configured) return
    const quiet = db.prepare(`
      SELECT DISTINCT s.topic_id AS topic_id FROM suggestion s
      WHERE s.fault = ${REPLY} AND s.state IN ('held', 'deposited')
        AND COALESCE((SELECT MAX(p.created_at) FROM post p WHERE p.topic_id = s.topic_id), s.created_at) < ?`).all(iso(now().getTime() - cfg.freshHours * HOUR))
    for (const { topic_id: topicId } of quiet) await closeOpen(topicId, 'The thread has gone quiet', REPLY)
  }

  /**
   * Once a day, ask the forum for the month again and forget what it no longer shows to everybody: a
   * post that was deleted or hidden, a topic that was unlisted or moved to a private category. An edit
   * since replaces the stored words. Without this a stored copy would stay in front of the model, and
   * in what it may quote, for the rest of the month.
   *
   * A listing that fails, or that has nothing in it, is a fault and not an empty forum: nothing is
   * forgotten and the next lap asks again. One cut short by its page limit only speaks for the posts
   * it reached.
   */
  async function recheckStored(allowed) {
    const last = getKv(db, 'rechecked', null)
    if (last && now().getTime() - Date.parse(last.at) < DAY) return
    const since = iso(now().getTime() - cfg.retentionDays * DAY)
    let listed
    let cut = false
    try {
      listed = await discourse.postsSince(since, { onCut: () => { cut = true } })
    } catch (e) {
      log({ event: 'recheck-failed', error: e.message })
      return
    }
    if (!listed.length) return
    const readable = new Map(listed.filter((p) => prefilter(p, cfg, { allowed }).store).map((p) => [p.postId, p]))
    const from = cut ? Math.min(...listed.map((p) => p.postId)) : 0
    const stored = db.prepare('SELECT post_id, topic_id, post_number FROM post WHERE created_at >= ? AND post_id >= ?').all(since, from)
    const gone = stored.filter((r) => !readable.has(r.post_id))
    const about = db.prepare("SELECT fault FROM suggestion WHERE topic_id = ? AND post_number = ? AND state IN ('held', 'deposited')")
    // Withdrawn first, so that a stop part way leaves the posts in place and the next lap does it all again.
    for (const r of gone) for (const { fault } of about.all(r.topic_id, r.post_number)) await closeOpen(r.topic_id, 'The post is no longer available', fault)
    tx(db, () => {
      for (const r of stored) if (readable.has(r.post_id)) storePost(db, readable.get(r.post_id), 'context')
      for (const r of gone) deletePosts(db, 'post_id = ?', r.post_id)
      setKv(db, 'rechecked', { at: now().toISOString() })
    })
    if (gone.length) log({ event: 'forgotten', posts: gone.length })
  }

  /**
   * Close the open suggestions for a post that has been forgotten, whatever forgot it. One after the
   * cursor is only waiting to be read again (`rewind`).
   */
  async function closeForgotten() {
    const topics = db.prepare(`
      SELECT DISTINCT topic_id, fault FROM suggestion s
      WHERE state IN ('held', 'deposited') AND post_id <= ?
        AND NOT EXISTS (SELECT 1 FROM post p WHERE p.post_id = s.post_id OR (s.fault = ${FAULT} AND p.topic_id = s.topic_id AND p.post_number = s.post_number))`).all(getKv(db, 'cursor', 0) ?? 0)
    for (const { topic_id: topicId, fault } of topics) await closeOpen(topicId, 'The post is no longer available', fault)
  }

  /**
   * Deposit one stored suggestion. The API's answer decides what the row is now: Pending is
   * `deposited`; any other state (Sent, Discarded, Superseded, Sending) means a volunteer or a
   * newer suggestion has dealt with it, and the row is closed. A refusal that will never change
   * (a 4xx, apart from 408 and 429) marks a held row `refused`; a row already deposited stays
   * deposited, because the API still holds it and it must still be withdrawn. Anything else
   * leaves the row as it is for the next lap.
   * @returns {Promise<{ok: boolean, permanent?: boolean, closed?: boolean}>}
   */
  async function deposit(row) {
    try {
      const r = await sink.deposit(JSON.parse(row.payload))
      if (r.state && r.state !== 'Pending') {
        db.prepare("UPDATE suggestion SET state = 'withdrawn', reason = ?, remote_id = ?, remote_state = ? WHERE id = ?").run(clip(`Freegle: ${r.state}`, 500), r.id ?? null, r.state, row.id)
        return { ok: true, closed: true }
      }
      tx(db, () => {
        db.prepare("UPDATE suggestion SET state = 'deposited', remote_id = ?, remote_state = ? WHERE id = ?").run(r.id ?? null, r.state ?? null, row.id)
        db.prepare("UPDATE suggestion SET state = 'replaced' WHERE topic_id = ? AND fault = ? AND state IN ('deposited', 'closing') AND id <> ?").run(row.topic_id, row.fault, row.id)
      })
      return { ok: true }
    } catch (e) {
      const permanent = isPermanent(e.status)
      log({ event: permanent ? 'deposit-refused' : 'deposit-failed', suggestion: row.id, status: e.status ?? 0, error: e.message })
      if (permanent && row.state !== 'deposited') db.prepare("UPDATE suggestion SET state = 'refused', reason = ? WHERE id = ?").run(clip(String(e.message), 500), row.id)
      return { ok: false, permanent }
    }
  }

  /**
   * A reply that could not be deposited within a day is given up, so it is no longer an open
   * suggestion. With no API set up, held is where a suggestion rests, so nothing is given up.
   */
  function expireHeld() {
    if (!sink?.configured) return
    db.prepare("UPDATE suggestion SET state = 'withdrawn', reason = 'Not deposited within a day' WHERE state = 'held' AND created_at < ?").run(iso(now().getTime() - DAY))
  }

  async function retryHeld(counts) {
    if (!sink?.configured) return
    const since = iso(now().getTime() - DAY)
    const rows = db.prepare(`
      SELECT * FROM suggestion s WHERE state = 'held' AND created_at >= ?
        AND id = (SELECT MAX(id) FROM suggestion x WHERE x.topic_id = s.topic_id AND x.fault = s.fault AND x.state <> 'replaced')
      ORDER BY id`).all(since)
    for (const row of rows) {
      const r = await deposit(row)
      if (r.ok) counts.deposited += r.closed ? 0 : 1
      else if (r.permanent) counts.refused++
      else break
    }
  }

  // Whether this writer is on the support team or the Geeks. Anything unknown counts as yes,
  // for this draft only, so that an unknown writer is never pointed at the mailbox.
  async function isInsider(row) {
    if (cfg.team.includes(row.author.toLowerCase()) || row.forum_staff) return true
    if (row.user_id == null) return true
    const cached = getKv(db, `poster:${row.user_id}`, null)
    if (cached && now().getTime() - Date.parse(cached.at) < 7 * DAY) return cached.insider
    const answer = sink ? await sink.poster(row.user_id, row.author) : null
    if (typeof answer !== 'boolean') return true
    setKv(db, `poster:${row.user_id}`, { insider: answer, at: now().toISOString() })
    return answer
  }

  /**
   * Whether the newest post in a topic looks like the answer to a question of the helper's.
   *
   * The question must still stand: it is the last thing the helper suggested there, and it is waiting for a
   * volunteer to send or it was sent, so the helper account has posted since. One that a volunteer threw
   * away was never asked, and a later look that raises a fault or suggests something else ends it.
   *
   * The post must be from the person who was asked, or from the only person to have posted since, who may
   * have the example. Once several people are talking it is their conversation, and it gets the full wait.
   */
  function answersTheHelper(topicId) {
    const last = db.prepare('SELECT kind, state, post_number, last_post_number FROM suggestion WHERE topic_id = ? ORDER BY created_at DESC, fault, id DESC LIMIT 1').get(topicId)
    if (last?.kind !== KIND.question) return false
    const since = db.prepare('SELECT author, disposition FROM post WHERE topic_id = ? AND post_number > ? ORDER BY post_number').all(topicId, last.last_post_number)
    const sent = since.some((p) => p.disposition === 'own')
    if (!sent && last.state !== 'held' && last.state !== 'deposited') return false
    const writers = since.filter((p) => p.disposition !== 'own').map((p) => p.author.toLowerCase())
    const asked = db.prepare('SELECT author FROM post WHERE topic_id = ? AND post_number = ?').get(topicId, last.post_number)?.author.toLowerCase()
    return writers.length > 0 && (writers.at(-1) === asked || new Set(writers).size === 1)
  }

  const bumpAttempt = (target) => {
    const attempts = target.attempts + 1
    db.prepare('UPDATE post SET attempts = ?, disposition = ? WHERE id = ?').run(attempts, attempts >= MAX_ATTEMPTS ? 'error' : 'waiting', target.id)
    return attempts
  }

  /**
   * Bring a thread up to date from the forum before it is looked at. A topic that is gone, is not
   * a regular one or has left the readable categories is forgotten, with its open suggestions
   * closed. Otherwise each post the forum returns is kept up to date (a post not yet read stays
   * for the READ step), and the post to look at is checked to still exist.
   * A closed or archived topic is reported as such: nobody could send a reply to it.
   * @returns {Promise<{status: 'ok'|'gone'|'closed'|'failed', target?: object, posts?: object[]}>} `posts` as the
   *   forum gave them, which says where their pictures are
   */
  async function refreshThread(topicId, target, allowed) {
    let t
    try {
      t = await discourse.topic(topicId)
    } catch (e) {
      log({ event: 'thread-fetch-failed', topicId, error: e.message })
      bumpAttempt(target)
      return { status: 'failed' }
    }
    if (!t || t.archetype !== 'regular' || !allowed.has(t.categoryId)) {
      tx(db, () => deletePosts(db, 'topic_id = ?', topicId))
      await closeOpen(topicId, 'The topic is no longer available')
      return { status: 'gone' }
    }
    const cursor = getKv(db, 'cursor', 0) ?? 0
    const removed = new Set(t.removedPostIds ?? [])
    tx(db, () => {
      for (const p of t.posts) {
        const known = db.prepare('SELECT 1 FROM post WHERE post_id = ?').get(p.postId)
        if (!known && p.postId > cursor) continue
        const own = botName && p.author.toLowerCase() === botName
        storePost(db, { ...p, categoryId: p.categoryId ?? t.categoryId, topicTitle: p.topicTitle ?? t.title }, own ? 'own' : 'context')
      }
      for (const id of removed) deletePosts(db, 'post_id = ?', id)
    })
    if (removed.has(target.post_id)) return { status: 'gone' }
    if (t.closed || t.archived) return { status: 'closed' }
    const posts = [...t.posts]
    if (!t.posts.some((p) => p.postId === target.post_id)) {
      let p
      try {
        p = await discourse.post(target.post_id)
      } catch (e) {
        if (e.status !== 404 && e.status !== 410) {
          log({ event: 'thread-fetch-failed', topicId, postId: target.post_id, error: e.message })
          bumpAttempt(target)
          return { status: 'failed' }
        }
      }
      if (!p || p.hidden || p.postType !== 1) {
        tx(db, () => deletePosts(db, 'post_id = ?', target.post_id))
        return { status: 'gone' }
      }
      posts.push(p)
    }
    return { status: 'ok', posts, target: db.prepare('SELECT * FROM post WHERE post_id = ?').get(target.post_id) }
  }

  function recordUsage(postId, usage, turns) {
    db.prepare('INSERT INTO usage (at, post_id, model, input_tokens, cache_read, cache_write, output_tokens, turns) VALUES (?, ?, ?, ?, ?, ?, ?, ?)')
      .run(now().toISOString(), postId, usage?.model ?? cfg.model, usage?.input ?? 0, usage?.cacheRead ?? 0, usage?.cacheWrite ?? 0, usage?.output ?? 0, turns ?? 1)
  }

  const setDisposition = (id, d) => db.prepare('UPDATE post SET disposition = ? WHERE id = ?').run(d, id)

  /**
   * Store a suggestion made while looking at `target` and deposit it. `about` is the row of the post it
   * answers, or that reports the fault. It takes the place of an open one of the same sort in the topic.
   */
  async function propose({ target, about, fault, kind, text, quote, authorTeam, people = [], notes, sources, warnings = [], category }, counts) {
    const topicId = target.topic_id
    // Sources go to the reviewer as links. A source that is a file in the code tree has no address
    // of its own, so it is given the file's page in the public repository; one that names no real
    // file is left out, as is a link that is not on the list.
    const linked = sources.map((s) => (s.url ? s : { title: s.title, url: codeFileUrl(cfg, s.title) })).filter((s) => s.url && allowedUrl(s.url, cfg.linkHosts))
    const last = db.prepare('SELECT MAX(post_number) AS n FROM post WHERE topic_id = ?').get(topicId).n
    const payload = {
      topicid: topicId,
      postid: target.post_id,
      postnumber: about.post_number,
      lastpostnumber: Math.max(last ?? 0, target.post_number, about.post_number),
      topictitle: clip(target.topic_title ?? '', 255),
      category: category || null,
      author: about.author,
      authorforumid: about.user_id,
      authorteam: authorTeam,
      people,
      excerpt: clip(about.text || '(a picture)', 4000),
      quote,
      kind,
      suggestion: text,
      notes: clip(notes, NOTES_LIMIT),
      sources: linked.map((s) => ({ title: s.title, url: s.url })),
      warnings: warnings.slice(0, 8).map((w) => clip(w, 200)),
    }
    const row = tx(db, () => {
      db.prepare("UPDATE suggestion SET state = 'replaced' WHERE topic_id = ? AND fault = ? AND state = 'held'").run(topicId, fault)
      // A post that has a row of this sort already (read again after a backfill) has it replaced.
      db.prepare(`INSERT INTO suggestion (post_id, fault, topic_id, post_number, last_post_number, kind, body, notes, sources, warnings, payload, state, created_at)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'held', ?)
        ON CONFLICT(post_id, fault) DO UPDATE SET topic_id = excluded.topic_id, post_number = excluded.post_number,
          last_post_number = excluded.last_post_number, kind = excluded.kind, body = excluded.body, notes = excluded.notes,
          sources = excluded.sources, warnings = excluded.warnings, payload = excluded.payload, state = 'held',
          reason = NULL, remote_id = NULL, remote_state = NULL, created_at = excluded.created_at`).run(
        payload.postid, fault, payload.topicid, payload.postnumber, payload.lastpostnumber, payload.kind, payload.suggestion, payload.notes,
        JSON.stringify(payload.sources), JSON.stringify(payload.warnings), JSON.stringify(payload), now().toISOString()
      )
      setDisposition(target.id, 'suggested')
      return db.prepare('SELECT * FROM suggestion WHERE post_id = ? AND fault = ?').get(payload.postid, fault)
    })
    if (sink?.configured) {
      const r = await deposit(row)
      if (r.ok) counts.deposited += r.closed ? 0 : 1
      else if (r.permanent) counts.refused++
    } else {
      counts.drafts.push({ topicId, postId: target.post_id, kind, text, notes: payload.notes, warnings: payload.warnings })
    }
  }

  // The post in this thread the model named by its number, when somebody other than the helper wrote it.
  function postNamed(topicId, number, target) {
    if (!number || number === target.post_number) return target
    const named = db.prepare('SELECT * FROM post WHERE topic_id = ? AND post_number = ?').get(topicId, number)
    return named && named.disposition !== 'own' && !(botName && named.author.toLowerCase() === botName) ? named : target
  }

  // Raise the fault the model found, keep the one that is waiting, or take it back. true when one was raised.
  async function settleFault({ form, target, open, insider, category }, counts) {
    if (form.fault !== null) {
      const checked = checkFault({ text: form.fault, cfg })
      if (checked.ok) {
        const about = postNamed(target.topic_id, form.faultPost, target)
        const authorTeam = about === target ? insider : await isInsider(about)
        await propose({ target, about, fault: FAULT, kind: 'Fault', text: checked.text, quote: '', authorTeam, notes: form.notes, sources: form.sources, category }, counts)
        counts.faults++
        return true
      }
      // The words were no good, but there is still a fault, so one that is waiting stays.
      log({ event: 'fault-dropped', postId: target.post_id, why: checked.drop, text: checked.text })
      if (open) await keepWaiting(open, target.topic_id)
    } else if (open && form.keepFault) {
      await keepWaiting(open, target.topic_id)
    } else {
      await closeOpen(target.topic_id, 'It no longer needs looking into', FAULT)
    }
    return false
  }

  // Keep the suggestion that is waiting for a volunteer: tell Freegle how many posts there are now.
  async function keepWaiting(open, topicId) {
    const last = db.prepare('SELECT MAX(post_number) AS n FROM post WHERE topic_id = ?').get(topicId).n ?? 0
    const payload = JSON.parse(open.payload)
    payload.lastpostnumber = Math.max(last, payload.lastpostnumber ?? 0, payload.postnumber ?? 0)
    db.prepare('UPDATE suggestion SET last_post_number = ?, payload = ? WHERE id = ?').run(payload.lastpostnumber, JSON.stringify(payload), open.id)
    if (open.state === 'deposited' && sink?.configured) await deposit({ ...open, payload: JSON.stringify(payload) })
  }

  // Look at one settled thread. Returns 'stop' when the lap should end here.
  async function look(topicId, allowed, counts) {
    const waiting = db.prepare("SELECT * FROM post WHERE topic_id = ? AND disposition = 'waiting' ORDER BY post_number").all(topicId)
    let target = waiting.at(-1)
    for (const older of waiting.slice(0, -1)) {
      setDisposition(older.id, 'merged')
      counts.merged++
    }
    // The helper account has posted since: whatever was waiting has had its reply.
    if (db.prepare("SELECT 1 FROM post WHERE topic_id = ? AND disposition = 'own' AND post_number > ?").get(topicId, target.post_number)) {
      setDisposition(target.id, 'none')
      counts.none++
      return null
    }
    if (draftsToday() >= cfg.maxDraftsPerDay || draftsToday(topicId) >= cfg.maxDraftsPerTopicDay) {
      setDisposition(target.id, 'capped')
      counts.capped++
      return null
    }
    let posts = []
    if (live) {
      const fresh = await refreshThread(topicId, target, allowed)
      if (fresh.status === 'gone') {
        counts.removed++
        return null
      }
      if (fresh.status === 'failed') {
        counts.errors++
        return null
      }
      if (fresh.status === 'closed') {
        db.prepare("UPDATE post SET disposition = 'none', note = 'The topic is closed' WHERE id = ?").run(target.id)
        counts.none++
        await closeOpen(topicId, 'The topic is closed', REPLY)
        return null
      }
      target = fresh.target
      posts = fresh.posts
    }
    // Ask Freegle what became of a reply that is waiting, so one a volunteer has sent or discarded is
    // not shown to the model as still waiting.
    if (sink?.configured) {
      for (const fault of [REPLY, FAULT]) {
        const waitingRow = db.prepare("SELECT * FROM suggestion WHERE topic_id = ? AND fault = ? AND state = 'deposited' ORDER BY id DESC LIMIT 1").get(topicId, fault)
        if (waitingRow) await deposit(waitingRow)
      }
    }
    const insider = await isInsider(target)
    const post = rowToPost(target)
    const seen = new Set()
    const ctx = buildContext({ db, cfg, post, insider, now: now() })
    for (const r of [...ctx.related, ...ctx.recent]) seen.add(r.url)
    const openOne = db.prepare("SELECT * FROM suggestion WHERE topic_id = ? AND fault = ? AND state IN ('held', 'deposited') ORDER BY id DESC LIMIT 1")
    const newestAtFreegle = db.prepare('SELECT post_number, body, remote_state FROM suggestion WHERE topic_id = ? AND fault = ? AND remote_state IS NOT NULL ORDER BY created_at DESC, id DESC LIMIT 1')
    const open = openOne.get(topicId, REPLY)
    if (open) ctx.openSuggestion = { postNumber: open.post_number, text: open.body }
    // When the newest suggestion Freegle was given for this thread was discarded by a volunteer, the
    // model is shown it, so that it does not offer the same thing again.
    const latest = open ? null : newestAtFreegle.get(topicId, REPLY)
    if (latest?.remote_state === 'Discarded') ctx.discardedSuggestion = { postNumber: latest.post_number, text: latest.body }
    // The same for a fault: one that is waiting, or one a volunteer has dealt with or thrown away.
    const openFault = openOne.get(topicId, FAULT)
    if (openFault) ctx.openFault = { postNumber: openFault.post_number, text: openFault.body }
    const settled = openFault ? null : db.prepare("SELECT post_number, body, remote_state FROM suggestion WHERE topic_id = ? AND fault = ? AND remote_state IN ('Done', 'Discarded') ORDER BY created_at DESC, id DESC LIMIT 1").get(topicId, FAULT)
    if (settled) ctx.settledFault = { postNumber: settled.post_number, text: settled.body, done: settled.remote_state === 'Done' }
    const tools = buildTools({ db, cfg, discourse, allowed, seen, live, now })

    // Tested before every run and over all attempts, so that a post whose runs keep failing cannot use up the day.
    const overBudget = () => tokensOn(target.post_id) >= cfg.maxTokensPerPost
    const giveUp = (text = null) => drop(target, 'over-budget', text, counts, `It had used ${tokensOn(target.post_id)} tokens with nothing fit to offer.`)
    if (overBudget()) return giveUp()

    // A run that failed is tried again without the pictures, in case one of them was why.
    const picked = pickPictures(posts, target.post_number)
    if (target.attempts && picked.length) log({ event: 'pictures-left-out', postId: target.post_id, pictures: picked.splice(0).length, why: 'the last run failed' })
    const { pictures, shown } = await fetchPictures(discourse, picked, (p) => log({ event: 'picture-not-shown', postId: target.post_id, ...p }))
    ctx.picturesShown = shown
    ctx.picturesIn = countPictures(posts)

    const user = buildUserMessage(ctx)
    const first = await ask('draft', { system: SYSTEM, user, pictures, schema: OUTPUT_SCHEMA, tools, codeDir: cfg.codeDir }, checkForm, target, counts, () => counts.looked++)
    if (first.stop) return first.stop
    let form = first.value

    // A post can wait for days when the model cannot be reached. A reply that late is not wanted; a fault
    // still is.
    if (form.reply !== null && now().getTime() - Date.parse(target.created_at) > cfg.freshHours * HOUR) {
      log({ event: 'too-old-to-answer', postId: target.post_id })
      form.reply = null
    }

    const raised = await settleFault({ form, target, open: openFault, insider, category: ctx.category }, counts)

    if (form.reply === null) {
      db.prepare('UPDATE post SET disposition = ?, note = ? WHERE id = ?').run(raised ? 'suggested' : 'none', clip(form.notes, 500), target.id)
      if (!raised) counts.none++
      if (open && form.keepWaiting) await keepWaiting(open, topicId)
      else await closeOpen(topicId, 'The conversation moved on', REPLY)
      return null
    }

    // A reply that does not stand up to the fact check is written again, and checked again.
    const earlier = []
    for (let version = 1; ; version++) {
      // The reply answers the post the model named, when that is somebody else's post in this thread;
      // otherwise the post that was looked at. If the two have different writers, either being on the
      // support side keeps the mailbox out of the reply.
      const answeredRow = postNamed(topicId, form.answers, target)
      const answered = rowToPost(answeredRow)
      let authorTeam = insider
      if (answeredRow !== target && answeredRow.author.toLowerCase() !== target.author.toLowerCase()) authorTeam = insider || (await isInsider(answeredRow))

      const people = postersIn(topicId)
      const checked = checkDraft({ text: tagWriter(form.reply, answeredRow.author, people), post: answered, authorInsider: authorTeam, people, seen, cfg })
      if (!checked.ok) return drop(target, checked.drop, checked.text, counts)

      if (overBudget()) return giveUp(checked.text)

      // The check is shown the thread and the reply, and nothing the author said about it. Its tools note
      // the links they return somewhere else, so a link the author made up does not become a known one.
      const check = await ask('check', {
        // It looks up every statement in the reply, where the author looked for one answer.
        maxTurns: cfg.maxTurns * 2,
        system: CHECK_SYSTEM,
        user: buildCheckMessage(buildUserMessage({ ...ctx, openSuggestion: null, discardedSuggestion: null, openFault: null, settledFault: null }), checked.text, answeredRow.post_number),
        pictures,
        schema: CHECK_SCHEMA,
        tools: buildTools({ db, cfg, discourse, allowed, seen: new Set(), live, now }),
        codeDir: cfg.codeDir,
      }, readCheck, target, counts)
      if (check.stop) return check.stop
      const { problems } = check.value

      if (!problems.length) {
        // The author's notes give way to what the check found.
        const found = checkNote(check.value, earlier)
        await propose({
          target, about: answeredRow, fault: REPLY, kind: KIND[form.kind] ?? 'Answer', text: checked.text, quote: quoteFor(answered),
          authorTeam, people, notes: `${clip(form.notes, NOTES_LIMIT - found.length - 10)}\n${found}`, sources: form.sources, warnings: checked.warnings, category: ctx.category,
        }, counts)
        counts.suggested++
        return null
      }
      log({ event: 'fact-check-failed', postId: target.post_id, version, problems, text: checked.text })
      if (version === MAX_VERSIONS || overBudget()) return drop(target, 'unproven', checked.text, counts, problems.join(' '))

      const again = await ask('draft', { system: SYSTEM, user: buildRewriteMessage(user, checked.text, problems, earlier), pictures, schema: OUTPUT_SCHEMA, tools, codeDir: cfg.codeDir }, checkForm, target, counts)
      if (again.stop) return again.stop
      form = again.value
      earlier.push(...problems)
      if (form.reply === null) {
        db.prepare('UPDATE post SET disposition = ?, note = ? WHERE id = ?').run(raised ? 'suggested' : 'none', clip(`Nothing was left to say after the fact check. ${problems.join(' ')}`, 500), target.id)
        if (!raised) counts.none++
        await closeOpen(topicId, 'The conversation moved on', REPLY)
        return null
      }
    }
  }

  /**
   * Who a reply in this thread may tag: everybody who has posted in it, the latest first. The helper and the
   * forum's own accounts are left out.
   */
  function postersIn(topicId) {
    const found = new Map()
    for (const { author } of db.prepare("SELECT author FROM post WHERE topic_id = ? AND disposition <> 'own' ORDER BY post_number DESC").all(topicId)) {
      const key = author.toLowerCase()
      if (key !== cfg.botUsername && !FORUM_ACCOUNTS.has(key) && !found.has(key)) found.set(key, author)
    }
    return [...found.values()].slice(0, MOST_PEOPLE)
  }

  /** A reply that is not offered to anybody. An open one in the thread goes with it. */
  async function drop(target, why, text, counts, note = null) {
    db.prepare('UPDATE post SET disposition = ?, note = COALESCE(?, note) WHERE id = ?').run(`dropped:${why}`, note && clip(note, 500), target.id)
    counts.dropped++
    log({ event: 'dropped', postId: target.post_id, why, text })
    await closeOpen(target.topic_id, 'The conversation moved on', REPLY)
    return null
  }

  /**
   * One run of the model (`draft` or `check`) for a post, with what it used written down. `read` turns the form
   * into a value and throws when it is not one. Gives `{ value }`, or `{ stop }` when the lap should end here.
   */
  async function ask(method, args, read, target, counts, ran = () => {}) {
    const failed = (event, e) => {
      const attempts = bumpAttempt(target)
      log({ event, run: method, postId: target.post_id, attempts, error: e.message })
      counts.errors++
      return { stop: 'model-failed' }
    }
    let run
    try {
      run = await model[method](args)
    } catch (e) {
      // A run that failed still spent what it spent, however it failed.
      if (e?.usage) recordUsage(target.post_id, e.usage, e.turns)
      if (e instanceof ModelUnavailable) {
        log({ event: 'model-unavailable', error: e.message })
        return { stop: 'model-unavailable' }
      }
      if (!(e instanceof ModelFailed)) throw e
      return failed('model-failed', e)
    }
    ran()
    recordUsage(target.post_id, run.usage, run.turns)
    try {
      return { value: read(run.form) }
    } catch (e) {
      return failed('form-rejected', e)
    }
  }

  async function lap() {
    if (cfg.mode === 'off') return { off: true }
    const counts = { read: 0, stored: 0, looked: 0, suggested: 0, none: 0, faults: 0, dropped: 0, capped: 0, merged: 0, errors: 0, deposited: 0, refused: 0, removed: 0, drafts: [], stopped: null }
    const pruned = getKv(db, 'pruned', null)
    if (!pruned || now().getTime() - Date.parse(pruned.at) >= DAY) counts.pruned = prune()

    const { allowed: list } = await refreshCategories({ db, cfg, discourse, now, log })
    const allowed = new Set(list.map((c) => c.id))
    if (live && getKv(db, 'cursor', null) !== null) await recheckStored(allowed)
    await retryClosing()
    await closeAfterHelper()
    await closeForgotten()
    expireHeld()
    await retryHeld(counts)

    const cursor = getKv(db, 'cursor', null)
    if (cursor === null) {
      // The first lap reads back the last month as context, looks at none of it, and starts the
      // cursor at the newest post.
      const month = await discourse.postsSince(iso(now().getTime() - cfg.retentionDays * DAY), { maxPages: 100 })
      const latest = month.length ? Math.max(...month.map((p) => p.postId)) : await discourse.latestPostId()
      tx(db, () => {
        for (const post of month) {
          const rule = prefilter(post, cfg, { allowed })
          if (rule.store && storePost(db, post, rule.why === 'own' ? 'own' : 'context')) counts.stored++
        }
        setKv(db, 'cursor', latest)
        setKv(db, 'rechecked', { at: now().toISOString() })
      })
      counts.read = month.length
      return { ...counts, first: true, cursor: latest }
    }

    // READ
    const fresh = (await discourse.postsAfter(cursor)).slice(0, cfg.maxPostsPerLap)
    for (const post of fresh) {
      let ownTopic = null
      tx(db, () => {
        // The helper has spoken in this topic, or a reply of its is waiting for a volunteer.
        const helperInTopic = Boolean(db.prepare("SELECT 1 FROM post WHERE topic_id = ? AND disposition = 'own'").get(post.topicId))
          || Boolean(db.prepare("SELECT 1 FROM suggestion WHERE topic_id = ? AND state IN ('held', 'deposited')").get(post.topicId))
        const rule = prefilter(post, cfg, { allowed, helperInTopic })
        if (rule.store) {
          let disposition = !rule.look ? (rule.why === 'own' ? 'own' : 'context') : 'waiting'
          if (disposition === 'waiting' && now().getTime() - Date.parse(post.createdAt) > cfg.freshHours * HOUR) disposition = 'context'
          if (disposition === 'waiting' && only && !only(post)) disposition = 'context'
          if (storePost(db, post, disposition)) counts.stored++
          if (disposition === 'own') ownTopic = post.topicId
        }
        if (post.postId > (getKv(db, 'cursor', 0) ?? 0)) setKv(db, 'cursor', post.postId)
      })
      counts.read++
      if (ownTopic !== null) await closeOpen(ownTopic, 'The helper account posted in the topic', REPLY)
    }

    // After READ, so that posts made while this service was down count towards how quiet a thread is.
    await closeQuiet()

    // LOOK
    const settleMs = cfg.settleMinutes * MINUTE
    const answerMs = Math.min(cfg.answerMinutes * MINUTE, settleMs)
    const topics = db.prepare(`
      SELECT w.topic_id AS topic_id, MIN(w.created_at) AS oldest,
             (SELECT MAX(created_at) FROM post p WHERE p.topic_id = w.topic_id) AS newest
      FROM post w WHERE w.disposition = 'waiting' GROUP BY w.topic_id ORDER BY oldest`).all()
    for (const t of topics) {
      const quiet = now().getTime() - Date.parse(t.newest)
      if (quiet < answerMs || (quiet < settleMs && !answersTheHelper(t.topic_id))) continue
      if (tokensToday() >= cfg.maxTokensPerDay) {
        counts.stopped = 'token-cap'
        break
      }
      let stop = null
      try {
        stop = await look(t.topic_id, allowed, counts)
      } catch (e) {
        // One thread that goes wrong counts as an attempt for its post and does not stop the lap.
        log({ event: 'look-failed', topicId: t.topic_id, error: e.message })
        counts.errors++
        const stuck = db.prepare("SELECT * FROM post WHERE topic_id = ? AND disposition = 'waiting' ORDER BY post_number DESC LIMIT 1").get(t.topic_id)
        if (stuck) bumpAttempt(stuck)
      }
      if (stop) {
        counts.stopped = stop
        break
      }
    }

    // HEARTBEAT
    const synced = {}
    for (const { k, v } of db.prepare("SELECT k, v FROM kv WHERE k LIKE 'synced:%'").all()) synced[k.slice(7)] = JSON.parse(v).at
    const status = {
      lastlap: now().toISOString(),
      cursor: getKv(db, 'cursor', null),
      waiting: db.prepare("SELECT COUNT(*) AS n FROM post WHERE disposition = 'waiting'").get().n,
      held: db.prepare("SELECT COUNT(*) AS n FROM suggestion WHERE state = 'held'").get().n,
      draftsToday: draftsToday(),
      tokensToday: tokensToday(),
      stopped: counts.stopped,
      synced,
    }
    setKv(db, 'last_lap', status)
    if (sink) await sink.heartbeat(status)
    return { ...counts, ...status }
  }

  return { lap, prune }
}
