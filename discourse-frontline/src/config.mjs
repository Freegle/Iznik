// Everything the service can be told, read once from the environment.
//
// The list is short on purpose. There is no database string, no Loki address and no
// Sentry token here, and test/boundary.test.mjs fails if one is added: the service
// holds no live data, so it has nothing it could leak. The one Freegle address it is
// given (`apiBase`) is only ever used by src/sink.mjs, for the /forumreply routes.

import { readFileSync } from 'node:fs'
import { join, resolve, sep } from 'node:path'

export const MODES = ['off', 'suggest']

function list(v) {
  return (v ?? '').split(',').map((s) => s.trim()).filter(Boolean)
}

function int(v, fallback) {
  const n = Number.parseInt(v ?? '', 10)
  return Number.isFinite(n) ? n : fallback
}

export function loadConfig(env = process.env) {
  const mode = env.FRONTLINE_MODE || 'suggest'
  if (!MODES.includes(mode)) throw new Error(`FRONTLINE_MODE must be one of ${MODES.join(', ')}`)
  const discourseBase = (env.DISCOURSE_URL || 'https://discourse.ilovefreegle.org').replace(/\/$/, '')
  const wikiBase = (env.FRONTLINE_WIKI_BASE || 'https://wiki.ilovefreegle.org').replace(/\/$/, '')
  const stateDir = env.FRONTLINE_STATE_DIR || './state'
  const codeDir = env.FRONTLINE_CODE_DIR || join(stateDir, 'code')
  const dbPath = join(stateDir, 'frontline.db')
  // The code tree is thrown away and rebuilt on every sync, so the store must not live in it.
  const inside = resolve(dbPath).startsWith(resolve(codeDir) + sep)
  if (inside) throw new Error('FRONTLINE_CODE_DIR must not contain the state database')
  return {
    mode,
    stateDir,
    dbPath,
    discourseBase,
    discourseKey: env.FRONTLINE_DISCOURSE_KEY || keyFromProfile(env.FRONTLINE_PROFILE_PATH),
    // 'Api-Key' for a key made in the admin screens, 'User-Api-Key' for one a user granted.
    discourseKeyHeader: env.FRONTLINE_DISCOURSE_KEY_HEADER || 'Api-Key',
    // An all-users admin key needs a username beside it. A single-user key does not.
    discourseUser: env.FRONTLINE_DISCOURSE_USER || '',
    // The helper account. Its posts are our own replies and are never read as questions.
    botUsername: (env.FRONTLINE_BOT_USERNAME || '').toLowerCase(),
    // Forum usernames known to be on the support team or the Geeks.
    team: list(env.FRONTLINE_TEAM).map((s) => s.toLowerCase()),
    // Category ids never read, on top of the ones the forum marks as restricted.
    skipCategories: list(env.FRONTLINE_SKIP_CATEGORIES).map(Number).filter(Number.isFinite),
    // Where suggestions are deposited. Without both, they stay in the local store.
    apiBase: (env.FRONTLINE_API_URL || '').replace(/\/$/, ''),
    apiKey: env.FRONTLINE_API_KEY || '',
    supportAddress: env.FRONTLINE_SUPPORT_ADDRESS || 'support@ilovefreegle.org',
    model: env.FRONTLINE_MODEL || 'claude-opus-5-5',
    effort: env.FRONTLINE_EFFORT || 'medium',
    maxTurns: int(env.FRONTLINE_MAX_TURNS, 16),
    wikiApi: env.FRONTLINE_WIKI_API || 'https://wiki.ilovefreegle.org/api.php',
    wikiBase,
    // Documentation read from the exported code tree.
    docsDirs: env.FRONTLINE_DOCS_DIRS ? list(env.FRONTLINE_DOCS_DIRS) : [join(codeDir, 'docs/members'), join(codeDir, 'docs/moderators')],
    docsBase: env.FRONTLINE_DOCS_BASE || 'https://github.com/Freegle/Iznik/blob/master/docs',
    codeDir,
    codeRepo: env.FRONTLINE_CODE_REPO || 'https://github.com/Freegle/Iznik.git',
    // Where a reviewer can read a file the helper looked at.
    codeUrlBase: (env.FRONTLINE_CODE_URL_BASE || 'https://github.com/Freegle/Iznik/blob/master').replace(/\/+$/, ''),
    codePaths: list(env.FRONTLINE_CODE_PATHS || 'iznik-nuxt3,iznik-server-go,iznik-batch,docs/members,docs/moderators,docs/developers'),
    retentionDays: int(env.FRONTLINE_RETENTION_DAYS, 31),
    // A thread is looked at once its newest post is this old, so a burst of replies is read as one.
    // Half of first posts get an answer from another volunteer within 45 minutes, so the helper waits
    // for an hour of quiet before it looks.
    settleMinutes: int(env.FRONTLINE_SETTLE_MINUTES, 60),
    // The hour is for other volunteers to answer. When the helper asked the question, the person
    // answering is waiting for the helper, so an answer waits only long enough for the rest of it to be posted.
    answerMinutes: int(env.FRONTLINE_ANSWER_MINUTES, 5),
    // Unread posts older than this are kept as context and not answered.
    freshHours: int(env.FRONTLINE_FRESH_HOURS, 48),
    lapSeconds: int(env.FRONTLINE_LAP_SECONDS, 300),
    maxPostsPerLap: int(env.FRONTLINE_MAX_POSTS_PER_LAP, 200),
    maxDraftsPerDay: int(env.FRONTLINE_MAX_DRAFTS_PER_DAY, 30),
    maxDraftsPerTopicDay: int(env.FRONTLINE_MAX_DRAFTS_PER_TOPIC_DAY, 3),
    maxTokensPerDay: int(env.FRONTLINE_MAX_TOKENS_PER_DAY, 2000000),
    // A reply that keeps failing the fact check is given up once its post has used this much, so that one
    // post cannot use up the day. A reply written and checked three times takes about 600,000.
    maxTokensPerPost: int(env.FRONTLINE_MAX_TOKENS_PER_POST, 750000),
    // Hosts a suggestion may link to. github.com is further limited to /Freegle/ by the checks.
    linkHosts: [
      new URL(discourseBase).host,
      'wiki.ilovefreegle.org',
      'www.ilovefreegle.org',
      'ilovefreegle.org',
      'modtools.org',
      'www.modtools.org',
      'github.com',
    ],
  }
}

function keyFromProfile(path) {
  if (!path) return ''
  try {
    return JSON.parse(readFileSync(path, 'utf8')).auth_pairs?.[0]?.user_api_key ?? ''
  } catch {
    return ''
  }
}
