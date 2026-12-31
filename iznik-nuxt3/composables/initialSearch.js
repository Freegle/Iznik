// The query the page was opened with. The first head script (build-plugins/initSearchScript.js)
// keeps it in window.__initSearch and takes the login key out of the address, so the key of an
// emailed link (?u=&k=) is only found here, never in the route.
export function initialSearchParams() {
  return new URLSearchParams(
    (typeof window !== 'undefined' && window.__initSearch) || ''
  )
}
