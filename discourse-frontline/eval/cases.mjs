// Turn a replay's output and the archive it ran on into one case per decision, for a judge
// to read: the thread as the helper saw it, what the helper did, and, kept apart, what
// people posted in the topic afterwards.
//
//   node eval/cases.mjs <archive.jsonl> <replay-output.jsonl> <cases.jsonl>

import { readFileSync, writeFileSync } from 'node:fs'
import { rawToParts } from '../src/text.mjs'

const lines = (path) => readFileSync(path, 'utf8').split('\n').filter(Boolean).map((l) => JSON.parse(l))

const asPost = (r) => ({ post: r.post, author: r.user, at: r.at, text: rawToParts(r.raw).text })

/**
 * @param archive  parsed archive rows
 * @param outcomes parsed replay output lines
 * @returns one case per outcome: `decision` is 'suggested' or 'silent' (with the reason).
 *          `fault` is the question a fault card would have carried, if one was raised
 */
export function buildCases(archive, outcomes) {
  const byTopic = new Map()
  for (const r of archive) {
    if (!byTopic.has(r.topic)) byTopic.set(r.topic, [])
    byTopic.get(r.topic).push(r)
  }
  return outcomes.map((o) => {
    const posts = (byTopic.get(o.topic) ?? []).sort((a, b) => a.post - b.post)
    const seenByHelper = posts.filter((r) => Date.parse(r.at) <= Date.parse(o.at))
    const afterwards = posts.filter((r) => Date.parse(r.at) > Date.parse(o.at))
    return {
      topic: o.topic,
      title: posts[0]?.title ?? '',
      lookedAt: o.post,
      decision: o.outcome === 'suggested' ? 'suggested' : 'silent',
      outcome: o.outcome,
      kind: o.kind,
      suggestion: o.suggestion,
      fault: o.fault ?? null,
      faultPost: o.faultPost ?? null,
      notes: o.notes,
      warnings: o.warnings,
      tokens: o.tokens,
      thread: seenByHelper.map(asPost),
      later: afterwards.map(asPost),
    }
  })
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const [archive, outcomes, out] = process.argv.slice(2)
  if (!archive || !outcomes || !out) {
    console.error('usage: node eval/cases.mjs <archive.jsonl> <replay-output.jsonl> <cases.jsonl>')
    process.exit(64)
  }
  const cases = buildCases(lines(archive), lines(outcomes))
  writeFileSync(out, cases.map((c) => JSON.stringify(c)).join('\n') + (cases.length ? '\n' : ''))
  console.log(`${cases.length} cases written to ${out}`)
}
