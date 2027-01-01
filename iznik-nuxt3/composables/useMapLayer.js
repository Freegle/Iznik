// The map under everything else. There are two kinds:
//
//   drawn    the map's data, drawn by the browser on a canvas (protomaps-leaflet, in the style of mapStyle.js).
//   pictures tiles drawn in advance by the tile server.
//
// The map server decides, not the build, so that the site and the app can change over, and go back, without
// a release. OSM_MAP is the address of a small file that says {"map": "uk-20261227", "maxzoom": 15}. With no
// map in it, no answer in time, or no data when it is asked for, the pictures are used. How the map is made
// and switched: docs/ops/runbooks/map-data.md.
//
// To tell which kind a map is: the corner of a drawn one credits ESA as well as OpenStreetMap.
import * as Sentry from '@sentry/vue'
import { attribution, osmtile } from '~/composables/useMap'

const WAIT_MS = 3000
// How long after the first data arrives something must have been drawn.
const DRAW_MS = 10000
// The app can stay open for days, so the answer does not last for ever.
const KEEP_MS = 5 * 60 * 1000

// Maps opened close together share one answer, so that they are of the same kind.
let answer = null
let askedAt = 0

// People see the pictures when the drawn map fails, so nobody would say that it had. Each kind of fault is
// reported once in a visit, and has its own issue in Sentry.
const reported = new Set()

function report({ fault, detail }, address) {
  // Without a connection no map loads, and nothing is wrong with this one.
  if (reported.has(fault) || navigator.onLine === false) return
  reported.add(fault)
  Sentry.captureMessage(`Drawn map did not load: ${fault}`, {
    level: 'error',
    fingerprint: ['drawn-map', fault],
    tags: { map_fault: fault },
    extra: { detail, address },
  })
}

// What to draw, or {} when the drawn map is switched off, or what went wrong as {fault, detail}.
function whichMap(address) {
  if (!answer || Date.now() - askedAt > KEEP_MS) {
    askedAt = Date.now()
    const waiting = { for: 'the map server' }
    // The limit covers the drawing code too, so that a slow connection does not leave an empty box.
    const late = new Promise((resolve) =>
      setTimeout(() => {
        // Called much later than it asked to be, the phone was asleep meanwhile, which is not a fault.
        const slept = Date.now() - askedAt > WAIT_MS * 2
        resolve(
          slept
            ? {}
            : {
                fault: 'it took more than 3 seconds',
                detail: `waiting for ${waiting.for}`,
              }
        )
      }, WAIT_MS)
    )
    answer = Promise.race([ask(address, waiting), late])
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
  const instead = (problem) => {
    if (gone) return
    if (problem) report(problem, address)
    pictures()
  }

  if (!address) {
    pictures()
  } else {
    whichMap(address).then((map) => {
      if (!map.layer) return instead(map.fault && map)
      try {
        show(drawn(map, instead, () => gone))
      } catch (e) {
        instead({ fault: 'the drawing code failed', detail: e.message })
      }
    })
  }

  return () => {
    gone = true
    if (shown) remove(shown)
    shown = null
  }
}

async function ask(address, waiting) {
  let says
  try {
    const response = await fetch(address)
    if (!response.ok) {
      return {
        fault: 'the map server answered with an error',
        detail: `HTTP ${response.status}`,
      }
    }
    says = await response.json()
  } catch (e) {
    return {
      fault:
        e instanceof SyntaxError
          ? 'the map server did not answer with JSON'
          : 'no answer from the map server',
      detail: e.message,
    }
  }
  const { map, maxzoom } = says ?? {}
  // Switched off, which is not a fault.
  if (!map) return {}
  if (!/^[\w-]+$/.test(map)) {
    return {
      fault: 'the map server named a map we do not understand',
      detail: String(map).slice(0, 100),
    }
  }

  // Fetched only when there is a map to draw.
  waiting.for = 'the drawing code'
  try {
    const [pm, { mapStyle }] = await Promise.all([
      import('protomaps-leaflet'),
      import('~/composables/mapStyle'),
    ])
    return {
      tiles: `${new URL('.', address).href}${map}`,
      maxzoom: maxzoom ?? 14,
      layer: (options) => pm.leafletLayer({ ...options, ...mapStyle(pm) }),
    }
  } catch (e) {
    return { fault: 'the drawing code did not load', detail: e.message }
  }
}

function drawn({ tiles, maxzoom, layer }, instead, isGone) {
  let came = false
  let gaveUp = false
  let finished = false

  const giveUp = (problem) => {
    // Nothing can be told from a map that was left while it was loading.
    if (gaveUp || isGone()) return
    gaveUp = true
    askedAt = Date.now()
    // A file that has been replaced while its map was open is the weekly change: the next map asks for the
    // new one. Otherwise the next maps have the pictures too, until it is time to ask again.
    answer = problem ? Promise.resolve({}) : null
    instead(problem)
  }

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
      if (!came) {
        came = true
        // Otherwise a browser that cannot draw it would leave an empty box.
        setTimeout(() => {
          if (!finished) {
            giveUp({ fault: 'the map data came but nothing was drawn' })
          }
        }, DRAW_MS)
      }
      // Beyond the edge of the map there is nothing, which is not a fault.
      if (response.status === 204) return undefined
      return { data: await response.arrayBuffer() }
    } catch (e) {
      // One tile that fails is left out. But when none has come, or this map has been open so long
      // that its file has been replaced, there will be no more.
      const over = !came || e.status === 404
      if (e.name !== 'AbortError' && over) {
        giveUp(
          came
            ? null
            : {
                fault: 'there was no map data',
                detail: e.status ? `HTTP ${e.status}` : e.message,
              }
        )
      }
      throw e
    }
  }

  const map = layer({
    url: { getZxy },
    maxDataZoom: maxzoom,
    attribution: credit(),
    // Sharper than this cannot be seen, and costs an old phone a lot of memory.
    devicePixelRatio: Math.min(window.devicePixelRatio || 1, 2),
  })
  map.on('tileload', () => {
    finished = true
  })
  return map
}
