// Run an archive of past forum posts through the same lap() that production runs, on a
// clock of its own, and record what the service would have suggested for each post.
//
// The forum here is a stand-in that serves archive posts up to the simulated time, and the
// forum tools answer from the local store only. There is no sink, so nothing is deposited
// and the Freegle API is never called. The outcome of every post that was looked at is
// appended to the output file as it happens, so a long run can be read while it goes and
// is not lost if it stops.
//
// The archive is one JSON object per line:
//   { id, topic, post, title, cat, user, at, reply_to, type, raw, staff }

import { appendFileSync, readFileSync, writeFileSync } from 'node:fs'
import { createPipeline, storePost } from '../src/pipeline.mjs'
import { prefilter } from '../src/prefilter.mjs'
import { maskContacts, rawToParts } from '../src/text.mjs'
import { getKv, setKv } from '../src/db.mjs'

export function archivePost(r, userId = null) {
  const parts = rawToParts(r.raw)
  return {
    postId: r.id,
    topicId: r.topic,
    postNumber: r.post,
    replyTo: r.reply_to ?? null,
    author: r.user,
    createdAt: r.at,
    version: 1,
    userId,
    forumStaff: Boolean(r.staff),
    postType: r.type ?? 1,
    topicTitle: r.title ? maskContacts(r.title) : null,
    categoryId: r.cat ?? null,
    archetype: 'regular',
    text: maskContacts(parts.text),
    hasImage: parts.hasImage,
    hidden: Boolean(r.hidden),
    quotes: parts.quotes.map((q) => ({ ...q, text: maskContacts(q.text) })),
  }
}

/** A forum that holds the archive and shows only what had been posted by the simulated time. */
export function archiveForum(rows, clock, categories) {
  const ids = new Map()
  const idOf = (name) => {
    if (!ids.has(name)) ids.set(name, ids.size + 1)
    return ids.get(name)
  }
  const visible = () => rows.filter((r) => Date.parse(r.at) <= clock().getTime())
  const named = new Map((categories ?? []).map((c) => [c.id, c]))
  const cats = [...new Set(rows.map((r) => r.cat).filter((c) => c != null))].map((id) => ({ id, name: named.get(id)?.name ?? `Category ${id}`, slug: `c${id}`, restricted: Boolean(named.get(id)?.restricted) }))
  return {
    postsAfter: async (afterId) => visible().filter((r) => r.id > afterId).sort((a, b) => a.id - b.id).map((r) => archivePost(r, idOf(r.user))),
    postsSince: async (iso) => visible().filter((r) => Date.parse(r.at) >= Date.parse(iso)).sort((a, b) => a.id - b.id).map((r) => archivePost(r, idOf(r.user))),
    latestPostId: async () => Math.max(0, ...visible().map((r) => r.id)),
    post: async (id) => {
      const r = rows.find((x) => x.id === id)
      if (!r) throw Object.assign(new Error(`post ${id} is not in the archive`), { status: 404 })
      return archivePost(r)
    },
    categories: async () => cats,
    topic: async () => null,
    search: async () => [],
  }
}

// What a replay is allowed to leave behind: it may only empty a store that an earlier replay made.
function prepareStore(db) {
  const live = db.prepare('SELECT (SELECT COUNT(*) FROM post) AS posts').get().posts > 0 || getKv(db, 'cursor', null) !== null
  if (live && getKv(db, 'made-by-replay') !== true) {
    throw new Error('this state directory holds the live record; point FRONTLINE_STATE_DIR at one of its own for a replay')
  }
  for (const t of ['post_fts', 'post', 'suggestion', 'usage']) db.exec(`DELETE FROM ${t}`)
  db.exec("DELETE FROM kv WHERE k NOT LIKE 'synced:%'")
  setKv(db, 'made-by-replay', true)
}

const DECIDED = "disposition IN ('none', 'suggested', 'capped', 'error') OR disposition LIKE 'dropped:%'"

/**
 * @param {object} args
 * @param rows     the archive, as parsed lines (or `file`, a path to read them from)
 * @param seed     archive rows to store as context before the run, without looking at them
 * @param model    `{draft}`, real or scripted
 * @param outFile  where each outcome is appended, as a JSON line
 * @param from     a date: archive rows before it are stored as context and not looked at
 * @param shard    `{index, of}`: look only at topics whose id leaves that remainder, so several
 *                 processes can share one archive; every post is still stored as context
 * @param categories  the forum's categories as `[{id, name, restricted?}]`: their names, and which are restricted
 *                 (a restricted category's rows are never stored)
 * @param prepared  called with the store once it has been emptied, to put in anything else the run
 *                 should start with (the made-up threads use it for a reply a volunteer discarded)
 */
export async function replay({ db, cfg, model, file, rows: given, seed: givenSeed = [], outFile, log = () => {}, categories, from = null, shard = null, prepared = null }) {
  const all = (given ?? (file ? readFileSync(file, 'utf8').split('\n').filter(Boolean).map((l) => JSON.parse(l)) : null))
  if (!all) throw new Error('replay needs the path of a posts archive')
  all.sort((a, b) => a.id - b.id)
  const fromMs = from ? Date.parse(from) : null
  const rows = (fromMs ? all.filter((r) => Date.parse(r.at) >= fromMs) : all).filter((r) => r.cat != null)
  const seed = (fromMs ? [...givenSeed, ...all.filter((r) => Date.parse(r.at) < fromMs)] : givenSeed).filter((r) => r.cat != null)
  const only = shard ? (post) => post.topicId % shard.of === shard.index : null
  prepareStore(db)
  if (prepared) prepared(db)
  if (outFile) writeFileSync(outFile, '')

  let clock = new Date(rows[0]?.at ?? Date.now())
  const forum = archiveForum([...seed, ...rows], () => clock, categories)
  const runCfg = { ...cfg, mode: 'suggest', maxTokensPerDay: Number.MAX_SAFE_INTEGER, maxDraftsPerDay: Number.MAX_SAFE_INTEGER }
  // Nobody can be asked who is on the support team here, so only the archive's own staff flag and
  // the settings count: everyone else is an ordinary poster.
  const sink = { configured: false, poster: async () => false, heartbeat: async () => {} }
  const dropped = new Map()
  const pipeline = createPipeline({
    db, cfg: runCfg, discourse: forum, sink, model, live: false, now: () => clock, only,
    log: (e) => {
      if (e.event === 'dropped') dropped.set(e.postId, e.text)
      log(e)
    },
  })

  // Seed rows face the same rules as any other post: a restricted category, a whisper or a hidden
  // post is not kept. Rows with no category were dropped above, so what is left has a category.
  const readable = new Set((await forum.categories()).filter((c) => !c.restricted && !runCfg.skipCategories.includes(c.id)).map((c) => c.id))
  for (const r of seed) {
    const post = archivePost(r)
    const rule = prefilter(post, runCfg, { allowed: readable })
    if (rule.store) storePost(db, post, rule.why === 'own' ? 'own' : 'context')
  }
  setKv(db, 'cursor', rows[0] ? rows[0].id - 1 : 0)

  const reported = new Set()
  const totals = { posts: rows.length, laps: 0, looked: 0, suggested: 0, faults: 0, none: 0, dropped: 0, capped: 0, errors: 0 }
  const results = []
  let stoppedRun = 0
  const last = rows.at(-1)
  for (let guard = 0; last && guard < 200000; guard++) {
    const res = await pipeline.lap()
    totals.laps++
    for (const k of ['looked', 'suggested', 'faults', 'none', 'dropped', 'capped', 'errors']) totals[k] += res[k] ?? 0
    for (const p of db.prepare(`SELECT * FROM post WHERE ${DECIDED} ORDER BY id`).all()) {
      if (reported.has(p.id)) continue
      reported.add(p.id)
      const s = db.prepare('SELECT * FROM suggestion WHERE post_id = ? AND fault = 0').get(p.post_id)
      const f = db.prepare('SELECT * FROM suggestion WHERE post_id = ? AND fault = 1').get(p.post_id)
      const u = db.prepare('SELECT SUM(input_tokens + cache_read + cache_write + output_tokens) AS tokens, SUM(turns) AS turns FROM usage WHERE post_id = ?').get(p.post_id)
      const line = {
        topic: p.topic_id, post: p.post_number, postId: p.post_id, at: clock.toISOString(), outcome: p.disposition,
        kind: s?.kind ?? null, suggestion: s?.body ?? dropped.get(p.post_id) ?? null, fault: f?.body ?? null, faultPost: f?.post_number ?? null,
        notes: s?.notes ?? f?.notes ?? p.note ?? null, sources: JSON.parse((s ?? f)?.sources ?? '[]'), warnings: s ? JSON.parse(s.warnings) : [],
        tokens: u.tokens ?? 0, turns: u.turns ?? 0,
      }
      results.push(line)
      if (outFile) appendFileSync(outFile, `${JSON.stringify(line)}\n`)
    }
    if (res.stopped === 'model-unavailable') throw new Error('replay stopped: the model could not be reached')
    stoppedRun = res.stopped ? stoppedRun + 1 : 0
    if (stoppedRun >= 9) throw new Error(`replay stopped: ${res.stopped} nine laps running`)

    const waiting = db.prepare("SELECT COUNT(*) AS n FROM post WHERE disposition = 'waiting'").get().n
    const unread = getKv(db, 'cursor', 0) < last.id
    if (!waiting && !unread) break
    const step = clock.getTime() + cfg.lapSeconds * 1000
    if (waiting) {
      clock = new Date(step)
    } else {
      // Nothing to wait for: skip the quiet time to the next post.
      const next = rows.find((r) => r.id > getKv(db, 'cursor', 0))
      clock = new Date(Math.max(step, next ? Date.parse(next.at) : step))
    }
  }
  const u = db.prepare('SELECT COUNT(*) AS calls, COALESCE(SUM(input_tokens + cache_read + cache_write + output_tokens), 0) AS tokens, COALESCE(SUM(turns), 0) AS turns FROM usage').get()
  return { ...totals, modelCalls: u.calls, tokens: u.tokens, turns: u.turns, results }
}
