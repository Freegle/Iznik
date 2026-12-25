// The service's only way back to Freegle: the /forumreply routes of the API.
//
// It deposits suggestions, withdraws them, asks whether a forum user is on the support
// team, and reports that it is alive. It sends one key in one header and never prints
// it. This is the only file that may name the Freegle API.

export class SinkError extends Error {
  constructor(message, status) {
    super(message)
    this.status = status
  }
}

export function createSink(cfg, { fetchFn = fetch } = {}) {
  const configured = Boolean(cfg.apiBase && cfg.apiKey)

  async function call(method, path, body) {
    if (!configured) throw new SinkError('the API is not configured', 0)
    let resp
    try {
      resp = await fetchFn(`${cfg.apiBase}${path}`, {
        method,
        headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'X-Forum-Helper-Key': cfg.apiKey },
        body: body === undefined ? undefined : JSON.stringify(body),
        signal: AbortSignal.timeout(30000),
      })
    } catch (e) {
      throw new SinkError(`${path}: ${scrub(e.message, cfg.apiKey)}`, 0)
    }
    if (!resp.ok) throw new SinkError(`${path}: HTTP ${resp.status}`, resp.status)
    try {
      return await resp.json()
    } catch {
      throw new SinkError(`${path}: the answer was not JSON`, resp.status)
    }
  }

  return {
    configured,

    /** Deposit a suggestion. `state` is what the row is now, so a post already sent or discarded shows. */
    async deposit(payload) {
      const data = await call('POST', '/forumreply', payload)
      return { id: data.id, state: data.state }
    },

    /** Take back what is open for a topic: everything, or `only` its 'reply' or its 'fault'. */
    async withdraw(topicId, reason, only) {
      const data = await call('POST', '/forumreply/withdraw', { topicid: topicId, reason, ...(only ? { only } : {}) })
      return { withdrawn: data.withdrawn ?? 0 }
    },

    /** Is this forum user on the support team or the Geeks? null when nobody could say. */
    async poster(userId, username) {
      if (!configured) return null
      try {
        const data = await call('GET', `/forumreply/poster?userid=${encodeURIComponent(userId)}&username=${encodeURIComponent(username)}`)
        return typeof data.insider === 'boolean' ? data.insider : null
      } catch {
        return null
      }
    },

    /** Tell Freegle how the last lap went. A failure here is not worth stopping for. */
    async heartbeat(obj) {
      if (!configured) return
      try {
        await call('POST', '/forumreply/heartbeat', obj)
      } catch {
        // The next lap will send another.
      }
    },
  }
}

function scrub(message, key) {
  return key ? String(message).split(key).join('[key]') : String(message)
}
