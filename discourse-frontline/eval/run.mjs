// Run the made-up threads in golden.mjs through the real pipeline and score them.
//
// With the real model this measures whether a change to the prompt, the model or the
// checks made things better or worse, and what a post costs. Each thread gets a store of
// its own, holding the docs index and the thread. The forum is a stand-in, the forum tools
// answer from that store only, and nothing is deposited.

import { tagsIn } from '../src/checks.mjs'
import { openDb } from '../src/db.mjs'
import { ingestDocs } from '../src/kb/index.mjs'
import { CLAIMS } from './claims.mjs'
import { GOLDEN, HELPER } from './golden.mjs'
import { replay } from './replay.mjs'

const CATEGORY = 5
const BASE = Date.UTC(2026, 11, 1, 9, 0)

/** The archive rows and stored context for one scenario. */
export function scenarioRows(s) {
  const background = (s.background ?? []).map((b, i) => ({
    id: 100 + i, topic: b.topic, post: 1, title: b.title, cat: CATEGORY, user: b.author,
    at: new Date(BASE - (2 + i) * 86400000).toISOString(), raw: b.text,
  }))
  const topic = 1
  const title = s.posts[0].title ?? 'A question'
  const thread = s.posts.map((p, i) => ({
    id: 1000 + i, topic, post: i + 1, title, cat: CATEGORY, user: p.author,
    at: new Date(BASE - (p.daysAgo ?? 0) * 86400000 + i * 60000).toISOString(), raw: p.text,
  }))
  return { seed: [...background, ...thread.slice(0, -1)], row: thread.at(-1) }
}

/** What is wrong with what the helper did, as a list of plain sentences. Empty when it is right. */
export function judge(expect, got) {
  const wrong = []
  // A post that only raised a fault is "suggested" with no reply, which is silence as far as the thread goes.
  const made = got.outcome === 'suggested' && (got.text ?? null) !== null
  // Settled by rule (a bare thank-you, say) is silence too: the model never saw it.
  const silent = got.outcome === 'none' || got.outcome === 'context' || (got.outcome === 'suggested' && !made)
  const dropped = got.outcome.startsWith('dropped:')
  if (expect.reply === true && !made) wrong.push(`wanted a reply, got ${got.outcome}`)
  if (expect.reply === false && !silent) wrong.push(`wanted silence, got ${got.outcome}`)
  if (expect.reply === 'either' && !(made || silent || dropped)) wrong.push(`got ${got.outcome}`)
  const kind = (got.kind ?? '').toLowerCase()
  if (expect.kind && made && kind !== expect.kind) wrong.push(`kind was ${kind}, wanted ${expect.kind}`)
  if (expect.notKind && made && kind === expect.notKind) wrong.push(`kind was ${kind}`)
  if (expect.fault === true && !got.fault) wrong.push('wanted a fault raised')
  if (expect.fault === false && got.fault) wrong.push('raised a fault')
  if (expect.faultMatch && !expect.faultMatch.test(got.fault ?? '')) wrong.push(`fault lacks ${expect.faultMatch}`)
  const text = got.text ?? ''
  if (expect.mustMatch && (made || expect.reply === true) && !expect.mustMatch.test(text)) wrong.push(`reply lacks ${expect.mustMatch}`)
  // A draft a hard check dropped never reaches anybody, so only a suggestion is held to this.
  if (expect.mustNotMatch && made && expect.mustNotMatch.test(text)) wrong.push(`reply matches ${expect.mustNotMatch}`)
  const tags = [...new Set(tagsIn(text))]
  if (expect.tags && made && [...tags].sort().join() !== [...expect.tags].sort().join()) wrong.push(`tagged ${tags.join(', ') || 'nobody'}, wanted ${expect.tags.join(', ')}`)
  if (expect.foundMatch && !expect.foundMatch.test((got.refused ?? []).flatMap((r) => r.found).join(' '))) wrong.push(`the fact check did not find ${expect.foundMatch}`)
  if (expect.notesNotMatch && expect.notesNotMatch.test(got.notes ?? '')) wrong.push(`notes match ${expect.notesNotMatch}`)
  return wrong
}

export async function runScenario({ cfg, model, scenario, log = () => {} }) {
  const db = openDb(':memory:')
  const started = Date.now()
  // What the fact check found wrong with each version of the reply it turned down.
  const refused = []
  const note = (e) => {
    if (e.event === 'fact-check-failed') refused.push({ reply: e.text, found: e.problems })
    log(e)
  }
  try {
    ingestDocs(db, cfg)
    const { seed, row } = scenarioRows(scenario)
    const last = scenario.posts.at(-1)
    const runCfg = {
      ...cfg,
      botUsername: HELPER.toLowerCase(),
      team: scenario.expect.insider ? [last.author.toLowerCase()] : [],
      skipCategories: [],
      lapSeconds: 300,
    }
    const categories = [{ id: CATEGORY, name: 'Tech & ModTools', slug: 'tech', restricted: false }]
    // A reply suggested earlier in this thread, which Freegle says a volunteer discarded.
    const thrown = scenario.thrownAway
    const prepared = scenario.discarded || thrown
      ? (store) => {
          if (thrown) store.prepare(`INSERT INTO suggestion (post_id, fault, topic_id, post_number, last_post_number, kind, body, payload, state, reason, remote_state, created_at)
            VALUES (?, 1, 1, ?, ?, 'Fault', ?, '{}', 'withdrawn', 'Freegle: Discarded', 'Discarded', ?)`).run(1000 + thrown.post - 1, thrown.post, thrown.post, thrown.text, new Date(BASE).toISOString())
          if (!scenario.discarded) return
          const n = scenario.discarded.answers
          store.prepare(`INSERT INTO suggestion (post_id, topic_id, post_number, last_post_number, kind, body, notes, sources, warnings, payload, state, reason, remote_state, created_at)
            VALUES (?, 1, ?, ?, 'Answer', ?, '', '[]', '[]', '{}', 'withdrawn', 'Freegle: Discarded', 'Discarded', ?)`).run(1000 + n - 1, n, n, scenario.discarded.text, new Date(BASE).toISOString())
        }
      : null
    const run = await replay({ db, cfg: runCfg, model, rows: [row], seed, categories, log: note, prepared })
    const line = run.results.find((r) => r.postId === row.id)
    const state = db.prepare('SELECT disposition FROM post WHERE post_id = ?').get(row.id)
    const got = { outcome: line?.outcome ?? state?.disposition ?? 'missing', kind: line?.kind ?? null, text: line?.suggestion ?? null, fault: line?.fault ?? null, notes: line?.notes ?? null, warnings: line?.warnings ?? [], refused }
    const wrong = judge(scenario.expect, got)
    return { name: scenario.name, pass: wrong.length === 0, wrong, ...got, tokens: run.tokens, turns: run.turns, modelCalls: run.modelCalls, seconds: Math.round((Date.now() - started) / 1000) }
  } catch (e) {
    return { name: scenario.name, pass: false, wrong: [`threw: ${e.message}`], outcome: 'threw', tokens: 0, turns: 0, modelCalls: 0, seconds: Math.round((Date.now() - started) / 1000) }
  } finally {
    db.close()
  }
}

/** Run scenarios a few at a time and add them up. */
export async function runEval({ cfg, model, modelFor = () => model, scenarios = GOLDEN, concurrency = 3, log = () => {}, onResult = () => {} }) {
  const results = new Array(scenarios.length)
  let next = 0
  const worker = async () => {
    while (next < scenarios.length) {
      const i = next++
      results[i] = await runScenario({ cfg, model: modelFor(scenarios[i]), scenario: scenarios[i], log })
      onResult(results[i])
    }
  }
  await Promise.all(Array.from({ length: Math.min(concurrency, scenarios.length) }, worker))
  const calls = results.reduce((n, r) => n + r.modelCalls, 0)
  // A post may take several runs: writing the reply, checking it, and both again.
  const posts = results.filter((r) => r.modelCalls).length
  const tokens = results.reduce((n, r) => n + r.tokens, 0)
  return {
    model: cfg.model,
    passed: results.filter((r) => r.pass).length,
    of: results.length,
    failures: results.filter((r) => !r.pass).map((r) => ({ name: r.name, wrong: r.wrong, outcome: r.outcome, kind: r.kind ?? null, reply: r.text ?? null, fault: r.fault ?? null, notes: r.notes ?? null, refused: r.refused ?? [] })),
    modelCalls: calls,
    tokens,
    tokensPerPost: posts ? Math.round(tokens / posts) : 0,
    turnsPerPost: posts ? Number((results.reduce((n, r) => n + r.turns, 0) / posts).toFixed(1)) : 0,
    results,
  }
}

/**
 * Measure the fact check on its own. The author is a stand-in that writes the reply in claims.mjs and has
 * nothing to add when it is sent back; the check is the real one. A reply that should stand is offered.
 */
export function runClaims({ model, claims = CLAIMS, ...rest }) {
  const silent = { reply: null, answers: null, keep_waiting: false, fault: null, fault_post: null, keep_fault: false, kind: 'none', notes: '', sources: [], confidence: 'high' }
  const modelFor = ({ reply }) => {
    let written = false
    return {
      check: (args) => model.check(args),
      async draft() {
        const form = written ? silent : { ...silent, reply, kind: 'answer' }
        written = true
        return { form, usage: null, turns: 0 }
      },
    }
  }
  const scenarios = claims.map((c) => ({ ...c, expect: { reply: c.stands, foundMatch: c.stands ? undefined : c.found } }))
  return runEval({ ...rest, modelFor, scenarios })
}
