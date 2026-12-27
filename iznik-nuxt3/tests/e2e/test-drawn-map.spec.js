// @ts-check
/**
 * Maps that the browser draws for itself. The sites under test have no OSM_MAP, so every other test
 * sees the picture tiles. These give the page an address, and answer it here with one real tile.
 */
const { readFileSync } = require('fs')
const { join } = require('path')
const { gunzipSync } = require('zlib')
const { test, expect } = require('./fixtures')
const { timeouts } = require('./config')

const SERVER = 'http://map-server.localhost/map'
const TILE = gunzipSync(
  readFileSync(join(__dirname, 'assets/map-tile-13-4037-2634.mvt.gz'))
)

// Nuxt reads its settings from window.__NUXT__, which a script in the page fills in. This puts the
// address in as that happens. Each test waits for the address to be asked, so that it fails, and does
// not just show the pictures, if Nuxt ever moves its settings.
async function mapServer(page, says, tileStatus = 200) {
  await page.addInitScript((address) => {
    let nuxt
    const withAddress = (config) => {
      if (config?.public) config.public.OSM_MAP = address
      return config
    }
    Object.defineProperty(window, '__NUXT__', {
      configurable: true,
      get: () => nuxt,
      set: (value) => {
        let config = withAddress(value.config)
        nuxt = Object.defineProperty(value, 'config', {
          configurable: true,
          enumerable: true,
          get: () => config,
          set: (v) => {
            config = withAddress(v)
          },
        })
      },
    })
  }, `${SERVER}/current.json`)

  const headers = { 'access-control-allow-origin': '*' }
  await page.route(`${SERVER}/**`, (route) =>
    route.request().url().endsWith('/current.json')
      ? route.fulfill({ json: says, headers })
      : route.fulfill({
          status: tileStatus,
          headers,
          contentType: 'application/x-protobuf',
          body: tileStatus === 200 ? TILE : '',
        })
  )
}

const pictures = (page) => page.locator('.leaflet-tile-pane img')
const canvases = (page) => page.locator('.leaflet-tile-pane canvas')
const newCanvases = (page) =>
  page.locator('.leaflet-tile-pane canvas:not([data-old])')

// How many tiles have woodland on them, in the colour that mapStyle.js gives it. None on a blank map,
// or one in another style. Tiles that were there before `markOld` do not count.
const drawnTiles = (page) =>
  newCanvases(page).evaluateAll((all) =>
    all.reduce((n, c) => {
      if (!c.width || !c.height) return n
      const { data } = c.getContext('2d').getImageData(0, 0, c.width, c.height)
      for (let i = 0; i < data.length; i += 4) {
        if (data[i] === 0xad && data[i + 1] === 0xd1 && data[i + 2] === 0x9e)
          return n + 1
      }
      return n
    }, 0)
  )
const markOld = (page) =>
  canvases(page).evaluateAll((all) =>
    all.forEach((c) => c.setAttribute('data-old', ''))
  )

const asked = (page, what) =>
  page.waitForRequest((r) => r.url().startsWith(SERVER) && what.test(r.url()), {
    timeout: timeouts.navigation.default,
  })

test.describe('Maps drawn by the browser', () => {
  test('the map is drawn, and drawn again closer in', async ({ page }) => {
    await mapServer(page, { map: 'uk-20261227', maxzoom: 14 })
    // Not Explore, which zooms itself out again when there are few posts.
    await page.gotoAndVerify('/stats/heatmap')

    await expect
      .poll(() => drawnTiles(page), { timeout: timeouts.ui.appearance })
      .toBeGreaterThan(1)
    await expect(pictures(page)).toHaveCount(0)
    await expect(page.locator('.leaflet-control-attribution')).toContainText(
      'OpenStreetMap contributors, ESA'
    )

    // In to the closest this map goes, where there are smaller roads, buildings and villages to draw.
    const closer = page.locator('.leaflet-control-zoom-in')
    const steps = 20
    for (let i = 0; i < steps; i++) {
      // Leaflet takes no notice of a click while the last one is still moving the map.
      await expect(page.locator('.leaflet-zoom-anim')).toHaveCount(0)
      if (/leaflet-disabled/.test((await closer.getAttribute('class')) ?? '')) {
        break
      }
      await markOld(page)
      await closer.click()
      await expect(newCanvases(page).first()).toBeAttached({
        timeout: timeouts.ui.appearance,
      })
    }
    await expect(closer).toHaveClass(/leaflet-disabled/)
    await expect
      .poll(() => drawnTiles(page), { timeout: timeouts.ui.appearance })
      .toBeGreaterThan(1)
  })

  test('the pictures are shown when the drawn map is switched off', async ({
    page,
  }) => {
    await mapServer(page, {})
    const question = asked(page, /current\.json$/)
    await page.gotoAndVerify('/explore')
    await question
    await expect(pictures(page).first()).toBeAttached({
      timeout: timeouts.ui.appearance,
    })
    await expect(canvases(page)).toHaveCount(0)
  })

  test('the pictures take over when the map has no data', async ({ page }) => {
    // The browser's own line for each failed request. Our code must add none: they go to Sentry.
    page.addAllowedErrorPattern(/status of 502/)
    const errors = []
    page.on('console', (m) => m.type() === 'error' && errors.push(m.text()))
    await mapServer(page, { map: 'uk-20261227', maxzoom: 14 }, 502)
    const data = asked(page, /\.mvt$/)
    await page.gotoAndVerify('/explore')
    // The drawn map was tried first.
    await data
    await expect(pictures(page).first()).toBeAttached({
      timeout: timeouts.ui.appearance,
    })
    await expect(canvases(page)).toHaveCount(0)
    expect(errors.filter((e) => /Map data/.test(e))).toEqual([])
  })
})
