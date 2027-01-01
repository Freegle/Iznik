#!/usr/bin/env node
// apply-gmail-replies.mjs - check the mailbox brain's draft replies and queue the
// ones that pass with bulkoffer:propose-reply.
//
// The brain runs with no tools. It answers with one JSON object per thread,
// {"threadid": ..., "body": ...}. A draft is queued only for a thread this cycle
// was given, once per thread, with a body of sensible length. The organisation's
// name comes from the poller's record, not from the brain. The body goes to the
// command on standard input and every other value as its own argument, so no
// shell ever reads any of it.
//
// Usage: node apply-gmail-replies.mjs <replies.json> <brain-output.txt>
// Needs MSGID and ARTISAN (e.g. "docker exec -i freegle-batch php artisan").
// With HELPER_DRY_RUN=1 it prints what it would run instead.

import { readFileSync } from 'node:fs'
import { execFileSync } from 'node:child_process'

const MAX_BODY = 5000

export function parseReplies(text) {
  const tries = [text.trim()]
  const fence = /```(?:json)?\s*([\s\S]*?)```/g
  let m
  while ((m = fence.exec(text))) tries.push(m[1].trim())
  const a = text.indexOf('['), b = text.lastIndexOf(']')
  if (a >= 0 && b > a) tries.push(text.slice(a, b + 1))
  for (const t of tries) {
    try {
      const v = JSON.parse(t)
      if (Array.isArray(v)) return v
      if (v && typeof v === 'object' && v.threadid) return [v]
    } catch { /* next */ }
  }
  return []
}

/** The artisan command as an argument list. docker exec needs -i to pass stdin on. */
export function artisanArgv(artisan) {
  const argv = String(artisan || 'php artisan').trim().split(/\s+/)
  if (argv[0] === 'docker' && argv[1] === 'exec' && !argv.some((x) => x === '-i' || x === '--interactive' || /^-[a-z]*i[a-z]*$/.test(x))) {
    argv.splice(2, 0, '-i')
  }
  return argv
}

export function checkReplies(drafts, replies) {
  const threads = new Map()
  for (const r of replies) if (typeof r?.threadid === 'string' && r.threadid) threads.set(r.threadid, r)
  const done = new Set()
  const ok = []
  const refused = []
  for (const d of drafts) {
    const t = d?.threadid
    if (typeof t !== 'string' || !threads.has(t)) { refused.push('thread not in this cycle'); continue }
    if (done.has(t)) { refused.push('second reply to one thread'); continue }
    if (typeof d.body !== 'string' || !d.body.trim() || d.body.length > MAX_BODY) { refused.push('bad body'); continue }
    done.add(t)
    const r = threads.get(t)
    ok.push({ threadid: t, body: d.body, orgname: String(r.orgname ?? ''), outreachid: Number.isSafeInteger(r.outreachid) ? r.outreachid : null })
  }
  return { ok, refused }
}

export function queueReply(draft, msgid, artisan, run = execFileSync) {
  const [cmd, ...pre] = artisanArgv(artisan)
  const args = [...pre, 'bulkoffer:propose-reply', `--msgid=${msgid}`, `--thread=${draft.threadid}`, '--body-file=-']
  if (draft.orgname) args.push(`--orgname=${draft.orgname}`)
  if (draft.outreachid) args.push(`--outreachid=${draft.outreachid}`)
  return run(cmd, args, { input: draft.body, encoding: 'utf8', stdio: ['pipe', 'pipe', 'inherit'] })
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const [repliesFile, outFile] = process.argv.slice(2)
  const msgid = Number(process.env.MSGID)
  if (!Number.isSafeInteger(msgid) || msgid <= 0 || !repliesFile || !outFile) {
    console.error('usage: MSGID=... ARTISAN=... node apply-gmail-replies.mjs <replies.json> <brain-output.txt>')
    process.exit(2)
  }
  let replies = []
  try { replies = JSON.parse(readFileSync(repliesFile, 'utf8')) } catch { /* nothing to match */ }
  const { ok, refused } = checkReplies(parseReplies(readFileSync(outFile, 'utf8')), Array.isArray(replies) ? replies : [])
  for (const why of refused) console.error(`refused a draft: ${why}`)
  for (const d of ok) {
    if (process.env.HELPER_DRY_RUN === '1') { console.log(JSON.stringify(d)); continue }
    try { queueReply(d, msgid, process.env.ARTISAN) } catch (e) { console.error(`propose-reply failed for one thread: ${e.message}`) }
  }
  console.error(`queued ${ok.length} draft(s)`)
}
