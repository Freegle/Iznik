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

// How many tiles have woodland on them, in the colour that mapStyle.js gives it. None on a blank map,
// or one in another style. Tiles that were there before `markOld` do not count.
const drawnTiles = (page) =>
  page.locator('.leaflet-tile-pane canvas:not([data-old])').evaluateAll((all) =>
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
    await page.gotoAndVerify('/explore')

    await expect
      .poll(() => drawnTiles(page), { timeout: timeouts.ui.appearance })
      .toBeGreaterThan(1)
    await expect(pictures(page)).toHaveCount(0)
    await expect(page.locator('.leaflet-control-attribution')).toContainText(
      'OpenStreetMap contributors, ESA'
    )

    await markOld(page)
    const closer = asked(page, /\.mvt$/)
    await page.locator('.leaflet-control-zoom-in').click()
    await closer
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
    page.addAllowedErrorPattern(/status of 502|Map data: HTTP 502/)
    await mapServer(page, { map: 'uk-20261227', maxzoom: 14 }, 502)
    const data = asked(page, /\.mvt$/)
    await page.gotoAndVerify('/explore')
    // The drawn map was tried first.
    await data
    await expect(pictures(page).first()).toBeAttached({
      timeout: timeouts.ui.appearance,
    })
    await expect(canvases(page)).toHaveCount(0)
  })
})
