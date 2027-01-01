// When a piece of the site's own code cannot be fetched, plugins/chunks.client.js reloads the page, in case there has
// been a new release. That is too much for a piece that there is something to use in place of. Whoever asked for such
// a piece passes the error here, and the page stays as it is.
const errors = new WeakSet()

export function doWithout(error) {
  if (error instanceof Object) errors.add(error)
}

export const isDoneWithout = (error) =>
  error instanceof Object && errors.has(error)
