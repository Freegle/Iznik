'use strict'

// Read-only SQL guard for the AI Support Helper's db_query and query_dump tools. Kept in its own
// module (no mysql2 dependency) so it is unit-testable on the host / in CI.
//
// Support are trusted with member data, but these tools must never WRITE, never run away, and never
// hand back secrets (login keys, session tokens, password hashes, confirmation keys) that would let
// anyone act as a member. Blocking those bounds accidents and prompt-injection; it does not restrict
// the member data Support legitimately need.
//
// The query is read once, by scanSql, which knows about strings, backticked names and comments the
// way the database does. Every check runs on what that scan produced, and the query that runs is the
// one that was scanned: comments are refused rather than stripped, so there is nothing the checks
// skip that the database still runs.

const DANGEROUS =
  /\b(insert|update|delete|drop|alter|create|truncate|replace|grant|revoke|call|do|handler|lock|unlock|load_file|outfile|dumpfile|sleep|benchmark|get_lock|release_lock|set|table)\b/i

// Secrets, per table, worked out from the migrations. secret-columns.test.js reads the migrations and
// fails when a column whose name looks like a secret is in neither this map nor its list of harmless
// names, so a new one cannot be missed quietly.
//
// true: the whole table is secret, and any query naming it is refused.
// [columns]: those columns are secret; a query naming the table must list its columns (no * or t.*)
// and leave these out.
const SECRETS = {
  sessions: true,
  users_logins: true,
  users_2fa: true,
  partners_keys: true,
  config: true,
  amp_write_tokens: true,
  users_emails: ['validatekey'],
  groups: ['confirmkey'],
  groups_facebook: ['token'],
  groups_twitter: ['token', 'secret'],
  merges: ['uid', 'secret'],
  messages_bulk_access: ['edittoken'],
  background_tasks: ['data'],
  email_tracking: ['clicked_link'],
  email_tracking_clicks: ['link_url'],
  paf_imports: ['unlock_key'],
  support_cases: ['open_key'],
  users_push_notifications: ['subscription'],
}

// Secret column names refused wherever they appear, whatever the table.
const SECRET_COLS = /\b(credentials|credentials2|salt|token|series|secret|apikey|api_key|privatekey|private_key|password|passwd|validatekey|edittoken|confirmkey)\b/i

// The parts of information_schema that describe tables, columns and indexes.
const INFORMATION_SCHEMA_ALLOWED = ['tables', 'columns', 'statistics', 'key_column_usage']

// Read the query once. Returns the text with each string emptied (kept as '') and each backticked
// name unwrapped, so that the checks see names and keywords but not words inside strings. Refuses any
// comment, and any string or name that is not closed.
//
// MySQL: ' and " both quote strings, escaped by a backslash or by doubling the quote; # and -- and /*
// start comments. SQLite (the user dump): a backslash is an ordinary character and " quotes a name.
function scanSql(sql, { dialect = 'mysql' } = {}) {
  const mysql = dialect === 'mysql'
  let out = ''
  let i = 0
  const n = sql.length
  while (i < n) {
    const c = sql[i]
    const next = sql[i + 1]
    if (c === '#' || (c === '-' && next === '-') || (c === '/' && next === '*')) {
      throw new Error('Comments are not allowed in queries. Leave out --, # and /* */ and ask again.')
    }
    if (c === "'" || (c === '"' && mysql)) {
      let j = i + 1
      for (;;) {
        if (j >= n) throw new Error('The query has a string that is not closed.')
        if (mysql && sql[j] === '\\') {
          j += 2
        } else if (sql[j] === c) {
          if (sql[j + 1] === c) j += 2
          else break
        } else {
          j++
        }
      }
      out += "''"
      i = j + 1
    } else if (c === '`' || c === '"') {
      let j = i + 1
      let name = ''
      for (;;) {
        if (j >= n) throw new Error('The query has a quoted name that is not closed.')
        if (sql[j] === c) {
          if (sql[j + 1] === c) {
            name += c
            j += 2
          } else break
        } else {
          name += sql[j++]
        }
      }
      // As below: names are compared without their accents.
      if (/[^\x00-~]/.test(name)) {
        throw new Error('Use plain letters outside quoted strings: the query has a character that is not one.')
      }
      out += name
      i = j + 1
    } else {
      // The database reads a letter with an accent as the plain one, so a name could be spelt past the checks.
      if (c > '~') {
        throw new Error('Use plain letters outside quoted strings: the query has a character that is not one.')
      }
      out += c
      i++
    }
  }
  return out
}

function checkSecrets(text) {
  const words = new Set((text.toLowerCase().match(/[a-z0-9_$]+/g) || []))
  const hit = SECRET_COLS.exec(text)
  if (hit) {
    throw new Error(`Blocked: the column ${hit[1]} holds a secret. Leave it out and ask again.`)
  }
  for (const [table, cols] of Object.entries(SECRETS)) {
    if (!words.has(table)) continue
    if (cols === true) {
      throw new Error(
        `Blocked: ${table} holds login secrets. Use identify_user or get_user_dump for a member's login state instead.`
      )
    }
    const named = cols.filter((c) => words.has(c))
    if (named.length) {
      throw new Error(`Blocked: ${table}.${named[0]} holds a secret. Leave it out and ask again.`)
    }
    // Any * other than COUNT(*) would return the secret columns without naming them.
    if (/\*/.test(text.replace(/\(\s*\*\s*\)/g, '()'))) {
      throw new Error(
        `Blocked: ${table} has secret columns, so name the columns you need instead of using *, and leave out ${cols.join(', ')}.`
      )
    }
  }
}

function checkSystemSchemas(text) {
  const re = /\b(mysql|performance_schema|sys|information_schema)\s*\.\s*([a-z0-9_$]+)/gi
  let m
  while ((m = re.exec(text))) {
    const schema = m[1].toLowerCase()
    if (schema === 'information_schema' && INFORMATION_SCHEMA_ALLOWED.includes(m[2].toLowerCase())) continue
    throw new Error(
      `Blocked: ${schema}.${m[2]} is not readable here. Only information_schema.tables, columns, statistics and key_column_usage are.`
    )
  }
}

// Validate a query is a bounded, read-only SELECT/WITH and return it with a LIMIT enforced. Throws
// with an explanatory message otherwise.
//
// allowSecretNames is for a query written in the code, never one the model wrote: identify_user asks
// whether a member has a password ("credentials IS NOT NULL" from users_logins), which names the secret
// table and column but returns only a yes or no. Everything else here still applies to it.
//
// dialect is 'sqlite' for query_dump, which runs on the downloaded user dump.
function guardSelect(sql, maxRows = 500, { allowSecretNames = false, dialect = 'mysql' } = {}) {
  const s = String(sql || '').trim().replace(/;+\s*$/, '')
  if (!s) throw new Error('Empty query')
  const text = scanSql(s, { dialect })
  if (!/^\s*(select|with)\b/i.test(text)) throw new Error('Only SELECT/WITH queries are allowed')
  if (/;/.test(text)) throw new Error('Multiple statements are not allowed')
  if (DANGEROUS.test(text)) throw new Error('Query contains a forbidden keyword (read-only SELECT only)')
  checkSystemSchemas(text)
  if (!allowSecretNames) checkSecrets(text)
  // Cap the LIMIT VALUE (existence-only check let "LIMIT 999999999" through).
  const m = /\blimit\s+(\d+)(?:\s*,\s*(\d+))?/i.exec(text)
  if (!m) return `${s} LIMIT ${maxRows}`
  const rows = Number(m[2] != null ? m[2] : m[1])
  if (rows > maxRows) throw new Error(`LIMIT too high (max ${maxRows})`)
  return s
}

module.exports = { guardSelect, scanSql, DANGEROUS, SECRETS, SECRET_COLS }
