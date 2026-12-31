// Calls to the spatial server. The moderator's session token goes in the Authorization header,
// which the server's middleware reads, so it is never part of an address that could be logged
// or recorded by tracing.
export function spatialApi(getBase, getJwt, fetchFn = (...a) => fetch(...a)) {
  return {
    url(path) {
      return `${getBase()}${path}`
    },
    fetch(url) {
      const jwt = getJwt()
      return fetchFn(url, jwt ? { headers: { Authorization: jwt } } : {})
    },
  }
}
