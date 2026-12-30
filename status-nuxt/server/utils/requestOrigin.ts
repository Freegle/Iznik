// The status page has no login and can run commands in every container, so it only answers its own
// pages, tools on this machine, and other containers. A browser sends requests here on behalf of
// any website that asks it to, and some of those need no permission from us first (a plain form).

type Headers = Record<string, string | string[] | undefined>

const IP_OR_LOCAL = /^(\[[0-9a-f:.]+\]|\d{1,3}(\.\d{1,3}){3}|([a-z0-9-]+\.)*localhost|[a-z0-9_-]+)$/i

/** Why this request is refused, or null when it is allowed. */
export function refusal(headers: Headers): string | null {
  const host = String(headers.host || '')
  const site = headers['sec-fetch-site']
  const origin = headers.origin

  // A website can point its own name at this machine, and then its pages count as ours. A real
  // address here is an IP, something.localhost, or a container's name, which has no dots.
  if (host && !IP_OR_LOCAL.test(host.replace(/:\d+$/, ''))) {
    return 'unknown host name'
  }

  // Sent by the browser, and not something a page can change.
  if (site && site !== 'same-origin' && site !== 'none') {
    return 'request from another website'
  }

  // For browsers that do not send the header above.
  if (origin) {
    let from = ''
    try {
      from = new URL(String(origin)).host
    } catch {}
    if (from !== host) return 'request from another website'
  }

  return null
}
