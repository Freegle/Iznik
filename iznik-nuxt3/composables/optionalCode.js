// When a piece of the site's own code cannot be fetched, plugins/chunks.client.js reloads the page, in case there has
// been a new release. That is too much for a piece that there is something to use in place of. Fetch such a piece
// with fetchOptional(), and the page stays as it is.
const failed = new WeakSet()
let onTheirWay = 0

export async function fetchOptional(load) {
  onTheirWay++
  try {
    return await load()
  } catch (e) {
    if (e instanceof Object) failed.add(e)
    throw e
  } finally {
    onTheirWay--
  }
}

export const anyOnTheirWay = () => onTheirWay > 0
export const wasOptional = (error) => failed.has(error)
