<template>
  <div v-if="initialBounds">
    <div v-if="!mapHidden">
      <div
        ref="mapcont"
        :style="'height: ' + mapHeight + 'px'"
        class="w-100 position-relative mb-1"
      >
        <div class="mapbox">
          <l-map
            ref="map"
            v-model:bounds="bounds"
            v-model:center="center"
            v-model:zoom="zoom"
            :style="'width: 100%; height: ' + mapHeight + 'px'"
            :min-zoom="minZoom"
            :max-zoom="maxZoom"
            :options="mapOptions"
            @ready="ready"
            @update:bounds="idle"
            @zoomend="idle"
            @moveend="idle"
            @dragend="dragEnd"
          >
            <l-tile-layer :url="osmtile()" :attribution="attribution()" />
            <div v-if="showMessages">
              <ClusterMarker
                v-if="messagesForMap.length"
                :markers="messagesForMap"
                :map="mapObject"
                tag="post"
                @click="clusterClick"
              />
              <l-marker
                v-if="me?.settings?.mylocation && (me.lat || me.lng)"
                :lat-lng="[me.lat, me.lng]"
                @click="goHome"
              >
                <l-icon>
                  <BrowseHomeIcon />
                </l-icon>
                <l-tooltip>
                  This is where your postcode is. You can change your postcode
                  from Settings.
                </l-tooltip>
              </l-marker>
            </div>
            <!-- Coverage hull of the posts currently shown. It adapts to the distance
                 slider and is not gated on showIsochrones (which is nearby-only). -->
            <l-geo-json
              v-if="coverageGeoJSON"
              :geojson="coverageGeoJSON"
              :options="isochroneOptions"
            />
            <!-- How far away people can be and still see THIS member's posts, when they have set
                 that separately from what they see. Drawn as an outline with no fill, under no
                 circumstances filled: it is usually the WIDER of the two, so a second fill would
                 wash out the shape that answers "what will I see". -->
            <l-geo-json
              v-if="myPostsReachGeoJSON"
              :geojson="myPostsReachGeoJSON"
              :options="myPostsReachOptions"
            />
            <!-- Explicit WKT overrides (e.g. the fixed Essex boundary) are a nearby/override-only
                 concept, so they stay gated. -->
            <div v-if="showIsochrones">
              <l-geo-json
                v-for="g in isochroneGEOJSONs"
                :key="'isochrone' + g.id"
                :geojson="g.json"
                :options="isochroneOptions"
              />
            </div>
          </l-map>
        </div>
      </div>
    </div>
  </div>
</template>
<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { useRuntimeConfig } from 'nuxt/app'
import 'vue3-draggable-resizable/dist/Vue3DraggableResizable.css'
import cloneDeep from 'lodash.clonedeep'
import { storeToRefs } from 'pinia'
import Wkt from 'wicket'
import { LGeoJson, LTooltip } from '@vue-leaflet/vue-leaflet'
import BrowseHomeIcon from './BrowseHomeIcon'
import ClusterMarker from './ClusterMarker'
import { useMessageStore } from '~/stores/message'
import {
  calculateMapHeight,
  loadLeaflet,
  attribution,
  osmtile,
} from '~/composables/useMap'
import { useMiscStore } from '~/stores/misc'
import { useNearbyStore } from '~/stores/nearby'
import { useAuthorityStore } from '~/stores/authority'
import { useAuthStore } from '~/stores/auth'
import 'leaflet-control-geocoder/dist/Control.Geocoder.css'
import '~/assets/css/gesture-handling.css'
import {
  smoothGeoJSON,
  buildCoverageGeoJSON,
} from '~/composables/useReachPolygon'
import { useReachOverlay } from '~/composables/useReachOverlay'
import {
  filterMessagesByDistance,
  browseSliderMinuteCheck,
} from '~/composables/useDistance'
import { BROWSE_DISTANCE_UNLIMITED, ISOCHRONE_COLOR } from '~/constants'

const props = defineProps({
  showIsochrones: {
    type: Boolean,
    required: false,
    default: false,
  },
  initialBounds: {
    type: Array,
    required: true,
  },
  heightFraction: {
    type: Number,
    required: false,
    default: 3,
  },
  minZoom: {
    type: Number,
    required: false,
    default: 5,
  },
  maxZoom: {
    type: Number,
    required: false,
    default: 15,
  },
  postZoom: {
    type: Number,
    required: false,
    default: 10,
  },
  forceMessages: {
    type: Boolean,
    required: false,
    default: false,
  },
  type: {
    type: String,
    required: false,
    default: 'All',
  },
  search: {
    type: String,
    required: false,
    default: null,
  },
  showMany: {
    type: Boolean,
    required: false,
    default: true,
  },
  canHide: {
    type: Boolean,
    required: false,
    default: false,
  },
  isochroneOverride: {
    type: Object,
    required: false,
    default: null,
  },
  authorityid: {
    type: Number,
    required: false,
    default: null,
  },
  // Personal distance preference (miles). BROWSE_DISTANCE_UNLIMITED (the
  // default) means "no client-side limit" - show everything the reach feed
  // returned. Anything smaller filters the map markers (and the coverage hull)
  // to posts within that distance, so the map tracks the Browse slider.
  selectedMaxDistance: {
    type: Number,
    required: false,
    default: BROWSE_DISTANCE_UNLIMITED,
  },
  // True when this map serves the Browse page. Searches then pass browse=1 so the
  // server scopes the search universe to exactly the member's reach feed plus their
  // distance slider and sort (Discourse 9933). Other pages leave this false and keep
  // plain viewport search without the member's personal filters.
  browseSearch: {
    type: Boolean,
    required: false,
    default: false,
  },
})

const emit = defineEmits([
  'update:ready',
  'update:bounds',
  'update:zoom',
  'update:centre',
  'update:loading',
  'update:moved',
  'messages',
  'idle',
  'minzoom',
])

const miscStore = useMiscStore()
const messageStore = useMessageStore()
const nearbyStore = useNearbyStore()
const authorityStore = useAuthorityStore()
const authStore = useAuthStore()

// Reactive, deliberately (see JobsDaSlot.vue for the same fix on the same store field).
// The app restores its session from a stored token rather than a cookie, so authStore.user
// is routinely still empty when this setup runs and arrives a moment later. A plain
// `const me = authStore.user` snapshot never sees that later reassignment, so the nearby
// reach-feed gate below stayed permanently blind to a member's location that hadn't loaded
// yet, fell through to the group-bounds fallback, and the "not enough showing" zoom-out
// further down then kept zooming out until it was showing hundreds of out-of-reach posts
// across the whole country (Discourse 10091/2).
const me = computed(() => authStore.user)

// Data properties as refs
const messageList = ref([])
const moved = ref(false)
const mapObject = ref(null)
const manyToShow = ref(20)
const shownMany = ref(false)
const lastBounds = ref(null)

// The last search we actually asked the server for, and what it gave back.
//
// getMessages() is driven by several watchers, and one of them fires on a timer the
// member never sees: the navbar polls the unseen count every 60s, MessageList reloads
// the feed whenever that count rises, and nearbyBounds returns a fresh array each time,
// so the bounds watcher runs on every reload whether or not the bounds moved. While a
// search is showing, that re-asked the same question about once a minute - measured on a
// live search, 36 identical queries over 35 minutes, every one returning the same 14
// results (Discourse 10001/10). messageStore.search() empties the store before the new
// answer arrives, so each repeat tore down the list the member was reading.
//
// A search still runs whenever anything about it changes - the term, the filters, the
// area, the sort - because all of that is in the key. What it will not do is ask the
// same question twice in a row.
const lastSearchKey = ref(null)
const lastSearchResult = ref(null)

// The map-bounds fetch currently in flight, keyed on its arguments. See fetchInBoundsOnce.
const inflightBoundsFetch = { key: null, promise: null }
const zoom = ref(5)
const destroyed = ref(false)
const mapIdle = ref(0)
const center = ref(null)
const bounds = ref(null)
const map = ref(null)
const mapcont = ref(null)

// The bounding box of the nearby messages we've fetched, so we can fit the map around them.
const { bounds: nearbyBounds } = storeToRefs(useNearbyStore())

// Computed properties
const mapHeight = computed(() => {
  return calculateMapHeight(props.heightFraction)
})

const mapOptions = computed(() => {
  return {
    zoomControl: true,
    dragging: import.meta.client && window?.L?.Browser?.mobile,
    touchZoom: true,
    scrollWheelZoom: false,
    bounceAtZoomLimits: true,
    gestureHandling: true,
  }
})

const mapHidden = computed(() => {
  return props.canHide && miscStore?.get('hidepostmap')
})

const showMessages = computed(() => {
  // We're zoomed in far enough or we're forcing ourselves to show them (but not so that it's silly)
  return (
    mapIdle.value > 0 &&
    (zoom.value >= props.postZoom || (props.forceMessages && zoom.value >= 7))
  )
})

// Posts narrowed by the member's distance slider (selectedMaxDistance).
// BROWSE_DISTANCE_UNLIMITED = show everything the reach feed returned. This is
// what the map markers and the coverage hull are drawn from, so the map tracks
// the slider the same way the list does.
const distanceFilteredMessages = computed(() => {
  return filterMessagesByDistance(
    messageList.value,
    props.selectedMaxDistance,
    browseSliderMinuteCheck()
  )
})

const messagesForMap = computed(() => {
  return mapObject.value && distanceFilteredMessages.value.length
    ? distanceFilteredMessages.value
    : []
})

// The member's real drive-time reach, traced over the road network by the routing server and
// published by the distance slider (see useReachOverlay). Null on pages with no slider, when
// there's no known location, or if routing was unavailable.
const { reachGeoJSON } = useReachOverlay()

// The outbound half of the same control: how far away someone can be and still see this member's
// posts. Only ever non-null once they have set it separately from what they see - while the two are
// linked there is one shape and one slider, and drawing the same outline twice would just thicken it.
const { reachGeoJSON: myPostsReachRaw } = useReachOverlay('myPosts')

// A smoothed convex hull enclosing the posts currently shown, as an indication
// of the area covered. The true reach is travel-time-based (not a simple
// radius), so this is only an approximation - but it shrinks as the slider is
// pulled in, giving a visual sense of coverage. See buildCoverageGeoJSON for why
// this is an outward-rounded hull rather than Chaikin smoothing.
const hullGeoJSON = computed(() => {
  // Not gated on showIsochrones (which is nearby-only): it is just a hull of the posts
  // currently shown, so it adapts to the distance slider the same way. Falls back to null
  // (no polygon) when there aren't enough points, which buildCoverageGeoJSON handles.
  const points = messagesForMap.value
    .filter((m) => m.lat != null || m.lng != null)
    .map((m) => [m.lng, m.lat])
  return buildCoverageGeoJSON(points)
})

// Prefer the real reach; fall back to the hull. The hull only ever answered "where did the
// posts we happen to have land", which drifts with whatever is currently for offer and says
// nothing about travel time. The reach answers the question the slider actually asks, so it
// wins whenever we have it.
const coverageGeoJSON = computed(() => {
  // Stop feeding the layer once we are going away. vue-leaflet reacts to a new
  // geojson by removing the old layers, and a removal that lands after the map's
  // renderer has gone throws inside leaflet (_renderer._removePath of undefined).
  // Nobody's session broke - it fires during teardown - but it is our update
  // driving it, so hold still while unmounting. Matches the destroyed guard used
  // by the async paths that can also outlive the component.
  if (destroyed.value) {
    return null
  }

  return reachGeoJSON.value || hullGeoJSON.value
})

// Same teardown guard as coverageGeoJSON: vue-leaflet removes the old layers when the geojson
// changes, and a removal landing after the renderer has gone throws inside leaflet. There is no
// hull fallback here - an outbound reach we have not been given is simply not drawn.
const myPostsReachGeoJSON = computed(() =>
  destroyed.value ? null : myPostsReachRaw.value
)

// Outline only, dashed, no fill - see the template. Same colour as the inbound reach so the two
// read as two extents of one thing rather than two unrelated areas, and dashed so which is which
// is unambiguous where they nearly coincide.
const myPostsReachOptions = computed(() => ({
  fill: false,
  color: ISOCHRONE_COLOR,
  weight: 2,
  opacity: 0.9,
  dashArray: '6 5',
}))

const isochrones = computed(() => {
  // There's no longer a per-user isochrone polygon to fall back on - reach is worked
  // out server-side and just returns nearby posts. The only polygon we can draw is
  // an explicit override, e.g. the fixed Essex boundary on the Essex landing page.
  return props.isochroneOverride ? [props.isochroneOverride] : []
})

const isochroneGEOJSONs = computed(() => {
  const ret = []

  isochrones.value.forEach((i) => {
    const wkt = new Wkt.Wkt()
    try {
      wkt.read(i.polygon)
      // Apply Chaikin smoothing so the reach boundary matches the rippling
      // explorer's rounded appearance (3 iterations, same as the mod tool).
      ret.push({
        id: i.id,
        json: smoothGeoJSON(wkt.toJson()),
      })
    } catch (e) {
      console.log('WKT error', location, e)
    }
  })

  return ret
})

const isochroneOptions = computed(() => {
  // Faded fill so post pins remain clearly visible; soft border echoes the
  // rippling explorer's reach polygon style.
  //
  // The BORDER carries the shape, so it is nearly opaque. These settings were tuned for the
  // old post hull, which was a small compact ring sitting right among the pins - there, a
  // 0.5-opacity line read fine. The real travel-time reach is far bigger and more ragged,
  // its boundary sits out among busy OSM tiles rather than next to the posts, and at 0.5 it
  // disappeared into them entirely (checked in a browser: the overlay was drawing correctly
  // and was simply not visible). The fill stays low for the same reason it always was.
  return {
    fillColor: ISOCHRONE_COLOR,
    fill: true,
    fillOpacity: 0.12,
    color: ISOCHRONE_COLOR,
    weight: 2,
    opacity: 0.9,
  }
})

// Watchers
watch(bounds, (newVal, oldVal) => {
  if (showMessages.value) {
    getMessages()
  }
})

// A location that arrives after mount (the app restores its session from a token, so
// authStore.user is often still empty at setup) must fetch the reach feed straight away,
// not wait for the member to touch the map.
watch(
  () => !!(me.value?.lat || me.value?.lng),
  (known, wasKnown) => {
    if (
      known &&
      !wasKnown &&
      props.showIsochrones &&
      (mapIdle.value <= 0 || showMessages.value)
    ) {
      getMessages()
    }
  }
)

watch(showMessages, (newVal) => {
  if (newVal && !props.authorityid) {
    getMessages()
  }
})

// Fit the map to the currently-shown (distance-filtered) markers, with a little
// padding, so the map frames what's actually visible - and zooms in as the
// distance slider is pulled in. No-op if the map isn't ready or nothing has
// coordinates.
//
// Also a no-op once the view has been moved (dragged, a place searched, a community
// chosen). From then on the posts shown come from a fetch within the map's own bounds,
// so fitting the map to them changes the bounds and fetches again. Each padded fit
// widened the view, and a search zoomed out in steps to the whole country
// (Discourse 10091).
function fitToShownMarkers() {
  if (!mapObject.value || moved.value) return
  const latlngs = messagesForMap.value
    .filter((m) => m.lat != null || m.lng != null)
    .map((m) => [m.lat, m.lng])
  if (!latlngs.length) return
  try {
    mapObject.value.fitBounds(new window.L.LatLngBounds(latlngs), {
      padding: [40, 40],
      maxZoom: props.postZoom + 3,
    })
  } catch (e) {
    // This happens when leaflet is destroyed.
    console.log('Ignore fitToShownMarkers exception', e)
  }
}

watch(nearbyBounds, () => {
  // Frame the map around the nearby messages we've fetched (with padding).
  fitToShownMarkers()
  getMessages()
})

// Re-fit whenever the set of shown posts changes - the distance slider narrowing
// or widening, or new data arriving - so the map always frames what's on screen.
// Keyed on the count + bounds of the shown set and debounced, so the map settles
// once after any churn rather than fighting itself mid-update.
let fitDebounce = null
watch(
  () => {
    const m = messagesForMap.value
    if (!m.length) return '0'
    let latMin = Infinity
    let latMax = -Infinity
    let lngMin = Infinity
    let lngMax = -Infinity
    for (const p of m) {
      if (p.lat != null) {
        latMin = Math.min(latMin, p.lat)
        latMax = Math.max(latMax, p.lat)
      }
      if (p.lng != null) {
        lngMin = Math.min(lngMin, p.lng)
        lngMax = Math.max(lngMax, p.lng)
      }
    }
    return `${m.length}:${latMin.toFixed(2)}:${latMax.toFixed(
      2
    )}:${lngMin.toFixed(2)}:${lngMax.toFixed(2)}`
  },
  () => {
    if (fitDebounce) clearTimeout(fitDebounce)
    fitDebounce = setTimeout(fitToShownMarkers, 200)
  }
)

watch(
  () => props.type,
  () => {
    lastBounds.value = null
    lastSearchKey.value = null

    if (zoom.value >= props.postZoom || props.search) {
      getMessages()
    }
  }
)

watch(
  () => props.search,
  () => {
    lastBounds.value = null
    lastSearchKey.value = null
    getMessages()
  }
)

// Lifecycle hooks
onMounted(async () => {
  if (mapHidden.value) {
    // Say we're ready so the parent can crack on.
    emit('update:ready', true)

    // Fetch the messages.
    getMessages()
  }

  await loadLeaflet()
})

onBeforeUnmount(() => {
  destroyed.value = true
  if (markerFixInterval.value) {
    clearInterval(markerFixInterval.value)
  }
})

const markerFixInterval = ref(null)

function fixDefaultMarkers() {
  if (!mapcont.value) return

  // Find any default Leaflet marker icons and replace with our custom icon
  const defaultMarkers = mapcont.value.querySelectorAll(
    'img[src*="marker-icon"]'
  )

  defaultMarkers.forEach((img) => {
    img.src = '/mapmarker.gif'
    img.style.width = '15px'
    img.style.height = '19px'
    img.style.marginLeft = '-7px'
    img.style.marginTop = '-19px'
  })

  // Stop checking once no default markers found for a while
  if (defaultMarkers.length === 0) {
    markerFixCount.value++
    if (markerFixCount.value > 10) {
      clearInterval(markerFixInterval.value)
      markerFixInterval.value = null
    }
  } else {
    markerFixCount.value = 0
  }
}

const markerFixCount = ref(0)

function startMarkerFix() {
  if (!markerFixInterval.value) {
    markerFixCount.value = 0
    markerFixInterval.value = setInterval(fixDefaultMarkers, 500)
  }
}

// Methods
async function ready() {
  emit('update:ready', true)
  mapObject.value = map.value.leafletObject

  if (import.meta.client && mapObject.value) {
    try {
      mapObject.value.fitBounds(props.initialBounds)

      // Start checking for and fixing default markers
      startMarkerFix()

      const runtimeConfig = useRuntimeConfig()

      // The geocoder's own copy of Leaflet (if a build lets one through) assigns window.L to
      // itself on load; put the pinned one back so later maps and our bounds share one copy.
      const pinnedLeaflet = window.L
      const { Geocoder, geocoders } = await import('leaflet-control-geocoder')
      if (pinnedLeaflet) window.L = pinnedLeaflet

      new Geocoder({
        placeholder: 'Search for a place...',
        defaultMarkGeocode: false,
        geocoder: new geocoders.Photon({
          geocodingQueryParams: {
            bbox: '-7.57216793459, 49.959999905, 1.68153079591, 58.6350001085',
          },
          nameProperties: [
            'name',
            'street',
            'suburb',
            'hamlet',
            'town',
            'city',
          ],
          serviceUrl: runtimeConfig.public.GEOCODE,
        }),
        collapsed: false,
      })
        .on('markgeocode', async function (e) {
          if (e && e.geocode && e.geocode.bbox) {
            // Empty out the query box so that the dropdown closes.  Note that "this" is the control object,
            // which is why this isn't in a separate method.
            console.log('Search for place', e)
            this.moved = true
            this.setQuery('')

            // If we don't find anything at this location we will want to zoom out.
            shownMany.value = false

            // For some reason we need to take a copy of the latlng bounds in the event before passing it to
            // flyToBounds.
            const flyTo = e.geocode?.bbox
            const L = await import('leaflet/dist/leaflet-src.esm')

            // Not every geocoder result carries a usable bounding box, and
            // reading .lat off the missing corner threw for 9 members. Fall
            // back to the point itself, which every result has.
            const sw = flyTo?.getSouthWest?.()
            const ne = flyTo?.getNorthEast?.()

            if (sw && ne) {
              const newBounds = new L.LatLngBounds(
                new L.LatLng(sw.lat, sw.lng),
                new L.LatLng(ne.lat, ne.lng)
              )
              // Move the map to the location we've found.
              map.value.leafletObject.flyToBounds(newBounds)
            } else if (e.geocode?.center) {
              map.value.leafletObject.flyTo(e.geocode.center)
            }
          }
        })
        .addTo(mapObject.value)
    } catch (e) {
      // This is usually caused by leaflet.
      console.log('Ignore leaflet exception', e)
    }
  }
}
function clusterClick() {
  moved.value = true
  idle()
}

function idle() {
  mapIdle.value++

  try {
    if (mapObject.value) {
      // We need to update the parent about our zoom level and whether we are showing the posts or groups.
      const newBounds = mapObject.value.getBounds().toBBoxString()

      if (newBounds !== lastBounds.value) {
        lastBounds.value = newBounds

        if (showMessages.value) {
          getMessages()
        }
      }

      emit('update:bounds', mapObject.value.getBounds())
      emit('update:zoom', mapObject.value.getZoom())
      emit('update:centre', mapObject.value.getCenter())
      emit('idle', mapObject.value)
    }
  } catch (e) {
    console.error('Error in map idle', e)
  }
}

// Ask the server for a search, unless it is the same question we just asked. See
// lastSearchKey above for why this is worth guarding.
async function searchOnce(params) {
  // A ref reaching here used to throw "Converting circular structure to JSON"
  // and take the whole page with it - JSON.stringify walks the ref's own `dep`
  // and finds the cycle. The unwrapping below is the real fix; this is so that
  // the next time somebody passes a reactive value the worst outcome is a
  // missed cache hit rather than a broken browse page.
  let key = null
  try {
    key = JSON.stringify(params)
  } catch (e) {
    console.warn('Search params are not serialisable; skipping the cache', e)
  }

  if (key !== null && key === lastSearchKey.value && lastSearchResult.value) {
    return lastSearchResult.value
  }

  const results = await messageStore.search(params)
  lastSearchKey.value = key
  lastSearchResult.value = results

  return results
}

// Ask the server for the posts in a bounding box, unless an identical ask is still in
// flight - then share that one. The l-map above is wired with both v-model:bounds and
// @update:bounds="idle", so one settled map runs getMessages() twice with the same
// bounds: idle() synchronously, the bounds watcher on the next flush. The two fetches
// then raced to replace the markers and the coverage hull, and Leaflet removed a layer
// whose renderer had never attached ("_removePath of undefined", Sentry NUXT3-DC6 and
// DS0 - the breadcrumbs show the paired "GetMessages - moved" logs right before it).
// Only an in-flight ask is shared: a later ask for the same box, such as the feed
// reloading when the unseen count rises, still goes to the server.
function fetchInBoundsOnce(swlat, swlng, nelat, nelng) {
  const key = JSON.stringify([swlat, swlng, nelat, nelng])

  if (inflightBoundsFetch.key === key && inflightBoundsFetch.promise) {
    return inflightBoundsFetch.promise
  }

  const promise = messageStore
    .fetchInBounds(swlat, swlng, nelat, nelng)
    .finally(() => {
      if (inflightBoundsFetch.promise === promise) {
        inflightBoundsFetch.key = null
        inflightBoundsFetch.promise = null
      }
    })

  inflightBoundsFetch.key = key
  inflightBoundsFetch.promise = promise

  return promise
}

async function getMessages() {
  let messages = []

  emit('update:loading', true)

  let bounds = new window.L.LatLngBounds(props.initialBounds)

  if (mapObject.value) {
    // Get the messages from the server which are in the bounds of the map.
    bounds = mapObject.value.getBounds()

    if (mapObject.value.getZoom() < props.minZoom) {
      // The parent may replace us with something else at this point, e.g. with a group map.  But maybe not.
      // Their call.
      emit('minzoom', mapObject.value.getZoom())
    }
  }

  const swlat = bounds.getSouthWest().lat
  const swlng = bounds.getSouthWest().lng
  const nelat = bounds.getNorthEast().lat
  const nelng = bounds.getNorthEast().lng
  let ret = null

  // Nearby (reach) view: the reachable set is worked out server-side from the member's
  // location and does NOT change as they pan or zoom the map. So always show exactly that
  // reach feed and never fetch by map bounds - a bounds fetch would surface posts outside
  // the member's reach, which they can see but can't reply to. This also means we skip the
  // "not many showing, zoom out and refetch" padding below, which was the source of far,
  // unreachable posts leaking into the nearby list. Search within nearby is handled in the
  // showIsochrones branch further down (it intersects the reach feed with a bounds search).
  if (
    props.showIsochrones &&
    !props.search &&
    (me.value?.lat || me.value?.lng)
  ) {
    console.log('GetMessages - nearby reach feed')
    const nearby = await nearbyStore.fetchMessages()
    if (nearby && !destroyed.value) {
      messageList.value = nearby
      emit('messages', messageList.value)
    }
    emit('update:loading', false)
    return cloneDeep(nearby || [])
  }

  if (moved.value) {
    // The map has been moved.
    if (props.search) {
      // Search within the bounds of the map.
      console.log('GetMessages - moved, search within map bounds')
      ret = await searchOnce({
        messagetype: props.type,
        search: props.search,
        swlat,
        swlng,
        nelat,
        nelng,
      })
    } else {
      // Just fetch the bounds of the map.
      console.log('GetMessages - moved, fetch within map bounds')
      ret = await fetchInBoundsOnce(swlat, swlng, nelat, nelng)
    }
  } else if (props.authorityid) {
    // We are trying to show posts within a specific authority
    console.log('Get messages within authority')
    ret = await authorityStore.fetchMessages(props.authorityid)

    // Don't fetch the other messages - this may return so many it's too much load on the client.
  } else if (props.showIsochrones) {
    // We are trying to show posts nearby - the reach-based feed the server computes
    // from the member's location. There's no client-side polygon any more, so the
    // gate is simply whether we know where the member is.
    if (me.value?.lat || me.value?.lng) {
      // We know where the member is, so ask the server for their nearby feed.
      if (props.search) {
        // Search within the nearby feed: browse=1 makes the server scope the search
        // universe to exactly the member's reach feed (plus their distance slider and
        // sort), so this is a single call. The old approach - fetch the feed, run a
        // separate map-bounds search, intersect client-side - lost in-feed matches
        // whenever the capped viewport search filled up with out-of-feed posts
        // (Discourse 9933).
        console.log('GetMessages - search in nearby feed')
        ret = await searchOnce({
          messagetype: props.type,
          search: props.search,
          browse: 1,
        })
      }
      // The non-search nearby case is handled by the early reach-feed return above, so
      // there's nothing to do here for it - we never fetch by map bounds for nearby.
    } else if (props.search) {
      // We have no known location. Do nothing - we expect code elsewhere to prompt for one.
      // Search within the bounds of the map.
      console.log('GetMessages - no location, search within map bounds')
      ret = await searchOnce({
        messagetype: props.type,
        search: props.search,
        swlat,
        swlng,
        nelat,
        nelng,
      })
    } else {
      // Just fetch the bounds of the map.
      console.log('GetMessages - no location, fetch within map bounds')
      ret = await fetchInBoundsOnce(swlat, swlng, nelat, nelng)
    }
  } else {
    // Fetch the messages in the map bounds.
    console.log('GetMessages - fetch in map bounds')
    ret = await fetchInBoundsOnce(swlat, swlng, nelat, nelng)
  }

  if (ret && !destroyed.value) {
    messages = ret
  }

  if (messages?.length) {
    if (props.type !== 'All') {
      messages = messages.filter((m) => {
        return m.type === props.type
      })
    }
  }

  let countInBounds = 0

  messages.forEach((m) => {
    if (swlat <= m.lat && m.lat <= nelat && swlng <= m.lng && m.lng <= nelng) {
      countInBounds++
    }
  })

  if (props.isochroneOverride) {
    // Don't want to autozoom out in this case - stay where we're put.
    shownMany.value = true
  } else if (countInBounds >= manyToShow.value) {
    // We have seen lots, so we don't need to do the auto zoom out thing now.
    shownMany.value = true
  } else if (
    !props.search &&
    props.showMany &&
    countInBounds < manyToShow.value &&
    !shownMany.value &&
    mapObject.value
  ) {
    // If we haven't got more than 1 message at this zoom level, zoom out.  That means we'll always show at
    // least something.  This is useful when we search for a specific place. Guard on mapObject.value:
    // getMessages() is async and can resolve after the component has been torn down (the map object is
    // then null), so re-check before dereferencing it here.
    const currzoom = mapObject.value.getZoom()
    if (currzoom > props.minZoom) {
      console.log(
        'Not enough showing, zoom out',
        countInBounds,
        manyToShow.value,
        currzoom,
        props.minZoom
      )
      mapObject.value.setZoom(currzoom - 1)
      moved.value = true
    } else {
      shownMany.value = true
    }
  }

  messageList.value = messages || []
  emit('messages', messageList.value)
  emit('update:loading', false)

  return cloneDeep(messages)
}

async function goHome() {
  await loadLeaflet()

  if (me.value.lat || me.value.lng) {
    mapObject.value.flyTo(new window.L.LatLng(me.value.lat, me.value.lng))
  }
}

function dragEnd(e) {
  moved.value = true
  emit('update:moved', true)
  idle()
}
</script>
<style scoped lang="scss">
@import 'bootstrap/scss/functions';
@import 'bootstrap/scss/variables';
@import 'bootstrap/scss/mixins/_breakpoints';

/* Hide default Leaflet markers until our fix replaces them */
:deep(img[src*='marker-icon']) {
  display: none !important;
}

.mapbox {
  width: 100%;
  top: 0px;
  left: 0;
  border: 1px solid $color-gray--light;
  border-radius: var(--radius-md, 0.5rem);
  overflow: hidden;
}

:deep(.leaflet-control-geocoder) {
  right: 30px;
}

@media screen and (max-width: 360px) {
  :deep(.leaflet-control-geocoder-form input) {
    max-width: 200px;
  }
}

@include media-breakpoint-up(md) {
  :deep(.leaflet-control-geocoder-form input) {
    height: calc(1.25em + 1rem + 2px);
    padding: 0.5rem 1rem;
    font-size: 1rem !important;
    line-height: 1.25;
    border-radius: var(--radius-sm, 0.375rem);
  }
}

:deep(.handle) {
  content: url('data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAYAAAAf8/9hAAAABmJLR0QA/wD/AP+gvaeTAAAACXBIWXMAAA7DAAAOwwHHb6hkAAAAB3RJTUUH5AoLCyYQDowQNQAAAHRJREFUOMtjYBhMQJ6BgSGLgYHhP5TPzMDA4AXlG0DFuBkYGDKQ1KAAmGZ9KB+muY6BgUEYqjkaKuaAzYD/DAwM6mg212Cx2Z2QV5A1CxBjMwMWP9PXZuQwIMtmGDAj12ZkQJbNyJrJtpmBEpuRA9GBYcgBALMUJBS9QtP6AAAAAElFTkSuQmCC');
}

:deep(.top) {
  z-index: 1000 !important;
}

.pauto {
  pointer-events: auto;
}

:deep(.fadedMarker) {
  filter: grayscale(100%);
  z-index: -1 !important;

  &.icon,
  .icon {
    border: 5px solid $color-gray--light;
    opacity: 0.5;
  }
}
</style>
