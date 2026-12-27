// The map under everything else. There are two kinds:
//
//   drawn    the map's data, drawn by the browser on a canvas (protomaps-leaflet, in the style of mapStyle.js).
//   pictures tiles drawn in advance by the tile server.
//
// The map server decides, not the build, so that the site and the app can change over, and go back, without
// a release. OSM_MAP is the address of a small file that says {"map": "uk-20261227", "maxzoom": 14}. With no
// map in it, no answer in time, or no data when it is asked for, the pictures are used. How the map is made
// and switched: docs/ops/runbooks/map-data.md.
import { attribution, osmtile } from '~/composables/useMap'
import { mapStyle } from '~/composables/mapStyle'

const WAIT_MS = 3000
// The app can stay open for days, so the answer does not last for ever.
const KEEP_MS = 5 * 60 * 1000

// Maps opened close together share one answer, so that they are of the same kind.
let answer = null
let askedAt = 0

function whichMap(address) {
  if (!answer || Date.now() - askedAt > KEEP_MS) {
    askedAt = Date.now()
    answer = ask(address).catch(() => null)
  }
  return answer
}

// The colours of the countryside, when zoomed out, come from ESA WorldCover (CC BY 4.0). See NOTICE.
const credit = () =>
  `${attribution()}, <a href="https://esa-worldcover.org/" title="Land cover: ESA WorldCover project 2020" rel="noopener noreferrer">ESA</a>`

/**
 * Shows the map. `add` and `remove` are given a Leaflet layer to put on the map or take off it. `add` can be
 * called a second time, when the drawn map turns out to have no data and the pictures take its place.
 * @returns a function that takes the map away again
 */
export function mapBackground({ add, remove }) {
  let shown = null
  let gone = false
  const show = (layer) => {
    if (gone) return
    if (shown) remove(shown)
    shown = layer
    add(layer)
  }
  const pictures = () =>
    show(
      window.L.tileLayer(osmtile(), {
        attribution: attribution(),
        maxZoom: 19,
      })
    )

  const { OSM_MAP: address } = useRuntimeConfig().public
  if (!address) {
    pictures()
  } else {
    whichMap(address).then((map) =>
      map ? show(drawn(map, pictures)) : pictures()
    )
  }

  return () => {
    gone = true
    if (shown) remove(shown)
    shown = null
  }
}

async function ask(address) {
  const stop = new AbortController()
  const timer = setTimeout(() => stop.abort(), WAIT_MS)
  try {
    const response = await fetch(address, { signal: stop.signal })
    const { map, maxzoom } = response.ok ? await response.json() : {}
    if (!/^[\w-]+$/.test(map ?? '')) return null
    return {
      tiles: `${new URL('.', address).href}${map}`,
      maxzoom: maxzoom ?? 14,
      pm: await import('protomaps-leaflet'),
    }
  } finally {
    clearTimeout(timer)
  }
}

function drawn({ tiles, maxzoom, pm }, giveUp) {
  let came = false
  let gaveUp = false

  // Asking for the data here, and not in the library, is what shows when there is none: the library
  // would draw a blank map and say nothing.
  const getZxy = async (z, x, y, signal) => {
    try {
      const response = await fetch(`${tiles}/${z}/${x}/${y}.mvt`, { signal })
      if (!response.ok) {
        throw Object.assign(new Error(`Map data: HTTP ${response.status}`), {
          status: response.status,
        })
      }
      came = true
      // Beyond the edge of the map there is nothing, which is not a fault.
      if (response.status === 204) return undefined
      return { data: await response.arrayBuffer() }
    } catch (e) {
      // One tile that fails is left out. But when none has come, or this map has been open so long
      // that its file has been replaced, there will be no more.
      const over = !came || e.status === 404
      if (e.name !== 'AbortError' && over && !gaveUp) {
        gaveUp = true
        askedAt = Date.now()
        answer = came ? null : Promise.resolve(null)
        giveUp()
      }
      // As if it had been stopped. The library then leaves the tile blank, and asks again if it goes off
      // the screen and comes back, as happens with the pictures. Any other error it writes to the
      // console, which goes to Sentry: one for every tile on everybody's map, if the map server were down.
      throw new DOMException(e.message, 'AbortError')
    }
  }

  return pm.leafletLayer({
    url: { getZxy },
    maxDataZoom: maxzoom,
    attribution: credit(),
    // Sharper than this cannot be seen, and costs an old phone a lot of memory.
    devicePixelRatio: Math.min(window.devicePixelRatio || 1, 2),
    ...mapStyle(pm),
  })
}
