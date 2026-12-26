// The model, run as an agent with read-only tools.
//
// One draft() or check() call is one run of the Claude Agent SDK: the model may search the forum and
// the wiki through the tools it is handed, and read the exported code tree with Read, Grep
// and Glob. Every other built-in tool is absent, file reads are confined to the code tree
// by a hook, and the child process gets only the environment it needs to start and to
// reach Claude. The answer comes back as a structured form.
//
// The SDK and zod are loaded here, by dynamic import, and only when no stand-in was
// passed in deps, so the unit tests and check.sh run with nothing installed.

import { realpathSync } from 'node:fs'
import path from 'node:path'

/**
 * The model could not be reached or refused the account: stop the lap, and do not count an attempt
 * against the post. A run can get some way before this happens, so it carries what it used, as
 * ModelFailed does.
 */
export class ModelUnavailable extends Error {
  constructor(message, { usage = null, turns = null } = {}) {
    super(message)
    this.name = 'ModelUnavailable'
    this.usage = usage
    this.turns = turns
  }
}

/**
 * This post's run went wrong: it counts as an attempt. When it is known what the run used,
 * `usage` and `turns` say so, and the tokens count towards the day's limit all the same.
 */
export class ModelFailed extends Error {
  constructor(message, { usage = null, turns = null } = {}) {
    super(message)
    this.name = 'ModelFailed'
    this.usage = usage
    this.turns = turns
  }
}

// Environment names the agent's child process may see, and no others.
const ENV_NAMES = [
  'PATH', 'HOME', 'USER', 'LOGNAME', 'SHELL', 'LANG', 'LC_ALL', 'TZ', 'TMPDIR', 'NODE_EXTRA_CA_CERTS',
  'HTTPS_PROXY', 'HTTP_PROXY', 'NO_PROXY', 'ANTHROPIC_API_KEY', 'ANTHROPIC_AUTH_TOKEN', 'ANTHROPIC_BASE_URL',
  'CLAUDE_CODE_OAUTH_TOKEN', 'CLAUDE_CONFIG_DIR',
]

export function agentEnv(env = process.env) {
  const out = {}
  for (const name of ENV_NAMES) if (env[name] !== undefined && env[name] !== '') out[name] = env[name]
  // A token wins over an API key.
  if (out.CLAUDE_CODE_OAUTH_TOKEN) delete out.ANTHROPIC_API_KEY
  out.CLAUDE_CODE_DISABLE_AUTO_MEMORY = '1'
  // Without this the CLI attaches any file a post names as "@path", before a tool runs and so without
  // asking the hook below. prompt.mjs breaks up such names as well, in case a later version drops this.
  out.CLAUDE_CODE_DISABLE_ATTACHMENTS = '1'
  out.CLAUDE_CODE_MAX_RETRIES = '2'
  return out
}

// Refused by name as well as left out of the tools option, so a change to either alone does not open one.
export const NEVER = [
  'Write', 'Edit', 'Bash', 'NotebookEdit', 'Agent', 'Task', 'Skill', 'ReadMcpResource', 'ListMcpResources',
  'BashOutput', 'KillShell', 'TodoWrite', 'WebFetch', 'WebSearch',
]

const READ_ONLY = ['Read', 'Grep', 'Glob']
const REFUSED = (tool) => `${tool} is limited to the code checkout`

// The real path of p (links resolved), or of its nearest existing parent with the rest appended, so a
// path that does not exist yet cannot be used to step outside through a link.
function realish(p) {
  let dir = path.resolve(p)
  const rest = []
  for (;;) {
    try {
      return path.join(realpathSync(dir), ...rest)
    } catch {
      const parent = path.dirname(dir)
      if (parent === dir) return path.resolve(p)
      rest.unshift(path.basename(dir))
      dir = parent
    }
  }
}

// A segment that names git data or an environment file, wherever it sits in a path.
const SECRET_SEGMENT = (p) => p.split(/[\\/]/).some((seg) => seg === '.git' || seg.startsWith('.env'))

/**
 * Why a Read, Grep or Glob call is refused, or null when it stays inside the code tree.
 * Read names a file_path; Grep and Glob may name a path (their root, which defaults to the
 * working directory), and a Glob pattern may itself be absolute or climb with "..".
 */
export function outsideDir(toolName, input, dir) {
  const root = realish(dir)
  const inside = (p) => {
    const r = realish(path.isAbsolute(p) ? p : path.join(dir, p))
    return r === root || r.startsWith(root + path.sep)
  }
  const i = input && typeof input === 'object' ? input : {}
  // The CLI expands "~" and shell-style variables before it reads, so a path that starts with "~" or
  // holds "$" or "%" can name a file this check cannot see. Refused outright.
  const expands = (p) => typeof p === 'string' && (p.startsWith('~') || /[$%]/.test(p))
  const candidates = [i.file_path, i.path]
  if (toolName === 'Glob') candidates.push(i.pattern)
  if (candidates.some(expands)) return REFUSED(toolName)
  if (candidates.some((p) => typeof p === 'string' && SECRET_SEGMENT(p))) return REFUSED(toolName)
  const paths = []
  if (toolName === 'Read') paths.push(i.file_path || '')
  if ((toolName === 'Grep' || toolName === 'Glob') && i.path) paths.push(i.path)
  if (toolName === 'Glob' && typeof i.pattern === 'string' && (path.isAbsolute(i.pattern) || i.pattern.split(/[\\/]/).includes('..'))) {
    paths.push(i.pattern.split(/[*?[{]/)[0] || '/')
  }
  for (const p of paths) if (typeof p !== 'string' || !p || !inside(p)) return REFUSED(toolName)
  return null
}

/** A PreToolUse hook refusing any file read outside the code tree. Hooks run whatever the permission mode. */
export function confineReadsHook(dir) {
  return async (input) => {
    const why = outsideDir(input?.tool_name, input?.tool_input, dir)
    if (!why) return { continue: true }
    return { hookSpecificOutput: { hookEventName: 'PreToolUse', permissionDecision: 'deny', permissionDecisionReason: why } }
  }
}

// Text that means the model could not be reached or the account is not usable, not that this post went wrong.
const UNAVAILABLE =
  /\b(401|403|429|5\d\d)\b|authenticat|unauthori|invalid api key|login|credit|billing|quota|usage limit|rate.?limit|overload|server_error|unavailable|ECONN|ENOTFOUND|ETIMEDOUT|EAI_AGAIN|fetch failed|network|socket|timed? ?out/i

function failure(text, spent) {
  const s = String(text || 'the run failed').slice(0, 300)
  return UNAVAILABLE.test(s) ? new ModelUnavailable(s, spent) : new ModelFailed(s, spent)
}

// Tokens used, summed over every model the run called.
function usageOf(message, model) {
  const out = { model, input: 0, cacheRead: 0, cacheWrite: 0, output: 0 }
  const per = message?.modelUsage && typeof message.modelUsage === 'object' ? Object.values(message.modelUsage) : []
  if (per.length) {
    for (const u of per) {
      out.input += u.inputTokens || 0
      out.output += u.outputTokens || 0
      out.cacheRead += u.cacheReadInputTokens || 0
      out.cacheWrite += u.cacheCreationInputTokens || 0
    }
  } else if (message?.usage) {
    out.input = message.usage.input_tokens || 0
    out.output = message.usage.output_tokens || 0
    out.cacheRead = message.usage.cache_read_input_tokens || 0
    out.cacheWrite = message.usage.cache_creation_input_tokens || 0
  }
  return out
}

// What a run had used when it was cut off with no result: the usage on each model message it had sent,
// keyed by message id because one message arrives in several parts. The output count is a floor.
function usageSoFar(sent, model) {
  if (!sent.size) return { usage: null, turns: null }
  const usage = { model, input: 0, cacheRead: 0, cacheWrite: 0, output: 0 }
  for (const u of sent.values()) {
    usage.input += u.input_tokens || 0
    usage.output += u.output_tokens || 0
    usage.cacheRead += u.cache_read_input_tokens || 0
    usage.cacheWrite += u.cache_creation_input_tokens || 0
  }
  return { usage, turns: sent.size }
}

// A tool's params ({key: {type, describe, optional?}}) as a zod shape.
function zodShape(z, params = {}) {
  const shape = {}
  for (const [key, p] of Object.entries(params)) {
    let s = p.type === 'number' ? z.number() : z.string()
    if (p.describe) s = s.describe(p.describe)
    shape[key] = p.optional ? s.optional() : s
  }
  return shape
}

// The words and then the pictures, each under its label, as the one message of the run.
async function* withPictures(user, pictures) {
  const content = [{ type: 'text', text: user }]
  for (const p of pictures) content.push({ type: 'text', text: p.label }, { type: 'image', source: { type: 'base64', media_type: p.mediaType, data: p.data } })
  yield { type: 'user', message: { role: 'user', content }, parent_tool_use_id: null }
}

const RUN_LIMIT_MS = 10 * 60 * 1000

/**
 * @param cfg  needs model, effort and maxTurns
 * @param deps queryImpl, createMcpServer, toolFn and z stand in for the SDK and zod in tests
 */
export function createModel(cfg, deps = {}) {
  const loaded = {}
  const load = async () => {
    if (!deps.queryImpl || !deps.createMcpServer || !deps.toolFn) loaded.sdk ??= await import('@anthropic-ai/claude-agent-sdk')
    if (!deps.z) loaded.zod ??= await import('zod')
  }

  async function draft({ system, user, pictures = [], schema, tools = [], codeDir, maxTurns = cfg.maxTurns }) {
    await load()
    const query = deps.queryImpl ?? loaded.sdk.query
    const createMcpServer = deps.createMcpServer ?? loaded.sdk.createSdkMcpServer
    const toolFn = deps.toolFn ?? loaded.sdk.tool
    const z = deps.z ?? loaded.zod.z ?? loaded.zod

    const sdkTools = tools.map((t) =>
      toolFn(
        t.name,
        t.description,
        zodShape(z, t.params),
        async (args) => {
          let text
          try {
            text = String(await t.handler(args))
          } catch {
            text = 'That lookup failed.'
          }
          return { content: [{ type: 'text', text }] }
        },
        { annotations: { readOnlyHint: true } }
      )
    )
    const abort = new AbortController()
    const options = {
      model: cfg.model,
      systemPrompt: system,
      effort: cfg.effort,
      // The answer is delivered through an internal tool call, so a run needs at least two turns.
      maxTurns: Math.max(2, maxTurns || 2),
      cwd: codeDir,
      additionalDirectories: [codeDir],
      tools: [...READ_ONLY],
      allowedTools: [...tools.map((t) => `mcp__frontline__${t.name}`), ...READ_ONLY],
      disallowedTools: [...NEVER],
      mcpServers: { frontline: createMcpServer({ name: 'frontline', version: '1.0.0', tools: sdkTools }) },
      permissionMode: 'bypassPermissions',
      settingSources: [],
      strictMcpConfig: true,
      skills: [],
      persistSession: false,
      env: agentEnv(process.env),
      abortController: abort,
      outputFormat: { type: 'json_schema', schema },
      hooks: { PreToolUse: [{ matcher: 'Read|Grep|Glob', hooks: [confineReadsHook(codeDir)] }] },
    }

    let result = null
    let assistantError = ''
    const sent = new Map()
    const timer = setTimeout(() => abort.abort(), deps.runLimitMs ?? RUN_LIMIT_MS)
    try {
      for await (const message of query({ prompt: pictures.length ? withPictures(user, pictures) : user, options })) {
        if (message?.type === 'assistant' && message.error) assistantError = String(message.error)
        else if (message?.type === 'assistant' && message.message?.id && message.message.usage) sent.set(message.message.id, message.message.usage)
        if (message?.type === 'result') result = message
      }
    } catch (e) {
      // A failed run gives its result and then throws. The result says more, and what the run used, so it is
      // read below.
      if (!result) {
        if (abort.signal.aborted) throw new ModelFailed('the run took too long', usageSoFar(sent, cfg.model))
        throw failure(e?.message, usageSoFar(sent, cfg.model))
      }
    } finally {
      clearTimeout(timer)
    }

    if (!result) throw failure(assistantError || 'the run ended without a result', usageSoFar(sent, cfg.model))
    const usage = usageOf(result, cfg.model)
    const spent = { usage, turns: result.num_turns || 0 }
    if (result.subtype !== 'success') {
      const why = (result.errors ?? []).map((e) => e?.message ?? String(e)).join('; ') || assistantError
      // Running out of turns or budget is this post's trouble; the rest is read for what it says.
      if (result.subtype === 'error_max_turns' || result.subtype === 'error_max_budget_usd' || result.subtype === 'error_max_structured_output_retries') {
        throw new ModelFailed(result.subtype, spent)
      }
      throw failure(`${result.subtype}: ${why}`, spent)
    }
    if (result.is_error) throw failure(result.result || assistantError, spent)
    const form = result.structured_output
    if (!form || typeof form !== 'object') throw new ModelFailed('no structured answer', spent)
    return { form, usage, turns: spent.turns }
  }

  // The check of a reply is the same kind of run, with other instructions and another form to fill in.
  return { draft, check: draft }
}
