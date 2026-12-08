/**
 * Freegle Claude Agent Server
 *
 * HTTP server that bridges ModTools browser with Claude Agent SDK.
 * Uses HTTP polling for compatibility (not WebSocket).
 * The agent has codebase access for system knowledge, but requests
 * fact queries from the browser to get user data (privacy-preserving).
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

const express = require('express')
const cors = require('cors')
const { v4: uuidv4 } = require('uuid')
const { execSync } = require('child_process')
const fs = require('fs')
const path = require('path')
const { preferSubscriptionToken } = require('./auth')
const { syncCodebase } = require('./codebase')
const { sessionExists, pruneSessions } = require('./sessions')

// Where the agent's checkout of the monorepo lives. Matches the default in tools.js and
// support-agent.js, which read the same override.
const CODEBASE_DIR = process.env.CODEBASE_DIR || '/app/codebase'
// agent.js kept for searchCodebase utility but runAgent/warmupSession no longer used

const app = express()
// The /internal routes take bodies well over the default 100kb (hundreds of member answers or
// problems), so they get their own larger limit below and are skipped here. Without that the default
// parser would answer 413 before they ran.
const defaultJson = express.json()
// Questions and referrals can carry screenshots (base64), so they too get their own route-level limit.
const BIG_BODY_PATHS = ['/api/log-analysis', '/api/refer-to-geeks']
app.use((req, res, next) =>
  req.path.startsWith('/internal/') || BIG_BODY_PATHS.includes(req.path) ? next() : defaultJson(req, res, next)
)

// CORS: allow ModTools origins only. Dev uses *.localhost (traefik); prod/edge
// lists its ModTools origin in ALLOWED_ORIGINS (comma-separated). Requests with
// no Origin header (non-browser / same-origin) are allowed — the real access
// control is the Support/Admin JWT gate on /api/log-analysis, not CORS.
const ALLOWED_ORIGINS = (process.env.ALLOWED_ORIGINS || '')
  .split(',')
  .map((s) => s.trim())
  .filter(Boolean)
function corsOrigin(origin, cb) {
  if (!origin) return cb(null, true)
  try {
    const host = new URL(origin).hostname
    if (host === 'localhost' || host.endsWith('.localhost')) return cb(null, true)
  } catch (_) {
    /* malformed origin -> fall through to deny */
  }
  return cb(null, ALLOWED_ORIGINS.includes(origin))
}
app.use(cors({
  origin: corsOrigin,
  credentials: true,
  methods: ['GET', 'POST', 'OPTIONS'],
  allowedHeaders: ['Content-Type', 'Authorization', 'sentry-trace', 'baggage'],
}))

// Session timeout (5 minutes) - for cleanup
const SESSION_TIMEOUT = 5 * 60 * 1000

// Track auth and codebase status
let authStatus = { valid: false, checked: false, message: 'Not checked yet' }
let lastCodeUpdate = null
let codebaseStatus = { present: false, action: 'not-synced-yet', error: null }

/**
 * Check if Anthropic API key is configured.
 */
function checkAuth() {
  if (process.env.ANTHROPIC_API_KEY) {
    authStatus = { valid: true, checked: true, message: 'Anthropic API key configured (api mode).' }
    return
  }
  if (process.env.CLAUDE_CODE_OAUTH_TOKEN) {
    authStatus = { valid: true, checked: true, message: 'Claude subscription token configured (claude setup-token).' }
    return
  }
  authStatus = {
    valid: false,
    checked: true,
    message: 'No ANTHROPIC_API_KEY or CLAUDE_CODE_OAUTH_TOKEN set (or mount a ~/.claude session).',
  }
}

/**
 * Bring the agent's checkout of the monorepo up to date, cloning it first if this container has
 * never had one. Its subdirs are iznik-nuxt3/, iznik-server-go/, ... at /app/codebase/<name>.
 *
 * The clone lives here rather than in the Dockerfile so that building the image needs no network:
 * see codebase.js.
 */
function updateCodebase() {
  codebaseStatus = syncCodebase({
    dir: CODEBASE_DIR,
    run: (cmd, opts) => execSync(cmd, opts),
    exists: (p) => fs.existsSync(p),
  })

  if (codebaseStatus.error) {
    console.error(`Codebase ${codebaseStatus.action}: ${codebaseStatus.error}`)
  } else {
    console.log(`Codebase ${codebaseStatus.action}: ${CODEBASE_DIR}`)
  }

  lastCodeUpdate = new Date().toISOString()
  console.log(`Codebase update completed at ${lastCodeUpdate}`)
}

// Make the subscription token win over a stray ANTHROPIC_API_KEY, so query() authenticates
// with the Claude subscription (from `claude setup-token`) rather than metered API billing.
// The SDK/CLI bills the API whenever the key is set, so we remove it here (see auth.js).
if (preferSubscriptionToken()) {
  console.log('Claude auth: CLAUDE_CODE_OAUTH_TOKEN present - ignoring ANTHROPIC_API_KEY so the subscription is used.')
}

// Check auth on startup
checkAuth()
console.log(`Auth status: ${authStatus.message}`)

// Update codebase on startup
updateCodebase()

// Update codebase every 30 minutes
setInterval(updateCodebase, 30 * 60 * 1000)

// Saved sessions are kept on a volume across restarts, but only for a day (see sessions.js).
function pruneOldSessions() {
  const removed = pruneSessions()
  if (removed) console.log(`[Sessions] removed ${removed} saved sessions older than a day`)
}
pruneOldSessions()
setInterval(pruneOldSessions, 60 * 60 * 1000)

// Health check endpoint with auth status
app.get('/health', (req, res) => {
  res.json({
    status: 'ok',
    service: 'freegle-ai-support-helper',
    auth: authStatus,
    lastCodeUpdate,
    // The agent answers from the code, so "is there a checkout" is a health question. A clone
    // that could not reach github.com leaves a container that runs but cannot search.
    codebase: codebaseStatus,
  })
})

/**
 * Log analysis endpoint - uses Claude Agent SDK with pseudonymized queries.
 * POST /api/log-analysis
 * Body: { query: string, userId?: number, claudeSessionId?: string, sanitizerSessionId?: string }
 * Returns: { analysis: string, costUsd: number, usage: object, claudeSessionId: string, isNewSession: boolean }
 */
const { runSupportQuery, driverMode } = require('./support-agent')
const { verifyModerator } = require('./auth')
const { validateImages, MAX_REFERRAL_IMAGES } = require('./images')

// Up to 5 screenshots of 4MB (12MB together) as base64 is about 16MB.
app.post('/api/log-analysis', express.json({ limit: '20mb' }), async (req, res) => {
  // Authenticate the caller as a Freegle moderator/support/admin. This endpoint
  // analyses production logs and incurs Anthropic API cost, so it must not be
  // open to unauthenticated callers — having ANTHROPIC_API_KEY set on the
  // server is not authorisation. Identity + role are resolved by the Go API.
  const mod = await verifyModerator(req)
  if (!mod) {
    return res.status(403).json({
      error: 'FORBIDDEN',
      message: 'Support or Admin authentication required.',
    })
  }

  checkAuth()

  // Auth for Claude: 'api' mode needs ANTHROPIC_API_KEY; 'session' mode uses a
  // mounted ~/.claude (Max subscription) and needs no key.
  if (driverMode() === 'api' && !authStatus.valid) {
    return res.status(503).json({
      error: 'AUTH_NOT_CONFIGURED',
      message: authStatus.message,
    })
  }

  const { query, userId, claudeSessionId } = req.body
  const { images, error: imageError } = validateImages(req.body.images)
  if (imageError) {
    return res.status(400).json({ error: 'BAD_IMAGES', message: imageError })
  }
  // The caller's JWT is used for get_user_dump against the Go API. Header only —
  // never accept it as a URL query param (which would leak into access logs).
  const jwt = (req.headers.authorization || '').replace(/^Bearer\s+/i, '').trim()

  if (!query) {
    return res.status(400).json({ error: 'Query is required' })
  }

  // A follow-up whose session is gone (older than a day, or saved before sessions were kept on a volume)
  // would only fail inside the run. Say so before starting, in the form the page already handles: it drops
  // the old session and asks for the question again.
  if (claudeSessionId && !sessionExists(claudeSessionId)) {
    console.log(`[LogAnalysis] Session ${String(claudeSessionId).slice(0, 40)} has expired`)
    return res.status(410).json({
      error: 'SESSION_EXPIRED',
      message: 'That chat can no longer be continued. Ask the question again to start a new one.',
    })
  }

  console.log(`[LogAnalysis] ${claudeSessionId ? 'Continuing' : 'New'}: ${query.substring(0, 80)}`)

  // If client accepts SSE, stream progress events
  const wantsStream = req.headers.accept?.includes('text/event-stream')

  if (wantsStream) {
    res.setHeader('Content-Type', 'text/event-stream')
    res.setHeader('Cache-Control', 'no-cache')
    res.setHeader('Connection', 'keep-alive')
    res.flushHeaders()

    try {
      const result = await runSupportQuery({
        query,
        userId: userId || 0,
        jwt,
        agentSessionId: claudeSessionId,
        modId: mod.id,
        modEmail: mod.email,
        images,
        onProgress: (type, message) => {
          res.write(`data: ${JSON.stringify({ type, message })}\n\n`)
        },
      })
      res.write(`data: ${JSON.stringify({ type: 'result', ...result })}\n\n`)
      res.end()
    } catch (error) {
      console.error('[LogAnalysis] Stream error:', error)
      res.write(`data: ${JSON.stringify({ type: 'error', message: error.message })}\n\n`)
      res.end()
    }
    return
  }

  // Non-streaming fallback
  try {
    const result = await runSupportQuery({ query, userId: userId || 0, jwt, agentSessionId: claudeSessionId, modId: mod.id, modEmail: mod.email, images })
    res.json(result)
  } catch (error) {
    console.error('[LogAnalysis] Error:', error)

    if (error.status === 401 || error.message?.includes('authentication')) {
      return res.status(401).json({
        error: 'AUTH_EXPIRED',
        message: 'Claude API authentication failed',
      })
    }

    return res.status(500).json({
      error: 'ANALYSIS_FAILED',
      message: error.message || 'Unknown error',
    })
  }
})

// ---------------------------------------------------------------------------
// Device summary — a deterministic (no-AI) view of the member's recent devices,
// shown as soon as a user is selected. Reads `session_start` events (viewport/
// screen/DPR/user-agent) straight from PRODUCTION Loki over the tunnel (see
// SUPPORT_LOKI_URL). user_id is an indexed Loki label, so this is one cheap,
// targeted query — NOT the full user dump, whose email/session passes do
// full-text scans that time out against prod. No Anthropic cost; Support/Admin-
// gated and audited.
// ---------------------------------------------------------------------------
const { lokiQuery, audit, fetchUserDump, prefetchDump } = require('./tools')
const { parseSessionStart, dedupeSessions, buildDeviceSummary } = require('./device-summary')

// The deployed web/app version to compare a member's loaded version against, so
// we can flag "needs a refresh". Read from the cloned frontend config (kept
// current by updateCodebase). Best-effort — null just leaves freshness unknown.
function currentMobileVersion() {
  try {
    const cfg = fs.readFileSync('/app/codebase/iznik-nuxt3/config.js', 'utf8')
    const m = /MOBILE_VERSION:\s*['"]([^'"]+)['"]/.exec(cfg)
    return m ? m[1] : null
  } catch (_) {
    return null
  }
}

// Start fetching the member's dump as soon as the volunteer picks them, so it is ready, or nearly, when
// they ask (see prefetchDump). The answer does not wait for the download.
app.post('/api/prefetch-dump', express.json({ limit: '1kb' }), async (req, res) => {
  const mod = await verifyModerator(req)
  if (!mod) {
    return res.status(403).json({ error: 'FORBIDDEN', message: 'Support or Admin authentication required.' })
  }
  const userId = parseInt(req.body && req.body.userId, 10)
  if (!userId || userId < 1) {
    return res.status(400).json({ error: 'BAD_REQUEST', message: 'userId is required' })
  }
  // Header only, never the URL, as for /api/log-analysis.
  const jwt = (req.headers.authorization || '').replace(/^Bearer\s+/i, '').trim()
  audit({ mod: mod.id, modEmail: mod.email, target: userId, tool: 'prefetch_user_dump', since: '90d' })
  prefetchDump({ userId, jwt })
  res.status(202).json({ started: true })
})

app.get('/api/device-summary', async (req, res) => {
  const mod = await verifyModerator(req)
  if (!mod) {
    return res.status(403).json({ error: 'FORBIDDEN', message: 'Support or Admin authentication required.' })
  }
  const userId = parseInt(req.query.userId, 10)
  if (!userId || userId < 1) {
    return res.status(400).json({ error: 'BAD_REQUEST', message: 'userId is required' })
  }
  // Accessing a member's device/usage data — record who looked at whom.
  audit({ mod: mod.id, modEmail: mod.email, target: userId, tool: 'device_summary' })
  const window = '7d'
  try {
    // Client session_start events for this member, straight from prod Loki.
    // Both addressing schemes, merged - see userBucket. userId is a validated
    // positive integer, so it is safe to interpolate into the selector (no
    // injection surface).
    const rows = [
      ...(await lokiQuery({
        query: `{app="freegle", source="client", user_id="${userId}"} |= "session_start"`,
        start: window,
        limit: 500,
      })),
      ...(await lokiQuery({
        query: `{app="freegle", source="client", user_bucket="${userBucket(userId)}"} |= "session_start" | user_id="${userId}"`,
        start: window,
        limit: 500,
      })),
    ]

    // The app logs session_start twice per session (the second one carries the
    // native app version and Capacitor device info), so merge duplicates rather
    // than keeping whichever Loki happened to return first.
    const records = dedupeSessions(rows.map((r) => parseSessionStart(r.line)))
    const currentVersion = currentMobileVersion()
    const devices = buildDeviceSummary(records, currentVersion)

    // A member can be fully active with NO client telemetry at all: ad/tracker
    // blockers eat the unauthenticated /clientlog POST, and app builds from
    // before client logging never send it. Fall back to their newest api-source
    // line (also a cheap indexed-label lookup) so "no sessions" can't read as
    // "not active" when the member was on the site hours ago.
    let lastApiActivity = null
    if (!devices.length) {
      try {
        const apiRows = [
          ...(await lokiQuery({
            query: `{app="freegle", source="api", user_id="${userId}"}`,
            start: window,
            limit: 1,
          })),
          ...(await lokiQuery({
            query: `{app="freegle", source="api", user_bucket="${userBucket(userId)}"} | user_id="${userId}"`,
            start: window,
            limit: 1,
          })),
        ]
        if (apiRows.length) {
          lastApiActivity = new Date(Number(BigInt(apiRows[0].ts) / 1000000n)).toISOString()
        }
      } catch (e) {
        console.error('[DeviceSummary] api-activity fallback failed:', e.message)
      }
    }

    res.json({
      userId,
      window,
      generatedAt: new Date().toISOString(),
      // Newest device sighting doubles as "last active on a device"; if the
      // device never reports, fall back to server-side API activity.
      lastaccess: devices[0]?.lastSeen || lastApiActivity,
      lastApiActivity,
      currentVersion,
      deviceCount: devices.length,
      devices,
      // freshness needs app_version (app) / build_date (web) in session_start,
      // which the frontend only just started logging — so sessions from before
      // that deploy show freshness 'unknown' (no up-to-date badge) until revisit.
      note: 'freshness comes from app_version/build_date in session_start going forward; older sessions show unknown.',
    })
  } catch (error) {
    console.error('[DeviceSummary] Error:', error)
    res.status(500).json({ error: 'DEVICE_SUMMARY_FAILED', message: error.message })
  }
})

// ---------------------------------------------------------------------------
// Refer to geeks — hand a whole investigation over by email.
//
// A support volunteer gets as far as they can in the helper and then refers it
// on. The email has to carry everything that was on their screen (which member,
// what devices, every question and every answer) so the geeks don't have to ask
// them to repeat it, plus the volunteer's own words about why they are passing
// it over. Every referral gets a short reference (SR-YYMMDD-XXXX) which goes in
// the subject, the body, a header and the audit trail, so it can be tracked and
// quoted.
// ---------------------------------------------------------------------------
const { sendReferral, newReferralRef, GEEKS_EMAIL } = require('./referral-email')

// A referral is a transcript, not a document upload — big enough to need its
// own limit, small enough that this is a real bound.
const REFERRAL_BODY_LIMIT = '20mb'

app.post('/api/refer-to-geeks', express.json({ limit: REFERRAL_BODY_LIMIT }), async (req, res) => {
  const mod = await verifyModerator(req)
  if (!mod) {
    return res.status(403).json({ error: 'FORBIDDEN', message: 'Support or Admin authentication required.' })
  }

  const { member, note, deviceSummary, messages, totals, modToolsUrl, earlierRefs } = req.body || {}
  // The screenshots from the investigation, passed on to the geeks with the referral.
  const { images: screenshots, error: screenshotError } = validateImages((req.body || {}).screenshots, MAX_REFERRAL_IMAGES)
  if (screenshotError) {
    return res.status(400).json({ error: 'BAD_IMAGES', message: screenshotError })
  }

  if (!Array.isArray(messages) || !messages.length) {
    return res.status(400).json({ error: 'BAD_REQUEST', message: 'There is no investigation to refer yet.' })
  }
  if (!note || !String(note).trim()) {
    return res.status(400).json({
      error: 'BAD_REQUEST',
      message: 'Please say why you are referring this so the geeks know what to look at.',
    })
  }

  const ref = newReferralRef()
  const referral = {
    ref,
    member: member || {},
    // Identity comes from the verified JWT, never from the body: the referral
    // says who sent it and the reply goes back to them.
    referredBy: { id: mod.id, email: mod.email, name: (member && member.referredByName) || mod.email },
    note: String(note).trim().slice(0, 5000),
    deviceSummary: deviceSummary || null,
    messages,
    totals: totals || {},
    generatedAt: new Date().toISOString(),
    modToolsUrl,
    screenshots,
    // References of referrals already sent about this member in this session, so the new one threads
    // under them in the mailbox. Only well-formed references are kept.
    earlierRefs: Array.isArray(earlierRefs) ? earlierRefs.filter((r) => /^SR-[A-Z0-9]{5}$/.test(String(r))).slice(-20) : [],
  }

  // Record the referral itself: who handed what over, and under which reference.
  audit({
    mod: mod.id,
    modEmail: mod.email,
    target: (member && member.id) || 0,
    tool: 'refer_to_geeks',
    ref,
    messages: messages.length,
    screenshots: screenshots.length,
  })

  try {
    const sent = await sendReferral(referral)
    console.log(`[Referral] ${ref} -> ${sent.to} (${messages.length} messages) by ${mod.email}`)
    res.json({ ok: true, ref, to: sent.to })
  } catch (error) {
    console.error(`[Referral] ${ref} FAILED:`, error.message)
    res.status(502).json({
      error: 'REFERRAL_FAILED',
      // The volunteer needs to know it did NOT go, and still has the reference
      // if they want to chase it.
      message: `Could not send the referral to ${GEEKS_EMAIL}: ${error.message}`,
      ref,
    })
  }
})

// ---------------------------------------------------------------------------
// The member-answer coder, the regroup call and the idea generator. Asked by the batch (ux:prompt analyse,
// ux:prompt regroup on request, and ux:ideas-refresh daily) from the docker network, never by a browser, so they are
// deliberately NOT under /api/ai-support, the only prefix the load balancer forwards
// (docs/ops/production.md). The guard also refuses anything that is not from a private address,
// that carries a forwarding header, or that lacks the shared secret in X-Freegle-Internal-Secret
// (env UX_INTERNAL_SECRET; unset refuses everyone). One run at a time across every /internal
// route: a second request while one is running is answered 429 straight away, and a run stops if
// its caller disconnects. See ux-themes.js, ux-groups.js, ux-ideas.js, ux-internal.js,
// docs/developers/reference/ux-member-surveys.md and docs/developers/reference/ai-support-helper.md.
// ---------------------------------------------------------------------------
const { internalHandler, internalGuard } = require('./ux-internal')
const { cleanThemesRequest, generateThemes } = require('./ux-themes')
const { cleanGroupsRequest, generateGroups } = require('./ux-groups')
const { cleanRequest, generateIdeas } = require('./ux-ideas')

// Refuse before reading the body, so a caller without the secret cannot make this parse 2MB.
const internalGate = (req, res, next) => (internalGuard(req).ok ? next() : res.status(403).json({ error: 'FORBIDDEN' }))
const internalJson = express.json({ limit: '2mb' })

app.post(
  '/internal/ux-ideas',
  internalGate,
  internalJson,
  internalHandler({
    tag: 'UxIdeas',
    clean: cleanRequest,
    run: (request, { signal }) => generateIdeas({ ...request, codebaseDir: CODEBASE_DIR, signal }),
    summary: (result, request) => `flow=${request.flow} ideas=${result.ideas.length} problems=${result.problems.length}`,
  })
)

app.post(
  '/internal/ux-themes',
  internalGate,
  internalJson,
  internalHandler({
    tag: 'UxThemes',
    clean: cleanThemesRequest,
    run: (request, { signal }) => generateThemes({ ...request, signal }),
    summary: (result, request) =>
      `preset=${request.preset} answers=${request.answers.length} problems=${result.problems.length} solutions=${result.solutions.length} values=${result.values.length}`,
  })
)

app.post(
  '/internal/ux-groups',
  internalGate,
  internalJson,
  internalHandler({
    tag: 'UxGroups',
    clean: cleanGroupsRequest,
    run: (request, { signal }) => generateGroups({ ...request, signal }),
    summary: (result, request) => `problems=${request.problems.length} assigned=${result.assignments.length}`,
  })
)

// The support first pass: one bounded run per referral, asked by the batch (support:first-pass). The
// dump is fetched with USERDUMP_INTERNAL_KEY, which stays out of the interactive agent's environment.
// See first-pass.js and docs/developers/reference/ai-support-helper.md.
const { cleanFirstPassRequest, runFirstPass } = require('./first-pass')

app.post(
  '/internal/support-first-pass',
  internalGate,
  express.json({ limit: '20mb' }),
  internalHandler({
    tag: 'SupportFirstPass',
    clean: cleanFirstPassRequest,
    run: (request, { signal }) => runFirstPass(request, { signal, deps: { audit, fetchDump: fetchUserDump, pagesDir: path.join(CODEBASE_DIR, 'iznik-nuxt3', 'pages') } }),
    summary: (result, request) =>
      `referral=${request.referralid} classification=${result.brief.classification} confidence=${result.brief.confidence.level} images=${result.brief.images.sent}`,
  })
)

const PORT = process.env.PORT || 3000
app.listen(PORT, () => {
  console.log(`Freegle AI Support Helper listening on port ${PORT}`)
  console.log(`Health: http://localhost:${PORT}/health`)
  console.log(`API: POST /api/log-analysis`)
})
