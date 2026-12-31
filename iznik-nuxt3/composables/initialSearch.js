// The query the page was opened with. The first head script (build-plugins/initSearchScript.js)
// keeps it in window.__initSearch and takes the login key out of the address, so the key of an
// emailed link (?u=&k=) is only found here, never in the route.
export function initialSearchParams() {
  return new URLSearchParams(
    (typeof window !== 'undefined' && window.__initSearch) || ''
  )
}

// A path and query without the login key (k). The rest is left exactly as written.
export function withoutLoginKey(path) {
  const [start, query] = (path || '').split(/\?(.*)/s)
  if (!query) return path

  const kept = query.split('&').filter((p) => p.split('=')[0] !== 'k')
  return start + (kept.length ? '?' + kept.join('&') : '')
}

// Whether path is the page the member opened, rather than one reached from it later in the session.
export function onOpeningPage(path) {
  if (typeof window === 'undefined' || !window.__initPath) return false
  const trim = (p) => String(p || '/').replace(/(.)\/+$/, '$1')
  return trim(path) === trim(window.__initPath)
}
