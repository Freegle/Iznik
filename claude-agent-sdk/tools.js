/**
 * Direct read-only investigation tools for the Freegle support AI.
 *
 * NO anonymisation: these return real data (the caller is an authenticated
 * moderator/support/admin). Everything here is read-only and bounded so a
 * query can't write or run away (SELECT-only guard, forced LIMIT, tight Loki
 * windows). Recipes are from the monitor-fsm / iznik-server-go/userdump.
 */

// Loki addresses a user's logs in two ways, and a query window can straddle both.
// Entries written before 2026-08-23 carry user_id as a stream label. Later ones
// carry a coarse user_bucket label plus the exact user_id as structured metadata,
// because user_id had far too many values to be a label (it was silently
// discarding entries) but structured metadata alone is not indexed and made the
// lookup ~356x more expensive. Readers therefore ask for both and merge.
//
// USER_BUCKET_COUNT must match misc.userBucketCount in iznik-server-go.
const USER_BUCKET_COUNT = 32
const userBucket = (userid) => Number(userid) % USER_BUCKET_COUNT

const { tool } = require('@anthropic-ai/claude-agent-sdk')
const { z } = require('zod')
const mysql = require('mysql2/promise')
const Database = require('better-sqlite3')
const { execFile } = require('child_process')
const util = require('util')
const fs = require('fs')
const os = require('os')
const path = require('path')
const execFileP = util.promisify(execFile)
const { mailboxesFromEnv, mailHistoryFor } = require('./mail-history')
const { createForum } = require('./forum')

const forum = createForum()

// ---------------------------------------------------------------------------
// Read-only MySQL pool.
//   Local dev : percona / root / iznik  (whole-stack DB).
//   Edge/prod : a read-only grant against a read replica, via env.
// ---------------------------------------------------------------------------
let pool
function getPool() {
  if (!pool) {
    const host = process.env.DB_HOST || 'percona'
    // No privileged fallback on a non-local host: refuse rather than silently
    // connect as root if the read-only-grant env is missing (config drift on edge).
    const isLocal = host === 'percona' || host === 'localhost' || host === '127.0.0.1'
    const user = process.env.DB_USER || (isLocal ? 'root' : null)
    const password = process.env.DB_PASSWORD != null ? process.env.DB_PASSWORD : (isLocal ? 'iznik' : null)
    if (!user || password == null) {
      throw new Error('Refusing to open DB pool: set DB_USER/DB_PASSWORD (a read-only grant) for a non-local DB host')
    }
    pool = mysql.createPool({
      host,
      port: Number(process.env.DB_PORT || 3306),
      user,
      password,
      database: process.env.DB_NAME || 'iznik',
      connectionLimit: Number(process.env.DB_POOL || 4),
      connectTimeout: 10000,
    })
  }
  return pool
}

// Read-only SQL guard. Lives in ./guard.js (no mysql2 dep) so it is unit-testable
// on the host / in CI; see guard.test.js.
const { guardSelect } = require('./guard')
const { hideLoginKeys, hideLoginKeysDeep } = require('./redact')

// opts.allowSecretNames is only for queries written here in the code; db_query never passes it.
async function dbSelect(sql, maxRows = 500, opts = {}) {
  const guarded = guardSelect(sql, maxRows, opts)
  // Fail CLOSED: take a dedicated connection and make it read-only + time-bounded
  // BEFORE running the query; if that can't be set, abort rather than run writable.
  const conn = await getPool().getConnection()
  try {
    // Two statements: SET TRANSACTION and SET <variable> are different SET
    // forms and cannot be comma-combined (syntax error on MySQL/Percona).
    await conn.query('SET SESSION TRANSACTION READ ONLY')
    await conn.query('SET SESSION max_execution_time = 15000')
    const [rows] = await conn.query(guarded)
    return rows
  } finally {
    conn.release()
  }
}

// Audit trail (the priority): who investigated whom, and with what. Structured to
// stdout (→ docker logs → Loki, queryable by `|= "SUPPORT_AUDIT"`) and appended to
// AUDIT_LOG_PATH if set (durable, e.g. a mounted volume).
function audit(entry) {
  const line = JSON.stringify({ ts: new Date().toISOString(), ...entry })
  console.log('SUPPORT_AUDIT ' + line)
  if (process.env.AUDIT_LOG_PATH) {
    try {
      fs.appendFileSync(process.env.AUDIT_LOG_PATH, line + '\n')
    } catch {}
  }
}

// ---------------------------------------------------------------------------
// Loki client (direct — no pseudonymizer proxy). Only useful against PROD,
// where user_id is populated. Prod is reached via a Windows SSH tunnel on the
// WSL default-gateway IP:3102 (see LOKI_URL). Timestamps are Unix nanoseconds.
// ---------------------------------------------------------------------------
const LOKI_URL = process.env.LOKI_URL || 'http://loki:3100'
const relToNs = (rel) => {
  const now = Date.now() * 1e6
  const m = /^(\d+)([smhd])$/.exec(String(rel || '').trim())
  if (!m) return null
  const mult = { s: 1e9, m: 60e9, h: 3600e9, d: 86400e9 }[m[2]]
  return String(BigInt(Math.round(now)) - BigInt(m[1]) * BigInt(mult))
}
const toNs = (t, dflt) => {
  if (!t) return dflt
  const rel = relToNs(t)
  if (rel) return rel
  const ms = Date.parse(t)
  return Number.isNaN(ms) ? dflt : String(BigInt(ms) * 1000000n)
}
async function lokiQuery({ query, start = '1h', end, limit = 100, metric = false }) {
  const nowNs = String(BigInt(Date.now()) * 1000000n)
  let startNs = toNs(start, relToNs('1h'))
  const endNs = toNs(end, nowNs)
  // Cap any window to 30 days so a stray "5y" can't launch a multi-year prod-Loki scan.
  const MAX_SPAN = 30n * 86400n * 1000000000n
  if (BigInt(endNs) - BigInt(startNs) > MAX_SPAN) startNs = String(BigInt(endNs) - MAX_SPAN)
  const base = metric ? '/loki/api/v1/query' : '/loki/api/v1/query_range'
  const params = new URLSearchParams({ query })
  if (metric) {
    params.set('time', endNs)
  } else {
    params.set('start', startNs)
    params.set('end', endNs)
    params.set('limit', String(Math.min(Number(limit) || 100, 1000)))
    params.set('direction', 'backward')
  }
  const res = await fetch(`${LOKI_URL}${base}?${params.toString()}`, {
    signal: AbortSignal.timeout(20000),
  })
  if (!res.ok) throw new Error(`Loki ${res.status}: ${(await res.text()).slice(0, 200)}`)
  const data = await res.json()
  if (metric) return data.data?.result || []
  const out = []
  for (const stream of data.data?.result || []) {
    // Log lines can quote a login link: hide its key before the model sees it.
    for (const [ts, line] of stream.values || []) out.push({ ts, line: hideLoginKeys(line), labels: stream.stream })
  }
  return out
}

// The unlabelled sources that carry user_id only inside the JSON line, minus
// api_headers — that source is ~67GB per 7 days on prod and dominates any scan
// that includes it (it is what made the old whole-app passes always hit the
// 20s abort and error out). user_id IS an indexed stream label on api,
// chat_reply and client, so those are covered by cheap label selectors.
const LOKI_SLIM_SOURCES = 'batch|batch_event|email|incoming_mail|vector_search'

// 3-pass user log search. Every parse/regex stage sits behind a `|=` substring
// prefilter — the JSON parser is the expensive part, and each of these values
// appears verbatim in the raw line, so only candidate lines get parsed.
async function lokiUserSearch({ userid, emails = [], window = '24h', limit = 200 }) {
  const passes = {}
  // Labelled sources: an index lookup, ~0.5s over 30d. Both eras, merged.
  passes.byUserId = await lokiQuery({
    query: `{app="freegle", user_id="${userid}"}`,
    start: window,
    limit,
  })
  // Merged into byUserId rather than kept as its own key: downstream reads
  // byUserId to discover session ids, so a separate list would silently skip
  // every entry written after the change. The two are disjoint - a stream
  // selector cannot match structured metadata - so there is nothing to dedupe.
  passes.byUserId.push(...(await lokiQuery({
    query: `{app="freegle", user_bucket="${userBucket(userid)}"} | user_id="${userid}"`,
    start: window,
    limit,
  })))
  // Slim unlabelled sources: prefilter, then the exact JSON post-filter.
  try {
    const slim = await lokiQuery({
      query: `{app="freegle", source=~"${LOKI_SLIM_SOURCES}"} |= "${userid}" | json | user_id="${userid}"`,
      start: window,
      limit,
    })
    passes.byUserId.push(...slim)
  } catch (e) {
    console.error('[lokiUserSearch] slim-source pass failed:', e.message)
  }
  passes.byEmail = []
  for (const email of emails.slice(0, 5)) {
    const esc = email.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
    try {
      const hits = await lokiQuery({
        query: `{app="freegle", source=~"${LOKI_SLIM_SOURCES}"} |= "${email.toLowerCase()}" |~ "(?i)${esc}"`,
        start: window,
        limit: Math.floor(limit / 2),
      })
      passes.byEmail.push(...hits)
    } catch (e) {
      console.error('[lokiUserSearch] email pass failed:', e.message)
    }
  }
  // Harvest session ids from api lines for the client-side pass.
  const sids = new Set()
  for (const e of passes.byUserId) {
    const m = /"session_id"\s*:\s*"([^"]+)"/.exec(e.line)
    if (m) sids.add(m[1])
  }
  passes.bySession = []
  for (const sid of Array.from(sids).slice(0, 25)) {
    try {
      // Two legs: the indexed user_id label (cheap at any window), plus the
      // anonymous pre-login streams — capped at 7d, the client source's
      // retention, beyond which there is nothing to find.
      const labelled = await lokiQuery({
        query: `{app="freegle", source="client", user_id="${userid}"} |= "${sid}" | json | session_id="${sid}"`,
        start: window,
        limit: 50,
      })
      // The user_id filter runs before | json on purpose: json would also pull a
      // user_id out of the line body, and the parsed one is renamed rather than
      // overwriting the structured-metadata value.
      const bucketed = await lokiQuery({
        query: `{app="freegle", source="client", user_bucket="${userBucket(userid)}"} |= "${sid}" | user_id="${userid}" | json | session_id="${sid}"`,
        start: window,
        limit: 50,
      })
      const anonWindow = /d$/.test(window) && parseInt(window, 10) > 7 ? '7d' : window
      const anon = await lokiQuery({
        query: `{app="freegle", source="client"} | user_id="" |= "${sid}" | json | session_id="${sid}"`,
        start: anonWindow,
        limit: 50,
      })
      passes.bySession.push(...labelled, ...bucketed, ...anon)
    } catch (e) {
      console.error('[lokiUserSearch] session pass failed:', e.message)
    }
  }
  return passes
}

// ---------------------------------------------------------------------------
// User dump — the centrepiece. ONE Go-API call returns a SQLite DB of ~69
// user-linked tables + Loki 3-pass + Sentry, secrets redacted. We save it and
// let the AI run SQL against it locally (query_dump), which is the big
// token/timeout win vs many separate queries.
// ---------------------------------------------------------------------------
const API_URL = process.env.API_URL || 'http://apiv2.localhost:8192'

// The framed dump protocol (iznik-server-go/userdump/frame.go): each frame is
// a 5-byte header (1 type byte + uint32 big-endian payload length) then the
// payload. 0x01 progress (JSON), 0x02 raw SQLite bytes, 0x03 end (JSON with
// bytes/sha256/warnings). We use framed rather than raw because the server
// flushes a frame after every collection section, so bytes keep flowing and
// the API LB's idle timeout (50s on prod HAProxy) never fires mid-build — the
// raw format goes silent for the whole build, which is exactly how big dumps
// died: HAProxy cut them at 50s, the model retried, and the retries piled
// more concurrent builds onto the server.
//
// Key mode (the support first pass, which has no moderator session): pass `key` and the dump is
// requested with the key in the X-Dump-Key header and the referral id in X-Freegle-Referral, never in the URL,
// so it cannot reach an access log. `signal` stops the fetch when the caller's deadline passes. A refused
// dump throws an error carrying `status`.
async function fetchUserDump({ userId, jwt, since = '90d', include = 'db,loki,sentry', onProgress, key, referralId, signal }) {
  const base = `${API_URL}/api/modtools/user/${userId}/dump?format=framed&include=${encodeURIComponent(include)}&since=${encodeURIComponent(since)}`
  const url = base
  const headers = { 'accept-encoding': 'identity' }
  if (!key) headers.Authorization = jwt || ''
  if (key) {
    headers['X-Dump-Key'] = key
    if (referralId) headers['X-Freegle-Referral'] = String(referralId)
  }

  // Inactivity-based abort, not a fixed overall deadline: a healthy framed
  // dump is never silent for long, while total build time legitimately varies
  // with the member's size.
  const ctrl = new AbortController()
  let idleTimer
  const armIdle = () => {
    clearTimeout(idleTimer)
    idleTimer = setTimeout(() => ctrl.abort(new Error('dump stalled: no frame for 90s')), 90000)
  }
  armIdle()
  const onCallerAbort = () => ctrl.abort(signal.reason || new Error('dump aborted'))
  if (signal) {
    if (signal.aborted) onCallerAbort()
    else signal.addEventListener('abort', onCallerAbort, { once: true })
  }

  try {
    // identity: undici advertises gzip by default, and any compression layer
    // that buffers the response would hold the heartbeat frames off the wire
    // until the build completes - exactly the LB-timeout failure the framed
    // protocol exists to prevent. The SQLite payload is worth compressing one
    // day, but only via a layer proven to flush per frame.
    const res = await fetch(url, { signal: ctrl.signal, headers })
    if (!res.ok) {
      const refused = new Error(`dump ${res.status}: ${(await res.text()).slice(0, 200)}`)
      refused.status = res.status
      throw refused
    }

    const crypto = require('crypto')
    const hash = crypto.createHash('sha256')
    const reader = res.body.getReader()
    const dataChunks = []
    let buf = Buffer.alloc(0)
    let end = null

    while (!end) {
      const { done, value } = await reader.read()
      if (done) break
      armIdle()
      buf = Buffer.concat([buf, Buffer.from(value)])
      while (buf.length >= 5) {
        const type = buf[0]
        const len = buf.readUInt32BE(1)
        if (buf.length < 5 + len) break
        // Copy the payload out so the ever-growing parse buffer can be GC'd.
        const payload = Buffer.from(buf.subarray(5, 5 + len))
        buf = buf.subarray(5 + len)
        if (type === 0x01) {
          try {
            onProgress && onProgress(JSON.parse(payload.toString()))
          } catch {}
        } else if (type === 0x02) {
          hash.update(payload)
          dataChunks.push(payload)
        } else if (type === 0x03) {
          end = JSON.parse(payload.toString())
          break
        }
      }
    }

    if (!end) throw new Error('dump stream ended without an end frame')
    const data = Buffer.concat(dataChunks)
    if (!data.length) {
      throw new Error('dump produced no data: ' + ((end.warnings || []).join('; ') || 'no warnings'))
    }
    if (end.bytes && Number(end.bytes) !== data.length) {
      throw new Error(`dump truncated: got ${data.length} of ${end.bytes} bytes`)
    }
    if (end.sha256 && hash.digest('hex') !== end.sha256) {
      throw new Error('dump checksum mismatch')
    }

    // Key-mode files get their own name so a first pass never overwrites, or unlinks, the file an
    // interactive session has cached for the same member.
    const file = path.join(os.tmpdir(), `${key ? `fp-${crypto.randomBytes(4).toString('hex')}-` : ''}dump-${userId}-${process.pid}-${data.length}.sqlite`)
    fs.writeFileSync(file, data, { mode: 0o600 }) // member PII snapshot — owner-only
    return file
  } finally {
    clearTimeout(idleTimer)
    if (signal) signal.removeEventListener('abort', onCallerAbort)
  }
}

// ---------------------------------------------------------------------------
// Cross-request dump cache. `state` is rebuilt every message, so without this a
// follow-up question re-downloads the whole (expensive: DB + Loki + ~tens of
// seconds of Sentry) snapshot each time. Keyed by member+window; swept on TTL.
// Files are the owner-only PII snapshots, so the TTL is short.
// ---------------------------------------------------------------------------
const DUMP_TTL_MS = 10 * 60 * 1000
const dumpCache = new Map() // `${userId}:${since}` -> { file, at }
function sweepDumpCache(now = Date.now()) {
  for (const [k, v] of dumpCache) {
    if (now - v.at > DUMP_TTL_MS) {
      try {
        fs.unlinkSync(v.file)
      } catch {}
      dumpCache.delete(k)
    }
  }
}
const _dumpSweep = setInterval(sweepDumpCache, 60 * 1000)
if (_dumpSweep.unref) _dumpSweep.unref()

// Downloads under way, one per member and window, so a dump started when the member was picked
// (prefetchDump) is joined rather than fetched a second time. key -> { promise, listeners }
const dumpDownloads = new Map()

function dumpDownloading(userId, since = '90d') {
  return dumpDownloads.has(`${userId}:${since}`)
}

// The cached dump for this member and window while it is still fresh, else null.
function freshDump(userId, since = '90d') {
  const cached = dumpCache.get(`${userId}:${since}`)
  return cached && fs.existsSync(cached.file) && Date.now() - cached.at < DUMP_TTL_MS ? cached : null
}

/**
 * The member's dump for a volunteer: the cached one while it is fresh, else the download already under way
 * for that member, else a new one. onProgress gets the framed progress of whichever download is used.
 *
 * @returns {Promise<{file: string, at: number, reused: boolean}>} reused is true for a cached dump.
 */
async function sharedDump({ userId, jwt, since = '90d', onProgress, fetchDump = fetchUserDump }) {
  const key = `${userId}:${since}`
  const cached = freshDump(userId, since)
  if (cached) return { file: cached.file, at: cached.at, reused: true }
  let download = dumpDownloads.get(key)
  if (!download) {
    const listeners = new Set()
    const tellAll = (pr) => {
      for (const listener of listeners) {
        try {
          listener(pr)
        } catch (_) {
          // One caller's progress display must not stop the download for the others.
        }
      }
    }
    const promise = fetchDump({ userId, jwt, since, onProgress: tellAll })
      .then((file) => {
        const old = dumpCache.get(key)
        if (old && old.file !== file) {
          try {
            fs.unlinkSync(old.file)
          } catch {}
        }
        const at = Date.now()
        dumpCache.set(key, { file, at })
        return { file, at }
      })
      .finally(() => dumpDownloads.delete(key))
    download = { promise, listeners }
    dumpDownloads.set(key, download)
  }
  if (onProgress) download.listeners.add(onProgress)
  try {
    const { file, at } = await download.promise
    return { file, at, reused: false }
  } finally {
    if (onProgress) download.listeners.delete(onProgress)
  }
}

/**
 * Start downloading the member's dump as soon as a volunteer picks them, so it is ready, or nearly, when the
 * question arrives: the first thing nearly every investigation does is fetch it, and a big member's takes
 * minutes. Best effort: a failure is logged and the investigation fetches it as before. Never throws.
 *
 * @returns {Promise<boolean>} whether the dump is now cached.
 */
async function prefetchDump({ userId, jwt, since = '90d', fetchDump } = {}) {
  if (!userId) return false
  try {
    await sharedDump({ userId, jwt, since, fetchDump })
    return true
  } catch (e) {
    console.error(`[Prefetch] dump for user ${userId} failed: ${e.message}`)
    return false
  }
}

// ---------------------------------------------------------------------------
// Tool factory. Each request builds tools bound to that caller's JWT + the
// member they picked. The user dump is cached across requests (see dumpCache).
// ---------------------------------------------------------------------------
function buildTools(ctx) {
  // ctx: { jwt, userId (selected member or 0), progress }, plus for the first pass, which has no login:
  // { dumpKey, referralId, signal, onDumpRefused } so the dump is fetched with the key, stops at its
  // deadline, and a refused key or a held export is reported rather than worked around.
  const state = { dumpFile: null, privateDumps: {} }
  const p = ctx.progress || (() => {})
  const text = (obj) => ({ content: [{ type: 'text', text: typeof obj === 'string' ? obj : JSON.stringify(obj) }] })
  const err = (msg) => ({ content: [{ type: 'text', text: `ERROR: ${msg}` }], isError: true })

  const identify_user = tool(
    'identify_user',
    'Resolve a member from an email, part of an email, a phone number, user id, or name. Returns the user id, ' +
      'ALL their email addresses (including any Apple private-relay @privaterelay.appleid.com addresses), login ' +
      'methods, and account status. Use this first when the member is given by email/name rather than id. When ' +
      'several members match part of an email or a phone number, it lists them instead.',
    {
      email: z.string().optional().describe('Email address (checks users_emails, not users)'),
      email_part: z
        .string()
        .optional()
        .describe('Part of an email address, at least 4 characters, when only part is known or it may be mistyped'),
      phone: z.string().optional().describe('Phone number in any format; matched on its last 10 digits'),
      userid: z.number().optional().describe('Numeric user id'),
      name: z.string().optional().describe('Display name (fuzzy)'),
    },
    async (a) => {
      try {
        // A LIKE pattern from the member's text: % and _ in it are literal characters.
        const likeLiteral = (s) => String(s).replace(/[\\%_]/g, '\\$&')
        let id = a.userid
        if (!id && a.email) {
          const r = await dbSelect(
            `SELECT u.id FROM users u JOIN users_emails ue ON ue.userid=u.id
             WHERE ue.email=${getPool().escape(a.email)} AND u.deleted IS NULL LIMIT 1`
          )
          id = r[0]?.id
        }
        if (!id && a.email_part) {
          const part = String(a.email_part).trim()
          if (part.length < 4) return err('email_part needs at least 4 characters')
          const r = await dbSelect(
            `SELECT u.id, ue.email FROM users u JOIN users_emails ue ON ue.userid=u.id
             WHERE ue.email LIKE ${getPool().escape('%' + likeLiteral(part) + '%')} AND u.deleted IS NULL
             ORDER BY u.lastaccess DESC LIMIT 10`
          )
          if (new Set(r.map((x) => x.id)).size === 1) id = r[0].id
          else if (r.length > 1) return text({ ambiguous: r })
        }
        if (!id && a.phone) {
          // Stored as entered for SMS, e.g. +447700900123 or 07700900123: the last 10 digits are the same.
          const digits = String(a.phone).replace(/\D/g, '')
          if (digits.length < 9) return err('phone needs at least 9 digits')
          const r = await dbSelect(
            `SELECT u.id, up.number FROM users u JOIN users_phones up ON up.userid=u.id
             WHERE up.number LIKE ${getPool().escape('%' + digits.slice(-10))} AND u.deleted IS NULL
             ORDER BY u.lastaccess DESC LIMIT 10`
          )
          if (new Set(r.map((x) => x.id)).size === 1) id = r[0].id
          else if (r.length > 1) return text({ ambiguous: r })
        }
        if (!id && a.name) {
          const r = await dbSelect(
            `SELECT id FROM users WHERE fullname LIKE ${getPool().escape('%' + a.name + '%')}
             AND deleted IS NULL ORDER BY lastaccess DESC LIMIT 5`
          )
          if (r.length === 1) id = r[0].id
          else if (r.length > 1) return text({ ambiguous: r })
        }
        if (!id) return err('No user found for those identifiers')
        const [profile, emails, logins] = await Promise.all([
          dbSelect(`SELECT id, fullname, TIMESTAMPDIFF(DAY,added,NOW()) age_days, lastaccess, bouncing,
                    deleted IS NOT NULL AS in_limbo, forgotten IS NOT NULL AS purged FROM users WHERE id=${id}`),
          dbSelect(`SELECT email, preferred, validated IS NOT NULL AS confirmed, bounced,
                    email LIKE '%@privaterelay.appleid.com' AS apple_relay FROM users_emails WHERE userid=${id}`),
          // Names the secret table and column but returns only whether a password exists.
          dbSelect(`SELECT type, credentials IS NOT NULL AS has_password, lastaccess FROM users_logins WHERE userid=${id}`, 500, {
            allowSecretNames: true,
          }),
        ])
        return text({ userid: id, profile: profile[0], emails, logins })
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const get_user_dump = tool(
    'get_user_dump',
    'Download a full read-only snapshot of a member as a local SQLite database: ~69 user-linked tables ' +
      '(profile, messages, BOTH sides of every chat, memberships, emails, bounces, spam flags, push tokens, ' +
      'email logs, mod logs) PLUS their Loki logs and Sentry issues, secrets redacted. This is usually the best ' +
      'first move — then use query_dump to run SQL against it (cheap, no timeouts) instead of many small queries.',
    {
      userid: z.number().optional().describe('Member id; defaults to the selected member'),
      since: z.string().optional().describe('History window, e.g. 30d, 90d (default 90d)'),
    },
    async (a) => {
      try {
        const id = a.userid || ctx.userId
        if (!id) return err('No member selected/provided')
        // The first pass (key, no login) may read only the member in its case: the key would otherwise
        // open any member's dump.
        if (!ctx.jwt && ctx.dumpKey && id !== ctx.userId) return err('In this run get_user_dump may only look at the member in the case')
        const since = a.since || '90d'
        // Audit every access, even a cache hit — the trail must stay complete.
        audit({ mod: ctx.modId, modEmail: ctx.modEmail, target: id, tool: 'get_user_dump', since })
        // The first pass fetches with its key, not a person's login. Its dump is private to the run:
        // never put in or taken from the shared cache (a volunteer's own lookup must go through their
        // login), reused if asked for twice, and deleted by cleanup() when the run ends.
        const keyMode = !ctx.jwt && !!ctx.dumpKey
        if (keyMode && state.privateDumps[`${id}:${since}`]) {
          state.dumpFile = state.privateDumps[`${id}:${since}`]
          state.dumpCached = false
        } else if (keyMode) {
          p('tool', `Downloading full snapshot for user ${id}…`)
          let file
          try {
            file = await fetchUserDump({ userId: id, key: ctx.dumpKey, referralId: ctx.referralId, signal: ctx.signal, since })
          } catch (e) {
            // A refused key or a held export is not something to work around: the first pass stops.
            if (e && [401, 403, 409].includes(e.status) && ctx.onDumpRefused) ctx.onDumpRefused(e.status)
            throw e
          }
          state.privateDumps[`${id}:${since}`] = file
          state.dumpFile = file
          state.dumpCached = false
        }
        if (!keyMode) {
          const cached = freshDump(id, since)
          if (cached) p('tool', `Reusing snapshot for user ${id} (built ${Math.round((Date.now() - cached.at) / 1000)}s ago)…`)
          else if (dumpDownloading(id, since)) p('tool', `Snapshot for user ${id} is already downloading…`)
          else p('tool', `Downloading full snapshot for user ${id}…`)
          // Structured progress for the UI's progress bar: forward the framed
          // per-section updates (throttled to ~1/s), and let heartbeats
          // refresh elapsed time so a slow section still visibly ticks. A big
          // member's snapshot takes minutes - a silent wait reads as broken.
          let lastEmit = 0
          let lastPct = 0
          let lastSection = ''
          const onProgress = (pr) => {
            if (pr.section) lastSection = pr.section
            if (typeof pr.percent === 'number' && pr.percent > lastPct) lastPct = pr.percent
            const now = Date.now()
            if (now - lastEmit < 1000) return
            lastEmit = now
            p('progress', {
              tool: 'get_user_dump',
              percent: Math.round(lastPct),
              section: lastSection,
              elapsedMs: pr.elapsed_ms || 0,
              etaMs: pr.eta_ms > 1000 ? pr.eta_ms : null,
            })
          }
          const got = await sharedDump({ userId: id, jwt: ctx.jwt, since, onProgress })
          if (!got.reused) p('progress', { tool: 'get_user_dump', percent: 100, section: 'complete', done: true })
          state.dumpFile = got.file
          state.dumpCached = true
        }
        const db = new Database(state.dumpFile, { readonly: true })
        const tables = db
          .prepare("SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")
          .all()
          .map((r) => r.name)
        db.close()
        return text({ ok: true, tables, hint: 'Use query_dump with SQL against these tables.' })
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const query_dump = tool(
    'query_dump',
    'Run a read-only SQL SELECT against the downloaded user-dump SQLite (call get_user_dump first). ' +
      'Cheap and fast — prefer this over live DB/Loki queries once the dump is loaded.',
    { sql: z.string().describe('A single SELECT statement') },
    async (a) => {
      try {
        if (!state.dumpFile) return err('No dump loaded — call get_user_dump first')
        audit({ mod: ctx.modId, target: ctx.userId, tool: 'query_dump', sql: a.sql })
        const guarded = guardSelect(a.sql, 500, { dialect: 'sqlite' })
        const db = new Database(state.dumpFile, { readonly: true })
        const rows = db.prepare(guarded).all()
        db.close()
        return text({ rowCount: rows.length, rows: hideLoginKeysDeep(rows.slice(0, 200)) })
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const db_query = tool(
    'db_query',
    'Run a read-only SQL SELECT against the LIVE Freegle database (real values, no anonymisation). ' +
      'SELECT/WITH only, auto-LIMITed. Email lives in users_emails (JOIN it), not users. For a full member ' +
      'picture prefer get_user_dump. Use this for cross-user/aggregate questions the dump can\'t answer.',
    { sql: z.string().describe('A single SELECT statement') },
    async (a) => {
      try {
        audit({ mod: ctx.modId, modEmail: ctx.modEmail, target: ctx.userId, tool: 'db_query', sql: a.sql })
        p('tool', `DB: ${a.sql.slice(0, 80)}`)
        const rows = await dbSelect(a.sql, 500)
        return text({ rowCount: rows.length, rows: hideLoginKeysDeep(rows.slice(0, 200)) })
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const loki_search = tool(
    'loki_search',
    'Search production logs (Loki). Two modes: (1) a raw LogQL "query", or (2) "userid" for the canonical ' +
      '3-pass user search (by user_id JSON field, by each email as text, and by client session ids). ' +
      'Keep windows tight (5–30m) for text/json filters to avoid timeouts; use metric:true for counts. ' +
      'Only useful against prod (local Loki has null user_id).',
    {
      userid: z.number().optional().describe('Run the 3-pass search for this member'),
      emails: z.array(z.string()).optional().describe('Emails to text-search in pass 2'),
      query: z.string().optional().describe('Raw LogQL, e.g. {app="freegle"} | json | trace_id="…"'),
      window: z.string().optional().describe('Time window, e.g. 15m, 24h (default 24h)'),
      metric: z.boolean().optional().describe('Instant metric query (counts) instead of log lines'),
      limit: z.number().optional(),
    },
    async (a) => {
      try {
        if (a.userid) {
          p('tool', `Loki 3-pass for user ${a.userid}…`)
          const r = await lokiUserSearch({
            userid: a.userid,
            emails: a.emails || [],
            window: a.window || '24h',
            limit: a.limit || 200,
          })
          return text({
            byUserId: r.byUserId.slice(0, 80).map((e) => e.line),
            byEmail: r.byEmail.slice(0, 40).map((e) => e.line),
            bySession: r.bySession.slice(0, 40).map((e) => e.line),
          })
        }
        if (a.query) {
          p('tool', `Loki: ${a.query.slice(0, 80)}`)
          const r = await lokiQuery({
            query: a.query,
            start: a.window || '1h',
            limit: a.limit || 100,
            metric: !!a.metric,
          })
          return text(a.metric ? r : r.slice(0, 100).map((e) => e.line))
        }
        return err('Provide either userid (3-pass) or query (raw LogQL)')
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const git_fixed_already = tool(
    'git_fixed_already',
    'Check the code history for a fix/regression around a report date (date-aware). Returns commits touching ' +
      'a path since ~2 weeks before the date. Reason over the subjects: a commit BEFORE the report date can be ' +
      'cited as "already known/fixed"; ON/AFTER it is only "a fix has since shipped", never "we already knew".',
    {
      path: z.string().describe('Suspect file or directory, e.g. iznik-nuxt3/components/Foo.vue'),
      reportDate: z.string().describe('Date the issue was reported (YYYY-MM-DD)'),
    },
    async (a) => {
      try {
        const d = new Date(a.reportDate)
        if (Number.isNaN(d.getTime())) return err('Bad reportDate')
        d.setDate(d.getDate() - 14)
        const since = d.toISOString().slice(0, 10)
        const repo = process.env.CODEBASE_DIR || '/app/codebase/iznik-nuxt3'
        const { stdout } = await execFileP(
          'git',
          ['-C', repo, 'log', '--oneline', `--since=${since}`, '--', a.path],
          { timeout: 15000 }
        )
        return text({ since, commits: stdout.trim().split('\n').filter(Boolean).slice(0, 40) })
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const sentry_search = tool(
    'sentry_search',
    'Search Sentry for real errors — a usual place the truth behind "oh dear something went wrong" lives. ' +
      'Query a project (nuxt3 = frontend/SSR, go = Go API, capacitor = the mobile app, modtools) with a Sentry ' +
      'search: "is:unresolved", a message substring, "trace_id:<id>", "source:error-page-mount" (the Nuxt full-page ' +
      'error boundary), or "user.id:<n>". Set statsPeriod for older cases. CAVEAT: Sentry only captures THROWN ' +
      'exceptions — a slow-query timeout, a silent no-op or a blank page leaves nothing here, so an empty result ' +
      'does NOT mean nothing happened (fall back to loki_search / code_history_search).',
    {
      project: z.enum(['nuxt3', 'go', 'capacitor', 'modtools']).describe('nuxt3=frontend/SSR, go=Go API, capacitor=mobile app, modtools'),
      query: z
        .string()
        .optional()
        .describe('Sentry search, e.g. is:unresolved, trace_id:<id>, source:error-page-mount, user.id:<n>, or a message substring'),
      statsPeriod: z.string().optional().describe('Lookback window, e.g. 24h, 14d, 90d (default 14d; Sentry retention caps how far back)'),
      limit: z.number().optional(),
    },
    async (a) => {
      try {
        const token = process.env.SENTRY_AUTH_TOKEN
        if (!token) return err('SENTRY_AUTH_TOKEN not configured')
        const org = process.env.SENTRY_ORG_SLUG || 'freegle'
        const q = a.query || 'is:unresolved'
        p('tool', `Sentry ${a.project}: ${q.slice(0, 60)}`)
        const url =
          `https://sentry.io/api/0/projects/${org}/${a.project}/issues/` +
          `?query=${encodeURIComponent(q)}&sort=date&statsPeriod=${encodeURIComponent(a.statsPeriod || '14d')}` +
          `&limit=${Math.min(a.limit || 10, 25)}`
        const res = await fetch(url, {
          headers: { Authorization: `Bearer ${token}` },
          signal: AbortSignal.timeout(20000),
        })
        if (!res.ok) return err(`Sentry ${res.status}: ${(await res.text()).slice(0, 200)}`)
        const issues = await res.json()
        return text(
          (Array.isArray(issues) ? issues : []).map((i) => ({
            id: i.id,
            title: i.title,
            culprit: i.culprit,
            level: i.level,
            // WHOLE-ISSUE totals across ALL users, NOT the queried member. Named
            // explicitly so a per-user view never presents them as the member's
            // own event/user counts.
            totalEventsAllUsers: i.count,
            totalUsersAffected: i.userCount,
            lastSeen: i.lastSeen,
            permalink: i.permalink,
          }))
        )
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const discourse_search = tool(
    'discourse_search',
    'Search the Freegle volunteer forum (Discourse) where mods/members report bugs. Real fixes often cite a ' +
      'Discourse topic number that never appears in a support email, so this is how you find the original report, ' +
      'the discussion, and any reply. Supports Discourse search syntax (keywords, @username, #category, in:first).',
    {
      query: z.string().describe('e.g. "blank browse", "photo upload", "@Neville_Reid rippling", "waiting to send"'),
      limit: z.number().optional(),
    },
    async (a) => {
      try {
        p('tool', `discourse_search ${a.query.slice(0, 60)}`)
        return text(await forum.search(a.query, a.limit || 10))
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const discourse_topic = tool(
    'discourse_topic',
    'Read one topic on the volunteer forum: who wrote what, and when. Give the link from the question or the ' +
      'id from discourse_search. A long topic is read around the post you name, or from the start and at the end ' +
      'when you name none; `shown` says which posts you were given. Pictures are not included.',
    {
      topic: z.string().describe('A forum link such as https://discourse.ilovefreegle.org/t/10398/9, or a topic id'),
      post: z.number().optional().describe('A post number to read around. A number in the link does the same.'),
    },
    async (a) => {
      try {
        p('tool', `discourse_topic ${String(a.topic).slice(0, 80)}`)
        audit({ mod: ctx.modId, modEmail: ctx.modEmail, target: ctx.userId, tool: 'discourse_topic', topic: String(a.topic).slice(0, 200) })
        return text(await forum.topic(a.topic, a.post || null))
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const code_history_search = tool(
    'code_history_search',
    'Search the FULL git history (all branches) for commits whose message matches a symptom — the ' +
      '"diff against the eventual fix" shortcut, which repeatedly beat live guesswork in testing. A commit that ' +
      'fixes/describes the exact symptom points straight at the root cause. Pass a keyword to list commits, or a ' +
      'sha to read that commit (message, files, truncated diff).',
    {
      keyword: z.string().optional().describe('Symptom keyword(s), e.g. "blank browse", "out of office", "waiting to send"'),
      sha: z.string().optional().describe('A commit sha to show'),
      repo: z.string().optional().describe('subdir: iznik-nuxt3 (default), iznik-server-go, iznik-batch'),
    },
    async (a) => {
      try {
        const root = process.env.CODEBASE_DIR || '/app/codebase'
        const REPOS = ['iznik-nuxt3', 'iznik-server-go', 'iznik-batch']
        const repo = a.repo || 'iznik-nuxt3'
        if (!REPOS.includes(repo)) return err('repo must be one of: ' + REPOS.join(', '))
        const dir = `${root}/${repo}`
        if (a.sha) {
          // Only a commit id, and after --end-of-options, so git never reads it as an option.
          if (!/^[0-9a-f]{7,40}$/i.test(a.sha)) return err('sha must be a commit id of 7 to 40 hex characters')
          const { stdout } = await execFileP(
            'git',
            ['-C', dir, 'show', '--stat', '--format=%H%n%an %ad%n%s%n%n%b', '--end-of-options', a.sha],
            { timeout: 15000, maxBuffer: 2 * 1024 * 1024 }
          )
          return text(stdout.slice(0, 7000))
        }
        if (!a.keyword) return err('Provide keyword or sha')
        const { stdout } = await execFileP(
          'git',
          ['-C', dir, 'log', '--all', '--oneline', '-i', `--grep=${a.keyword}`, '-40'],
          { timeout: 15000 }
        )
        return text({ commits: stdout.trim().split('\n').filter(Boolean) })
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  const support_mail_history = tool(
    'support_mail_history',
    'Past mail between a member and the support@ and info@ mailboxes, two years back, newest first: date, ' +
      'mailbox, direction (in = from the member, out = to them), subject and a short excerpt of the new text. ' +
      "Matched on the member's own email addresses. Use it to see whether they have written in before, about " +
      'what, and what they were told.',
    { userid: z.number().optional().describe('Member id; defaults to the selected member') },
    async (a) => {
      try {
        const id = a.userid || ctx.userId
        if (!id) return err('No member selected/provided')
        // The first pass may read only the member in its case, as with get_user_dump.
        if (!ctx.jwt && ctx.dumpKey && id !== ctx.userId) return err('In this run support_mail_history may only look at the member in the case')
        audit({ mod: ctx.modId, modEmail: ctx.modEmail, target: id, tool: 'support_mail_history' })
        p('tool', `Reading past mail with support and info for user ${id}…`)
        return text(await mailHistoryFor(id, { signal: ctx.signal }))
      } catch (e) {
        return err(e.message)
      }
    },
    { annotations: { readOnlyHint: true } }
  )

  // The mail tool is offered only where the mailbox passwords are set, so a run never spends a step on it
  // for nothing.
  const withMail = mailboxesFromEnv().length > 0
  // Topics are opened only for a person who is asking. The first pass on a referral runs by itself.
  const withTopics = Boolean(ctx.jwt)

  return {
    tools: [
      identify_user, get_user_dump, query_dump, db_query, loki_search, sentry_search,
      discourse_search, code_history_search, git_fixed_already,
      ...(withTopics ? [discourse_topic] : []),
      ...(withMail ? [support_mail_history] : []),
    ],
    names: [
      'identify_user',
      'get_user_dump',
      'query_dump',
      'db_query',
      'loki_search',
      'sentry_search',
      'discourse_search',
      'code_history_search',
      'git_fixed_already',
      ...(withTopics ? ['discourse_topic'] : []),
      ...(withMail ? ['support_mail_history'] : []),
    ],
    cleanup() {
      // Cached dumps are owned by dumpCache (swept on TTL) so a follow-up
      // question can reuse them; only delete a one-off, uncached file, and
      // every private dump the first pass fetched.
      const files = new Set(Object.values(state.privateDumps))
      if (state.dumpFile && !state.dumpCached) files.add(state.dumpFile)
      for (const file of files) {
        try {
          fs.unlinkSync(file)
        } catch {}
      }
    },
  }
}

module.exports = { buildTools, getPool, lokiQuery, dbSelect, guardSelect, audit, fetchUserDump, sharedDump, prefetchDump, dumpDownloading }
