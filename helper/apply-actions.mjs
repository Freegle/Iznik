#!/usr/bin/env node
// apply-actions.mjs - check the Helper brain's proposed actions and carry out the
// ones that pass, through the Helper API.
//
// The brain runs with no tools and no login. It answers with a JSON list of
// actions; this script is the only thing that holds the offerer's token. Each
// action must be a known kind, about this offer, about a person and an item that
// belong to this batch, and within sensible lengths. Anything else is refused and
// logged. Each person gets at most one message per cycle. Confirming a proposal
// (ResolveProposal) is never accepted: that stays with the offerer.
//
// Usage: node apply-actions.mjs <context.json> <brain-output.txt>
// Needs APIV2, JWT and MSGID in the environment. With HELPER_DRY_RUN=1 it prints
// the requests it would send instead of sending them.

import { readFileSync } from 'node:fs'
import { execFileSync } from 'node:child_process'

const STATES = ['NEW', 'GATHERING', 'QUALIFIED', 'ALLOCATED', 'CONFIRMED', 'COLLECTED',
  'PARKED_REPLIED', 'PARKED_QUIET', 'ESCALATED', 'TIMED_OUT', 'WITHDRAWN', 'REJECTED']
// Allocation is the offerer's decision, made by confirming a proposal.
const BRAIN_STATES = STATES.filter((s) => s !== 'ALLOCATED')
const YES_NO = ['yes', 'no', 'unknown']
const CRITERIA = ['yes', 'no', 'unknown', 'na']
const SEND_KINDS = ['gathering', 'answer', 'ack', 'nudge', 'reminder', 'withdrawal_notice']
const PROPOSAL_TYPES = ['allocation', 'message', 'rejection', 'escalation', 'reminder', 'withdrawal_notice']
const MAX_ACTIONS = 100

/** The JSON list in the brain's answer: the whole answer, a ```json block, or the outermost [...]. */
export function parseActions(text) {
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
      if (v && Array.isArray(v.actions)) return v.actions
    } catch { /* next */ }
  }
  return []
}

const isId = (v) => Number.isSafeInteger(v) && v > 0
const str = (v, max) => typeof v === 'string' && v.length <= max
const jsonText = (v, max) => {
  const s = typeof v === 'string' ? v : JSON.stringify(v)
  if (typeof s !== 'string' || s.length > max) return null
  try { JSON.parse(s); return s } catch { return null }
}

/** Who and what belongs to this batch, from the context the driver fetched. */
export function scopeFrom(ctx) {
  const offer = ctx.offer ?? {}
  const batch = ctx.batch ?? {}
  const users = new Set()
  const items = new Set()
  const chats = new Set()
  const repliers = new Map() // userid -> replierid
  const replierIds = new Set()
  for (const it of offer.bulkitems ?? []) {
    if (isId(it?.id)) items.add(it.id)
    for (const i of it?.interest ?? []) {
      if (isId(i?.userid)) users.add(i.userid)
      if (isId(i?.chatid)) chats.add(i.chatid)
    }
  }
  for (const r of batch.repliers ?? []) {
    if (isId(r?.userid)) users.add(r.userid)
    if (isId(r?.id)) { replierIds.add(r.id); if (isId(r?.userid)) repliers.set(r.userid, r.id) }
    if (isId(r?.chatid)) chats.add(r.chatid)
  }
  const chatList = Array.isArray(ctx.chats) ? ctx.chats : (ctx.chats?.chatrooms ?? ctx.chats?.chats ?? [])
  for (const c of chatList) if (isId(c?.id)) chats.add(c.id)
  const offerer = offer.fromuser?.id ?? offer.fromuser
  if (isId(offerer)) users.delete(offerer)
  return { users, items, chats, repliers, replierIds, distances: ctx.distances_miles ?? {} }
}

/**
 * Check one action. Returns { body } with the request to send (msgid always this
 * offer's), { needsReplier: userid } when it names a person with no replier
 * record yet, or { error }.
 */
export function checkAction(a, scope, msgid) {
  if (!a || typeof a !== 'object') return { error: 'not an object' }
  const replierFor = () => {
    if (isId(a.replierid)) return scope.replierIds.has(a.replierid) ? { id: a.replierid } : { error: 'replier not in this batch' }
    if (isId(a.userid) && scope.users.has(a.userid)) {
      const id = scope.repliers.get(a.userid)
      return id ? { id } : { needs: a.userid }
    }
    return { error: 'no replier or person from this batch' }
  }
  switch (a.action) {
    case 'UpsertReplier': {
      if (!isId(a.userid) || !scope.users.has(a.userid)) return { error: 'person not in this batch' }
      const body = { action: 'UpsertReplier', msgid, userid: a.userid }
      if (a.chatid !== undefined) { if (!scope.chats.has(a.chatid)) return { error: 'chat not in this batch' }; body.chatid = a.chatid }
      if (a.state !== undefined) { if (!BRAIN_STATES.includes(a.state)) return { error: 'state not allowed' }; body.state = a.state }
      for (const k of ['collection_ok', 'transport_ok']) if (a[k] !== undefined) { if (!YES_NO.includes(a[k])) return { error: `bad ${k}` }; body[k] = a[k] }
      if (a.criteria_met !== undefined) { if (!CRITERIA.includes(a.criteria_met)) return { error: 'bad criteria_met' }; body.criteria_met = a.criteria_met }
      for (const k of ['is_connector', 'other_items_mentioned']) if (a[k] !== undefined) { if (typeof a[k] !== 'boolean') return { error: `bad ${k}` }; body[k] = a[k] }
      if (a.related_to !== undefined) { if (!scope.users.has(a.related_to)) return { error: 'related_to not in this batch' }; body.related_to = a.related_to }
      for (const k of ['escalation_reason', 'parked_reason', 'next_action']) if (a[k] !== undefined) { if (!str(a[k], 512)) return { error: `bad ${k}` }; body[k] = a[k] }
      for (const k of ['cooldown_until', 'offerer_last_message_at']) if (a[k] !== undefined) { if (!str(a[k], 32) || !/^[\d\-: T.Z+]+$/.test(a[k])) return { error: `bad ${k}` }; body[k] = a[k] }
      if (a.last_processed_chatmsgid !== undefined) { if (!isId(a.last_processed_chatmsgid)) return { error: 'bad last_processed_chatmsgid' }; body.last_processed_chatmsgid = a.last_processed_chatmsgid }
      if (a.knowledge !== undefined) { const k = jsonText(a.knowledge, 20000); if (k === null) return { error: 'bad knowledge' }; body.knowledge = k }
      // Distances come from the driver's own calculation, never from the brain.
      const d = scope.distances[String(a.userid)]
      if (typeof d === 'number' && Number.isFinite(d)) body.distance_miles = d
      return { body }
    }
    case 'SetItemState': {
      const r = replierFor()
      if (r.error) return r
      if (!isId(a.bulkitemid) || !scope.items.has(a.bulkitemid)) return { error: 'item not in this offer' }
      const body = { action: 'SetItemState', bulkitemid: a.bulkitemid }
      if (a.state !== undefined) { if (!BRAIN_STATES.includes(a.state)) return { error: 'state not allowed' }; body.state = a.state }
      for (const k of ['qty_wanted', 'qty_allocated']) if (a[k] !== undefined) { if (!Number.isSafeInteger(a[k]) || a[k] < 0 || a[k] > 100000) return { error: `bad ${k}` }; body[k] = a[k] }
      if (a.score !== undefined) { if (typeof a.score !== 'number' || a.score < 0 || a.score > 100) return { error: 'bad score' }; body.score = a.score }
      if (a.score_breakdown !== undefined) { const s = jsonText(a.score_breakdown, 5000); if (s === null) return { error: 'bad score_breakdown' }; body.score_breakdown = s }
      return r.needs ? { needsReplier: r.needs, body } : { body: { ...body, replierid: r.id } }
    }
    case 'Send': {
      if (!isId(a.userid) || !scope.users.has(a.userid)) return { error: 'person not in this batch' }
      if (typeof a.body !== 'string' || !a.body.trim() || a.body.length > 2000) return { error: 'bad body' }
      if (!SEND_KINDS.includes(a.kind)) return { error: 'bad kind' }
      // No "auto" field: every message the brain writes is marked as automated.
      return { body: { action: 'Send', msgid, userid: a.userid, body: a.body, kind: a.kind } }
    }
    case 'Proposal': {
      if (!PROPOSAL_TYPES.includes(a.type)) return { error: 'bad proposal type' }
      const r = replierFor()
      if (r.error) return r
      const body = { action: 'Proposal', msgid, type: a.type }
      if (a.bulkitemid !== undefined) { if (!scope.items.has(a.bulkitemid)) return { error: 'item not in this offer' }; body.bulkitemid = a.bulkitemid }
      if (!str(a.summary, 512) || !a.summary.trim()) return { error: 'bad summary' }
      body.summary = a.summary
      if (a.proposed_text !== undefined) { if (!str(a.proposed_text, 2000)) return { error: 'bad proposed_text' }; body.proposed_text = a.proposed_text }
      if (a.rationale !== undefined) { if (!str(a.rationale, 1024)) return { error: 'bad rationale' }; body.rationale = a.rationale }
      if (a.payload !== undefined) { const p = jsonText(a.payload, 2000); if (p === null) return { error: 'bad payload' }; body.payload = p }
      return r.needs ? { needsReplier: r.needs, body } : { body: { ...body, replierid: r.id } }
    }
    case 'EnsureBatch': {
      if (a.briefing === undefined) return { error: 'nothing to do' }
      const b = jsonText(a.briefing, 20000)
      if (b === null) return { error: 'bad briefing' }
      return { body: { action: 'EnsureBatch', msgid, briefing: b } }
    }
    default:
      return { error: `action not allowed: ${String(a.action).slice(0, 40)}` }
  }
}

function post(body) {
  if (process.env.HELPER_DRY_RUN === '1') {
    console.log(JSON.stringify(body))
    return {}
  }
  const out = execFileSync('curl', [
    '-s', '--max-time', '15', '-X', 'POST', `${process.env.APIV2}/helper?jwt=${process.env.JWT}`,
    '-H', 'Content-Type: application/json', '--data-binary', '@-',
  ], { input: JSON.stringify(body), encoding: 'utf8' })
  try { return JSON.parse(out) } catch { return {} }
}

export function applyActions(actions, ctx, msgid, send = post, log = (m) => console.error(m)) {
  const scope = scopeFrom(ctx)
  const sentTo = new Set() // one message per person per cycle
  let done = 0
  for (const a of actions.slice(0, MAX_ACTIONS)) {
    const r = checkAction(a, scope, msgid)
    if (r.error) { log(`refused ${String(a?.action).slice(0, 40)}: ${r.error}`); continue }
    if (r.body.action === 'Send') {
      if (sentTo.has(r.body.userid)) { log('refused Send: already sent to this person in this cycle'); continue }
      sentTo.add(r.body.userid)
    }
    let body = r.body
    if (r.needsReplier) {
      const res = send({ action: 'UpsertReplier', msgid, userid: r.needsReplier })
      if (!isId(res?.replierid)) { log(`refused ${a.action}: could not create a replier record`); continue }
      scope.repliers.set(r.needsReplier, res.replierid)
      scope.replierIds.add(res.replierid)
      body = { ...body, replierid: res.replierid }
    }
    const res = send(body)
    if (body.action === 'UpsertReplier' && isId(res?.replierid)) {
      scope.repliers.set(body.userid, res.replierid)
      scope.replierIds.add(res.replierid)
    }
    done++
  }
  if (actions.length > MAX_ACTIONS) log(`ignored ${actions.length - MAX_ACTIONS} actions over the limit`)
  return done
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const [ctxFile, outFile] = process.argv.slice(2)
  const msgid = Number(process.env.MSGID)
  if (!isId(msgid) || !ctxFile || !outFile) {
    console.error('usage: MSGID=... node apply-actions.mjs <context.json> <brain-output.txt>')
    process.exit(2)
  }
  let ctx = {}
  try { ctx = JSON.parse(readFileSync(ctxFile, 'utf8')) } catch { /* empty scope refuses everything */ }
  const actions = parseActions(readFileSync(outFile, 'utf8'))
  const n = applyActions(actions, ctx, msgid)
  console.error(`applied ${n} of ${actions.length} actions`)
}
