#!/usr/bin/env -S node --disable-warning=ExperimentalWarning
// Command line for the forum helper. See ../README.md.

import { mkdtempSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { loadConfig } from '../src/config.mjs'
import { getKv, openDb, setKv } from '../src/db.mjs'
import { createDiscourse } from '../src/discourse.mjs'
import { createSink } from '../src/sink.mjs'
import { ingestDocs, ingestWiki, searchKb } from '../src/kb/index.mjs'
import { syncCode } from '../src/kb/code.mjs'
import { createModel } from '../src/llm/agent.mjs'
import { createPipeline, refreshCategories } from '../src/pipeline.mjs'
import { runEval } from '../eval/run.mjs'
import { replay } from '../eval/replay.mjs'

const [cmd, ...args] = process.argv.slice(2)
const cfg = loadConfig()
const db = () => openDb(cfg.dbPath)
const out = (o) => console.log(typeof o === 'string' ? o : JSON.stringify(o, null, 2))
const log = (l) => console.error(JSON.stringify({ at: new Date().toISOString(), ...l }))

const SYNC_SOURCES = ['code', 'docs', 'wiki', 'categories']
const SIX_HOURS = 6 * 3600 * 1000

/** Bring the named sources up to date. A source that fails is reported and does not stop the others. */
async function syncSources(d, config, which) {
  const done = {}
  const record = (source, value) => {
    done[source] = value
    if (value && value.ok !== false && !value.error) setKv(d, `synced:${source}`, { at: new Date().toISOString() })
  }
  for (const source of SYNC_SOURCES.filter((s) => which.includes(s))) {
    try {
      if (source === 'code') record(source, await syncCode(config))
      if (source === 'docs') record(source, { sections: ingestDocs(d, config) })
      if (source === 'wiki') record(source, { sections: await ingestWiki(d, config) })
      if (source === 'categories') record(source, { allowed: (await refreshCategories({ db: d, cfg: config, discourse: createDiscourse(config), force: true, log })).allowed.length })
    } catch (e) {
      done[source] = { error: e.message }
    }
  }
  return done
}

const commands = {
  /** Read what is new, look at the threads that have settled, and deposit what was suggested. */
  async lap() {
    const d = db()
    const pipeline = createPipeline({ db: d, cfg, discourse: createDiscourse(cfg), sink: createSink(cfg), model: createModel(cfg), log })
    const result = await pipeline.lap()
    out({ mode: cfg.mode, ...result })
    // A lap that stopped early is a fault somebody should see, so cron mails it.
    if (result.stopped) process.exitCode = 2
  },

  /** Sync now and every six hours, and lap every lapSeconds until told to stop. */
  async run() {
    const d = db()
    const pipeline = createPipeline({ db: d, cfg, discourse: createDiscourse(cfg), sink: createSink(cfg), model: createModel(cfg), log })
    let stopping = false
    let wake = () => {}
    process.on('SIGTERM', () => {
      stopping = true
      wake()
    })
    let lastSync = 0
    log({ event: 'started', mode: cfg.mode, model: cfg.model })
    while (!stopping) {
      if (Date.now() - lastSync >= SIX_HOURS) {
        lastSync = Date.now()
        log({ event: 'synced', ...(await syncSources(d, cfg, SYNC_SOURCES)) })
      }
      try {
        const { drafts, ...result } = await pipeline.lap()
        log({ event: 'lap', ...result })
      } catch (e) {
        log({ event: 'lap-failed', error: e.message })
      }
      await new Promise((resolve) => {
        const timer = setTimeout(resolve, cfg.lapSeconds * 1000)
        wake = () => {
          clearTimeout(timer)
          resolve()
        }
      })
    }
    log({ event: 'stopped' })
  },

  /** Bring the code tree, the docs index, the wiki index and the category list up to date: sync [code|docs|wiki|categories]. */
  async sync() {
    const which = args.length ? args : SYNC_SOURCES
    const bad = which.filter((w) => !SYNC_SOURCES.includes(w))
    if (bad.length) throw new Error(`sync takes ${SYNC_SOURCES.join(', ')}; not ${bad.join(', ')}`)
    const done = await syncSources(db(), cfg, which)
    out(done)
    if (Object.values(done).some((v) => v.error || v.ok === false)) process.exitCode = 1
  },

  /** Start the cursor N posts back, to try the helper on recent posts. */
  async backfill() {
    const d = db()
    const latest = await createDiscourse(cfg).latestPostId()
    const from = Math.max(0, latest - Number(args[0] ?? 100))
    setKv(d, 'cursor', from)
    out(`cursor set to ${from} (latest is ${latest})`)
  },

  status() {
    const d = db()
    const day = `${new Date().toISOString().slice(0, 10)}T00:00:00.000Z`
    const synced = {}
    for (const { k, v } of d.prepare("SELECT k, v FROM kv WHERE k LIKE 'synced:%'").all()) synced[k.slice(7)] = JSON.parse(v).at
    out({
      mode: cfg.mode,
      model: cfg.model,
      cursor: getKv(d, 'cursor'),
      lastLap: getKv(d, 'last_lap'),
      synced,
      posts: d.prepare('SELECT disposition, COUNT(*) AS n FROM post GROUP BY disposition').all(),
      suggestions: d.prepare('SELECT state, COUNT(*) AS n FROM suggestion GROUP BY state').all(),
      tokensToday: d.prepare('SELECT COUNT(*) AS calls, COALESCE(SUM(input_tokens), 0) AS input, COALESCE(SUM(cache_read), 0) AS cacheRead, COALESCE(SUM(cache_write), 0) AS cacheWrite, COALESCE(SUM(output_tokens), 0) AS output FROM usage WHERE at >= ?').get(day),
      index: d.prepare('SELECT source, COUNT(*) AS sections FROM kb GROUP BY source').all(),
    })
  },

  /** The suggestions kept here, newest first, and what became of each. */
  drafts() {
    for (const r of db().prepare('SELECT * FROM suggestion ORDER BY id DESC LIMIT 50').all()) {
      out(`\n=== ${r.kind}, ${r.state}${r.remote_state ? ` (${r.remote_state} at Freegle)` : ''}, ${r.created_at}\n${cfg.discourseBase}/t/${r.topic_id}/${r.post_number}\n${r.body}\nnotes: ${r.notes}${r.warnings !== '[]' ? `\nwarnings: ${r.warnings}` : ''}`)
    }
  },

  /** Try a search of the index: search <words>. Costs nothing. */
  search() {
    out(searchKb(db(), args.join(' '), { sources: ['wiki', 'docs'], minShared: 1, limit: 5 }).map((r) => ({ score: Number(r.score.toFixed(1)), source: r.source, title: r.title, heading: r.heading, url: r.url })))
  },

  /**
   * Run an archive of past posts through the helper as if they were arriving now, depositing
   * nothing: replay <posts.jsonl> <out.jsonl>. Uses the state directory, so point
   * FRONTLINE_STATE_DIR somewhere of its own. --from keeps earlier rows as context only;
   * --shard 0/4 looks at a quarter of the topics, so four processes can share an archive.
   */
  async replay() {
    const usage = 'usage: replay <posts.jsonl> <out.jsonl> [--from YYYY-MM-DD] [--shard index/of] [--categories names.json]'
    if (!args[0] || !args[1]) throw new Error(usage)
    const flag = (name) => {
      const i = args.indexOf(name)
      return i > 1 ? args[i + 1] : null
    }
    const part = flag('--shard')?.match(/^(\d+)\/(\d+)$/)
    if (flag('--shard') && !part) throw new Error(usage)
    const r = await replay({
      db: db(), cfg, model: createModel(cfg), file: args[0], outFile: args[1], log,
      from: flag('--from'),
      shard: part ? { index: Number(part[1]), of: Number(part[2]) } : null,
      categories: flag('--categories') ? JSON.parse(readFileSync(flag('--categories'), 'utf8')) : undefined,
    })
    const { results, ...summary } = r
    out(summary)
  },

  /**
   * Run the made-up threads through the real model and score them: eval [results.json].
   * It works in a state directory of its own. The code tree comes from FRONTLINE_CODE_DIR when
   * that names one that exists, and is otherwise fetched there.
   */
  async eval() {
    const dir = mkdtempSync(join(tmpdir(), 'frontline-eval-'))
    const env = { ...process.env, FRONTLINE_STATE_DIR: dir, FRONTLINE_MODE: 'suggest' }
    const evalCfg = loadConfig(env)
    let haveCode = false
    try {
      haveCode = readdirSync(evalCfg.codeDir).length > 0
    } catch {
      // Not there yet.
    }
    if (!haveCode) {
      log({ event: 'fetching the code tree', into: evalCfg.codeDir })
      const r = await syncCode(evalCfg)
      if (!r.ok) throw new Error(`the code tree could not be fetched: ${r.error}`)
    }
    const report = await runEval({
      cfg: evalCfg,
      model: createModel(evalCfg),
      onResult: (r) => log({ event: r.pass ? 'pass' : 'FAIL', scenario: r.name, outcome: r.outcome, tokens: r.tokens, seconds: r.seconds, wrong: r.wrong }),
    })
    if (args[0]) writeFileSync(args[0], JSON.stringify(report, null, 2))
    const { results, ...summary } = report
    out(summary)
    if (summary.passed < summary.of) process.exitCode = 1
  },
}

if (!commands[cmd]) {
  console.error(`usage: frontline <${Object.keys(commands).join('|')}>`)
  process.exit(64)
}
try {
  await commands[cmd]()
} catch (e) {
  console.error(`frontline ${cmd}: ${e.message}`)
  process.exit(1)
}
