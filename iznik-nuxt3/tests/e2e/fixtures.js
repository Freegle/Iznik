// @ts-nocheck
const fs = require('fs')
const path = require('path')
const crypto = require('crypto')
const base = require('@playwright/test')

const { addCoverageReport } = require('monocart-reporter')
const {
  SCREENSHOTS_DIR,
  timeouts,
  environment,
  DEFAULT_TEST_PASSWORD,
} = require('./config')
const logger = require('./logger')
const { logoutIfLoggedIn, loginViaModTools } = require('./utils/user')
const {
  trackFailedLoads,
  waitForAppMount,
  noteRecovery,
} = require('./utils/app-mount')

const NUXT_TEST_UTILS_AVAILABLE = (() => {
  try {
    require.resolve('@nuxt/test-utils/e2e')
    return true
  } catch {
    return false
  }
})()

if (NUXT_TEST_UTILS_AVAILABLE) {
  console.log(
    '@nuxt/test-utils is available and can be used for enhanced testing'
  )
}

// Ensure the screenshots directory exists
const ensureScreenshotsDir = () => {
  if (!fs.existsSync(SCREENSHOTS_DIR)) {
    try {
      fs.mkdirSync(SCREENSHOTS_DIR, { recursive: true })
      console.log(`Created screenshots directory: ${SCREENSHOTS_DIR}`)
    } catch (error) {
      console.error(`Failed to create screenshots directory: ${error.message}`)
    }
  }
  return SCREENSHOTS_DIR
}

// Get a path for a screenshot file
const getScreenshotPath = (filename) => {
  ensureScreenshotsDir()
  return path.join(SCREENSHOTS_DIR, filename)
}

// Function to remove screenshot files from the screenshots directory
const cleanupScreenshots = async () => {
  ensureScreenshotsDir()

  try {
    // Read directory contents using promises
    const files = await fs.promises.readdir(SCREENSHOTS_DIR)

    if (files.length === 0) {
      return
    }

    // Filter for PNG files only
    const pngFiles = files.filter((file) => path.extname(file) === '.png')

    if (pngFiles.length === 0) {
      return
    }

    // Delete all PNG files with Promise.all for better parallelism
    const deletePromises = pngFiles.map((file) => {
      const filePath = path.join(SCREENSHOTS_DIR, file)
      return fs.promises
        .unlink(filePath)
        .catch((err) =>
          console.error(`Error deleting screenshot ${file}:`, err)
        )
    })

    // Wait for all deletions to complete
    if (deletePromises.length > 0) {
      await Promise.all(deletePromises)
    }
  } catch (err) {
    console.error('Error during screenshots cleanup:', err)
  }
}

// Generate a globally unique, date-time stamped test email
const generateUniqueTestEmail = (prefix = 'test') => {
  // Format: prefix-YYYYMMDD-HHMMSS-randomhash@domain
  const now = new Date()
  const datePart = now
    .toISOString()
    .replace(/[-:T.]/g, '')
    .slice(0, 14) // YYYYMMDDHHmmSS format

  // Add a random hash for global uniqueness (8 characters should be plenty)
  const randomHash = crypto.randomBytes(4).toString('hex')

  const email = `${prefix}-${datePart}-${randomHash}@${environment.email.domain}`

  return email
}

// The Android app project (playwright.config.js 'app'): scripts/app-e2e/run.sh in
// FreegleDocker boots an emulator, installs the e2e build of the app and sets these.
// There is no browser to launch; the fixtures attach to the app's WebView over CDP
// through Playwright's Android support, and every test starts from the app's own
// origin with its web storage wiped.
const APP_SERIAL = process.env.APP_E2E_SERIAL
const APP_PACKAGE = process.env.APP_E2E_PACKAGE || 'org.ilovefreegle.direct'
const APP_ACTIVITY = process.env.APP_E2E_ACTIVITY || '.MainActivity'
const APP_ORIGIN = (process.env.APP_E2E_ORIGIN || '').replace(/\/$/, '')
const APP_MODE = !!APP_SERIAL

// Console errors only the Android WebView produces. They are allowed in the app project
// alone, so the browser suite still fails on them.
const APP_ALLOWED_ERROR_PATTERNS = [
  /Failed to load resource: net::ERR_FAILED.*delivery\.localhost/, // The test env's missing image (a 404 in Chromium), as the WebView reports it.
  /Failed to load resource: the server responded with a status of 400.*delivery\.localhost/, // The same missing image: on the CI stack (port 9080) the delivery service answers 400 when it cannot fetch the original.
  /Failed to load resource: net::ERR_FAILED.*\/api\/scrolldepth/, // useScrollDepth's sendBeacon on visibilitychange, cancelled when the fixture reloads the app between tests; fire-and-forget by design.
  /Failed to save credentials.*does not support public key credentials/, // The WebView's wording of the credential errors allowed below.
  /NotSupportedError: The user agent does not support public key credentials/,
]

async function connectAppWebView() {
  if (!APP_ORIGIN) {
    throw new Error('APP_E2E_ORIGIN must be set with APP_E2E_SERIAL')
  }
  const { _android: android } = require('playwright')
  const findDevice = async (waitMs) => {
    // A loaded machine can make the adb server drop the emulator for a few seconds
    // before its port scan finds it again (scripts/app-e2e/lib.sh); wait for it.
    const deadline = Date.now() + waitMs
    for (;;) {
      const devices = await android.devices({
        port: Number(process.env.ANDROID_ADB_SERVER_PORT) || 5037,
      })
      const found = devices.find((d) => d.serial() === APP_SERIAL)
      if (found || Date.now() >= deadline) {
        return { device: found || null, devices }
      }
      await new Promise((resolve) => setTimeout(resolve, 3000))
    }
  }
  let { device, devices } = await findDevice(30000)
  if (!device) {
    // The emulator itself has gone: its software renderer has been seen to segfault
    // between tests ("RenderThread: potentially unexpected fatal signal 11"). Boot it
    // again and relaunch the app, so the rest of the run goes on; the test that was
    // running when it died is retried (the app project has one retry).
    const scripts = path.join(__dirname, '../../../scripts/app-e2e')
    console.log(
      `[RECOVERED] emulator: ${APP_SERIAL} is gone (attached: ${devices
        .map((d) => d.serial())
        .join(', ')}); booting it again`
    )
    require('child_process').execFileSync(
      'bash',
      [
        '-c',
        `bash "${scripts}/start-emulator.sh" && bash "${scripts}/launch-app.sh" >/dev/null`,
      ],
      { stdio: 'inherit', timeout: 600000 }
    )
    ;({ device, devices } = await findDevice(60000))
  }
  if (!device) {
    throw new Error(
      `Android device ${APP_SERIAL} not found (attached: ${devices
        .map((d) => d.serial())
        .join(', ')})`
    )
  }
  device.setDefaultTimeout(timeouts.navigation.initial)
  // The WebView is chosen by its devtools socket, named after the app's pid, never by
  // package: Playwright works out a WebView's package from the last line of
  // `ps -A | grep <pid>`, which any process whose figures contain those digits can
  // win, and then a WebView that is there is never matched (CI job 39427).
  //
  // The activity is brought up first: Android kills the app when a Play services
  // process it depends on dies ("depends on provider ... FontsProvider in dying proc",
  // a just-booted CI emulator), then restarts it for a push-plugin broadcast with no
  // activity, so no WebView and nothing to attach to (CI job 39434).
  const attachToRunningApp = async () => {
    const deadline = Date.now() + 120000
    for (;;) {
      // On a loaded machine one adb shell call can fail outright ("androidDevice.shell:
      // FAIL", CI job 49228) and the next one work. Within the deadline that is one more
      // try, not the end of the test; after it the last failure is reported.
      let appPid = 0
      let shellError = null
      try {
        await device.shell(`am start -W -n ${APP_PACKAGE}/${APP_ACTIVITY}`)
        appPid = parseInt(
          String(await device.shell(`pidof ${APP_PACKAGE}`)).trim(),
          10
        )
        const sockets = appPid
          ? String(await device.shell('cat /proc/net/unix'))
          : ''
        if (appPid && sockets.includes(`webview_devtools_remote_${appPid}`)) {
          const webView = await device.webView({
            socketName: `webview_devtools_remote_${appPid}`,
          })
          return { webView, page: await webView.page(), appPid }
        }
      } catch (e) {
        shellError = e
      }
      if (Date.now() > deadline) {
        const why = shellError ? `: ${shellError.message}` : ''
        throw new Error(
          `${APP_PACKAGE} did not come up with a WebView (pid ${appPid || 'none'})${why}`
        )
      }
      await new Promise((resolve) => setTimeout(resolve, 2000))
    }
  }
  const first = await attachToRunningApp()
  console.log(
    `Attached to ${APP_PACKAGE} WebView (pid ${first.appPid}) on ${APP_SERIAL}: ${first.page.url()}`
  )
  const attached = { device, webView: first.webView, page: first.page }
  // After a test kills the app (a cold start), attach to the new process's WebView;
  // its socket carries the new pid, so the old one cannot answer instead.
  attached.reattach = async () => {
    const next = await attachToRunningApp()
    attached.webView = next.webView
    attached.page = next.page
    console.log(`Re-attached to ${APP_PACKAGE} WebView (pid ${next.appPid})`)
    return attached.page
  }
  return attached
}

// A fresh start for each test without a new context: the WebView is the only page the
// app has. Everything the previous test left in web storage goes, then the app reloads
// from its origin, which re-runs its startup (Capacitor bridge, plugin listeners).
async function resetAppState(page) {
  if (!page.url().startsWith(APP_ORIGIN)) {
    await page.goto(APP_ORIGIN + '/', {
      waitUntil: 'domcontentloaded',
      timeout: timeouts.navigation.initial,
    })
  }
  await page.evaluate(async () => {
    try {
      localStorage.clear()
      sessionStorage.clear()
    } catch {}
    // The app also keeps the session in Block Store (Google Play services) and
    // restores it when web storage is empty: a logout clears it, so does a reset.
    try {
      const blockStore = window.Capacitor?.Plugins?.BlockStore
      if (blockStore) {
        await blockStore.clearSession()
      }
    } catch {}
    try {
      const dbs = await indexedDB.databases()
      await Promise.all(
        dbs.map(
          (db) =>
            new Promise((resolve) => {
              const req = indexedDB.deleteDatabase(db.name)
              req.onsuccess = req.onerror = req.onblocked = () => resolve()
            })
        )
      )
    } catch {}
  })
  await page
    .context()
    .clearCookies()
    .catch(() => {})
  // domcontentloaded comes before Vue mounts; a test that reads the app straight away
  // (its Pinia store, say) would find nothing there yet.
  const navigatedAt = Date.now()
  await page.goto(APP_ORIGIN + '/', {
    waitUntil: 'domcontentloaded',
    timeout: timeouts.navigation.initial,
  })
  await waitForAppMount(page, '/', navigatedAt)
}

// Opening a page takes well under a second, but Chromium has been seen to leave
// newPage() unanswered until the ten-minute test timeout, before any of our code runs.
// Bound it and ask once more; the retry is reported as a recovery, so a run where it
// happens says so. A first page that turns up late is closed.
async function newPageWithRetry(context) {
  const NEW_PAGE_WAIT = 60000
  const first = context.newPage()
  let timer
  let page = await Promise.race([
    first,
    new Promise((resolve) => {
      timer = setTimeout(() => resolve(null), NEW_PAGE_WAIT)
    }),
  ])
  clearTimeout(timer)
  if (!page) {
    noteRecovery(
      'new-page',
      `context.newPage() unanswered after ${NEW_PAGE_WAIT / 1000}s, asked again`
    )
    first.then((late) => late.close()).catch(() => {})
    page = await context.newPage()
  }
  return page
}

// Define a custom test function that wraps the base test to add automatic screenshot capture
const fixtures = {
  // The app's WebView for the whole worker, null for the browser projects.
  appWebView: [
    // eslint-disable-next-line no-empty-pattern
    async ({}, use) => {
      if (!APP_MODE) {
        await use(null)
        return
      }
      const attached = await connectAppWebView()
      await use(attached)
      await attached.device.close().catch(() => {})
    },
    { scope: 'worker' },
  ],

  // Create a new isolated context for each test
  context: async ({ browser, appWebView }, use) => {
    if (appWebView) {
      // An earlier test may have killed the app (a cold start); start from the
      // WebView that is there now.
      if (appWebView.page.isClosed()) {
        await appWebView.reattach()
      }
      try {
        await resetAppState(appWebView.page)
      } catch (e) {
        // The page can also close under the reset itself, with the app still running:
        // seen after a stalled emulator restarted systemui, which changes the screen
        // size. Attach to the page there now and reset that.
        if (!appWebView.page.isClosed()) throw e
        noteRecovery(
          'app-webview-closed',
          `the app WebView closed during the reset (${e.message.split('\n')[0]}), re-attached`
        )
        await appWebView.reattach()
        await resetAppState(appWebView.page)
      }
      await use(appWebView.page.context())
      return
    }
    // Create a fresh context for this test with explicitly empty storage
    // This ensures no localStorage/sessionStorage/cookies leak between tests
    const context = await browser.newContext({
      ignoreHTTPSErrors: true, // Useful for local dev environments
      acceptDownloads: true,
      viewport: { width: 1280, height: 720 },
      storageState: { cookies: [], origins: [] }, // Start with blank storage
    })

    console.log(`Created new isolated browser context for test`)

    // Use the context in the test
    await use(context)

    // Clean up the context after the test.
    // Wrap in try-catch: when the homepage breakpoint test creates its own
    // browser.newContext() AND the fixture also has a context, closing both
    // concurrently can trigger a coverage-data race in the CDP layer
    // ("file data stream has unexpected number of bytes"). This is not a
    // test logic failure — the coverage data is already collected and saved.
    try {
      await context.close()
      console.log(`Closed browser context after test`)
    } catch (err) {
      console.warn(`Context close warning (coverage race): ${err.message}`)
    }
  },

  // Add screenshot helper that automatically attaches to test report
  takeScreenshot: async ({ page }, use, testInfo) => {
    const screenshotHelper = async (name, options = {}) => {
      try {
        // Use Buffer instead of writing to shared SCREENSHOTS_DIR. Multiple
        // parallel workers share that directory; a worker running test.afterAll
        // → cleanupScreenshots() can delete the file between page.screenshot()
        // and testInfo.attach(), causing ENOENT. Buffers have no shared state.
        const { path: _ignoredPath, ...screenshotOptions } = options
        const buffer = await page.screenshot({
          fullPage: screenshotOptions.fullPage !== false,
          ...screenshotOptions,
        })
        await testInfo.attach(name, {
          body: buffer,
          contentType: 'image/png',
        })
        console.log(`Screenshot taken and attached: ${name}`)
      } catch (err) {
        console.warn(`Screenshot failed (non-fatal): ${name}: ${err.message}`)
      }
    }

    await use(screenshotHelper)
  },

  // Add the testEmail fixture - basic version that just generates a random test email
  testEmail: async ({ browser }, use) => {
    // Generate a unique test email for this test
    const email = generateUniqueTestEmail()
    console.log(`Using test email: ${email}`)

    // Provide the email to the test
    await use(email)
  },

  // Add existingTestEmail fixture - returns a pre-existing registered user email
  // Use this for tests that need to log in as an already-registered user
  existingTestEmail: async ({ browser }, use) => {
    const email = environment.unmodded_email
    console.log(`Using existing test email: ${email}`)
    await use(email)
  },

  // Function to generate custom test emails with specific prefixes
  getTestEmail: async ({ browser }, use) => {
    // Return a function that generates test emails with custom prefixes
    const emailGenerator = (prefix = 'test') => generateUniqueTestEmail(prefix)
    await use(emailGenerator)
  },

  // Isolated test environment per test file (for parallel execution).
  // Reads pre-generated environment data from test-envs.json.
  // Environments are created by create-test-env.php before the test run.

  testEnv: [
    // eslint-disable-next-line no-empty-pattern
    async ({}, use, testInfo) => {
      // Derive prefix from filename: test-modtools-hold-release.spec.js -> mtholdrelease
      const filename = path.basename(testInfo.file, '.spec.js')
      const prefix = filename
        .replace('test-modtools-', 'mt')
        .replace('test-', '')
        .replace(/-/g, '')

      // Create isolated test environment on demand via the status API.
      // The API calls create-test-env.php which is idempotent.
      // Playwright container uses host network, so use localhost:8081 (mapped port)
      const statusUrl = process.env.STATUS_API_URL || 'http://localhost:8081'
      try {
        const resp = await fetch(`${statusUrl}/api/tests/env/${prefix}`)
        if (resp.ok) {
          const env = await resp.json()
          console.log(
            `Test environment created: group=${env.group.name}, mod=${env.mod.email}`
          )
          await use(env)
          return
        }
        console.warn(
          `Failed to create test env for "${prefix}": ${
            resp.status
          } ${await resp.text()}`
        )
      } catch (error) {
        console.error(`Test env API error for "${prefix}": ${error.message}`)
      }

      // Fall back to shared FreeglePlayground environment
      console.log('Falling back to shared FreeglePlayground environment')
      await use({
        group: { id: null, name: 'FreeglePlayground' },
        group2: { id: null, name: 'FreeglePlayground2' },
        mod: { id: null, email: 'testmod@test.com' },
        user: { id: null, email: 'test@test.com' },
        user2: { id: null, email: 'test3@test.com' },
        messages: { offer: null, wanted: null },
        pending: { offer: null, wanted: null },
        chats: { user2user: null, user2mod: null },
      })
    },
    { scope: 'test' },
  ],

  // Override the page fixture to use our isolated context
  page: async ({ context, appWebView }, use, testInfo) => {
    let page
    if (appWebView) {
      // The app's one page, already reset by the context fixture. Relative paths
      // resolve against the app's origin, as baseURL would for a context of our own.
      page = appWebView.page
      const rawGoto = page.goto.bind(page)
      page.goto = (url, options) =>
        rawGoto(
          /^[a-z]+:/i.test(url) ? url : new URL(url, APP_ORIGIN + '/').href,
          options
        )
      console.log(`Using the app WebView page at ${page.url()}`)
    } else {
      page = await newPageWithRetry(context)
      console.log(`Created new page in isolated context`)
    }

    // From the first request: a lost script chunk is what gotoAndVerify
    // reloads for (see utils/app-mount.js).
    trackFailedLoads(page)

    // Enable coverage collection only in Chromium. Not in the app: the WebView's
    // script URLs are the bundle's own, which the coverage reporter cannot map back
    // to sources, and the project's coverage comes from the browser run.
    let coverageStarted = false
    if (!appWebView && context.browser().browserType().name() === 'chromium') {
      try {
        await Promise.all([
          page.coverage.startJSCoverage({
            resetOnNavigation: false,
          }),
          page.coverage.startCSSCoverage({
            resetOnNavigation: false,
          }),
        ])
        coverageStarted = true
        console.log('Coverage collection started')
      } catch (error) {
        console.warn('Failed to start coverage collection:', error.message)
      }
    }

    // Playwright reads JS coverage once, when it is stopped, and V8 reports
    // only the scripts it still holds. A page left by a hard navigation keeps
    // its coverage until garbage collection runs, so a file's covered lines
    // moved from run to run with nothing changed (GroupSelect 20 or 1 of 26,
    // ModYesterday 23 or 0 of 25). Flush before each test-driven navigation:
    // stop, hand the entries to the reporter, start again.
    const flushCoverage = async (reason) => {
      if (!coverageStarted) return
      let stopped = false
      try {
        const result = await Promise.race([
          Promise.all([
            page.coverage.stopJSCoverage(),
            page.coverage.stopCSSCoverage(),
          ]),
          new Promise((resolve) => setTimeout(resolve, 10000)),
        ])
        if (!Array.isArray(result)) {
          // Still running: leave it to the end-of-test collection.
          console.warn(`Coverage flush before ${reason} timed out`)
          return
        }
        stopped = true
        const [jsCoverage, cssCoverage] = result
        const coverage = [...jsCoverage, ...cssCoverage]
        if (coverage.length > 0) {
          await addCoverageReport(coverage, test.info())
        }
      } catch (error) {
        console.warn(`Coverage flush before ${reason} failed:`, error.message)
        if (!stopped) return
      }
      try {
        await Promise.all([
          page.coverage.startJSCoverage({ resetOnNavigation: false }),
          page.coverage.startCSSCoverage({ resetOnNavigation: false }),
        ])
      } catch (error) {
        coverageStarted = false
        console.warn('Coverage could not restart:', error.message)
      }
    }
    for (const method of ['goto', 'reload']) {
      const original = page[method].bind(page)
      page[method] = async (...args) => {
        await flushCoverage(method)
        return original(...args)
      }
    }

    // Google's sign-in script throws inside its own callbacks when Google's service answers it
    // with an error (seen as "Error: pa" after a 400 from accounts.google.com). That is no fault
    // of ours, and it failed whichever spec was collecting page errors at that moment. A spec's
    // pageerror listener never sees an error whose top stack frame is in that script; one thrown
    // by our code, even when Google's script called it, still reaches it.
    const isGoogleSignInError = (error) => {
      const topFrame = (error?.stack || '')
        .split('\n')
        .find((line) => /^\s*at /.test(line))
      return /accounts\.google\.com\/gsi\//.test(topFrame || '')
    }
    for (const method of ['on', 'once', 'addListener']) {
      const original = page[method].bind(page)
      page[method] = (event, listener) => {
        if (event !== 'pageerror') {
          return original(event, listener)
        }
        return original(event, (error) => {
          if (isGoogleSignInError(error)) {
            console.log(
              `[page error from Google sign-in, ignored] ${error.message}`
            )
            return
          }
          return listener(error)
        })
      }
    }

    // Create a logging proxy for the page
    const loggingPage = logger.createLoggingPage(page)

    const consoleErrors = []
    const navigationEvents = []

    // Define the original allowed console error patterns (using regex)
    const originalAllowedErrorPatterns = [
      /API count went negative/, // Not visible to client and can happen during navigation.
      /%cssr:error%c Could not find one or more icon/, // Can legitimately happen in SSR.
      /Not signed in with the identity provider/, // Not available in test.
      /Provider's accounts list is empty/, // Google Pay related error - can happen in test.
      /The given origin is not allowed for the given client ID/, // Not available in test.
      /Failed to load resource: the server responded with a status of 404.*api\/message\/\d+/, // Message API 404 errors can happen during normal operation.
      /Failed to load resource: the server responded with a status of 404.*api\/user\/\d+/, // User API 404 errors can happen during cleanup.
      /Failed to load resource: the server responded with a status of 404.*api\/chat\//, // Chat API 404 errors when chat rooms are deleted between test runs.
      /Failed to load resource: the server responded with a status of 404.*api\/location\/resolve/, // An item search that finds nothing asks whether the word is a place ("Hertfordshire"). 404 is the answer "no", and the page handles it.
      /Failed to load resource: the server responded with a status of 404.*api\/session/, // Session API 404 can happen when trying to logout when not logged in.
      /Failed to load resource: the server responded with a status of 404.*delivery\.localhost/, // Delivery service 404 errors for missing images can happen during normal operation.
      /Failed to load resource: the server responded with a status of 404.*\/\d+w/, // Responsive image width-variant (e.g. /320w) not generated in the test image env — same class as the delivery.localhost image 404 above.
      /FedCM get\(\) rejects with/, // Not available in test
      /Error retrieving a token./, // Also related to GSI FedCM, not available in test
      /FedCM well-known file/, // FedCM well-known file fetch errors — Chrome FedCM API not available in Docker test environment
      /Hydration completed but contains mismatches/, // Not ideal, but not visible to user
      /ResizeObserver loop limit exceeded/, // Non-critical UI warning
      // NOTE: Do NOT add a broad Sentry catch-all — Sentry errors are critical. Only specific known patterns below.
      /tuimg_0/i, // Allow any error mentioning tuimg_0 (case-insensitive)
      /delivery\.localhost.*tuimg_0/i, // Specific delivery service tuimg_0 errors
      /stripe\.com/i, // Ignore any Stripe-related errors during testing (case-insensitive)
      /Failed to load resource.*stripe/i, // Specific stripe resource loading errors
      /The request has been aborted/, // Can happen during navigation.
      /Failed to load resource: the server responded with a status of 403/, // Ad or social sign-in related 403s are expected
      /Failed to load resource: the server responded with a status of 503/, // Server unavailable during startup
      /Failed to load resource: net::ERR_ABORTED/, // Can happen during page navigation when requests are cancelled
      /Failed to load resource: net::ERR_CONNECTION_REFUSED/, // Can happen when server is starting up
      /Failed to load resource: net::ERR_NAME_NOT_RESOLVED/, // External CDNs (Facebook, Google, etc.) not DNS-resolvable in isolated Docker test environment
      // EmailValidator asks dns.google whether a typed domain resolves, and
      // ignores the answer if the lookup fails - see the empty catch in
      // checkValidDomain(). So a failure to reach it can never be a fault in
      // our code, but it is not always ERR_NAME_NOT_RESOLVED above: a run on
      // 2026-08-19 failed a ModTools test on ERR_SOCKET_NOT_CONNECTED to that
      // same host. Allow the host rather than chase error codes.
      /Failed to load resource.*dns\.google/,
      /ERR_NETWORK_CHANGED/, // Docker bridge interface churn mid-request in the test environment
      /has been blocked by CORS policy/, // CORS errors can happen in test environments due to ads
      // Can happen in test environments. Newer headless Chromium (Playwright
      // 1.62+) reports "Error connecting to Credential Management service"
      // instead of "The user agent does not support public key credentials".
      /Failed to save credentials NotSupportedError/,
      /Error connecting to Credential Management service/,
      /Refused to frame/, // Can happen in test.
      /Failed to load resource.*sentry/, // Sentry errors can happen in test environments
      /Error in map idle TypeError: Cannot read properties of undefined \(reading '_leaflet_pos'\)/, // Leaflet map errors in test environment
      /\[Exc?eption for Sentry\]:.*TypeError: Cannot read properties of undefined \(reading '_leaflet_pos'\)/, // Sentry capturing leaflet errors
      /\[Exc?eption for Sentry\]:.*\(Error: \w+\)/, // Sentry capturing minified errors (e.g., "Error: oa")
      /accounts\.google\.com\/gsi/, // Google authentication/sign-in errors in test
      // LoginModal.vue reports to Sentry when Google's own script has not
      // drawn its button 21 seconds after the modal opened (GOOGLE_WAIT_MS
      // plus four draw checks). In Docker that script arrives late or not at
      // all, so a login modal left open under load trips it. Nothing of ours
      // is involved, as with the FedCM and gstatic entries around this one.
      // The report itself is tested where it can be controlled: the "Google
      // button" tests in tests/unit/components/LoginModal.spec.js check that it
      // fires, that it waits while the script is loading, and that closing the
      // modal stops it.
      /\[Exc?eption for Sentry\]:.*Google sign-in button did not draw/,
      /malformed JSON response:.*Error 400 \(Bad Request\)/, // Google API malformed JSON responses
      // CSP (Content Security Policy) violations - common in development/testing
      /Refused to apply inline style because it violates the following Content Security Policy directive/,
      /Content Security Policy directive.*style-src/,
      /Either the 'unsafe-inline' keyword.*is required to enable inline execution/,
      // V2 API expected error responses during normal flows
      /Failed to load resource: the server responded with a status of 409.*api\/user/, // 409 Conflict when registering an existing email (expected in reply flow)
      /Failed to load resource: the server responded with a status of 401.*api\/tryst/, // 401 when not logged in (tryst requires auth)
      /Failed to load resource: the server responded with a status of 401.*api\/session/, // 401 when checking session while not logged in
      /TrustedScript/, // Vite dev server HMR uses eval() which triggers Trusted Types CSP
      /Failed to load resource.*freegle-dev-local/, // Freegle dev site may not be running during ModTools tests
      /Failed to load resource: the server responded with a status of 404.*api\/modtools\//, // modtools endpoints not yet in Go API
      /\[Exc?eption for Sentry\]:.*\/modtools\/modconfig/, // modconfig endpoint not yet in Go API
      /\[Exc?eption for Sentry\]:.*Page not found:/, // Go API 404 for unimplemented endpoints (e.g. /dashboard) captured by Sentry — not a code bug
      /Only one navigator\.credentials\.get request may be outstanding at one time/, // FedCM concurrent credential requests in test
      /The provider's accounts list fetch resulted in an error response code/, // FedCM (Google Sign-In) accounts-list fetch to accounts.google.com returned an error — Chrome identity machinery talking to Google's service, not app code; same class as the FedCM entries above/below
      /The provider's FedCM config file fetch resulted in an error response code/, // The config-file sibling of the accounts-list entry above: Chrome fetching Google's FedCM config, nothing of ours. Listing only one of the pair let the other turn the Together page red.
      /useOurModal show problem/, // Race condition fixed in useOurModal.js (nextTick) - allow until container rebuild
      /Failed to load resource: the server responded with a status of 500.*api\/user/, // Transient 500 on user API — app retries automatically
      /Failed to load resource: the server responded with a status of 500.*connect\.facebook\.net/, // Facebook SDK transient 500 errors
      /Refused to execute script from.*connect\.facebook\.net.*MIME type/, // Facebook SDK MIME type error when returning error page
      /net::ERR_NETWORK_CHANGED/, // Transient network change during image load (delivery.localhost) — not a code bug
      /The fetch of the well-known file resulted in a network error: ERR_NETWORK_CHANGED/, // FedCM well-known file fetch fails when network changes transiently in Docker test environment
      /compute-pressure is not allowed/, // YouTube player Permissions-Policy violation — external script, not our code
      /\[Exc?eption for Sentry\]:.*SpinButton.*callback not called/, // Bootstrap-Vue SpinButton internal timing error — component issue, not user-visible
      /\[Exc?eption for Sentry\]:.*focus-trap must have at least one container/, // focus-trap timing error during rapid modal open/close in test environment — not reproducible at human interaction speed
      /\[CRITICAL-CLIENT-ERROR\].*focus-trap must have at least one container/, // focus-trap causes Nuxt error page during modal transition — transient, suppressed in production via useSuppressException
      /Failed to fetch dynamically imported module.*\.localhost/, // Transient network error loading JS chunks from local dev server under parallel test load — not a production code bug
      /net::ERR_SOCKET_NOT_CONNECTED.*delivery\.ilovefreegle\.org/, // External CDN not accessible in local/Docker test environments
      /Failed to load resource.*delivery\.ilovefreegle\.org/, // External CDN not accessible in local/Docker test environments
      /Failed to load resource.*yesterday\.ilovefreegle\.org/, // ModYesterday.vue polls the live Yesterday backup host directly (real prod system, not part of the CI Docker stack) — its response code depends on that system's own restore/refresh cycle, outside test control
      /Failed to load resource.*connect\.facebook\.net/, // Facebook SDK — external script the app runs fine without; container network transiently fails to reach it
      /Failed to load resource.*gstatic\.com/, // Google Sign-In assets — external script the app runs fine without; container network transiently fails to reach it
      /Your focus-trap must have at least one container/, // Bootstrap Vue focus-trap error during modal transitions (transient, non-critical)
      /Failed to load resource.*adtrafficquality\.google.*sodar/, // Google CSE script internally calls sodar (ad traffic quality) — external service, not our code
    ]

    if (APP_MODE) {
      originalAllowedErrorPatterns.push(...APP_ALLOWED_ERROR_PATTERNS)
    }

    // Initialize the working copy of allowed error patterns
    const allowedErrorPatterns = [...originalAllowedErrorPatterns]

    // Method to add additional allowed error patterns for specific tests
    page.addAllowedErrorPattern = (pattern) => {
      if (pattern instanceof RegExp) {
        allowedErrorPatterns.push(pattern)
      } else if (typeof pattern === 'string') {
        // If a string is provided, convert it to a RegExp that matches the exact string
        allowedErrorPatterns.push(
          new RegExp(pattern.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
        )
      } else {
        throw new TypeError('Error pattern must be a RegExp or string')
      }
    }

    // Method to reset allowed error patterns back to the original set
    page.resetAllowedErrorPatterns = () => {
      // Reset to original patterns by copying from the original array
      allowedErrorPatterns.length = 0
      allowedErrorPatterns.push(...originalAllowedErrorPatterns)
      console.log(
        `Reset allowed error patterns to original set (${originalAllowedErrorPatterns.length} patterns)`
      )
    }

    // Helper to check if an error message matches any allowed pattern
    const isAllowedError = (errorText) => {
      return allowedErrorPatterns.some((pattern) => pattern.test(errorText))
    }

    // Put the page's own console in the test log. Until now only the postMessage
    // fixture did, so a login that never completed left no trace of why: the
    // errors, warnings, reloads, chunk failures and "Login failed" lines were
    // all in the browser and nowhere else. Errors the suite already allows
    // (Google and FedCM noise, several hundred a run) are left out.
    page.on('console', (message) => {
      const type = message.type()
      const text = message.text()
      const interesting =
        type === 'warning' ||
        /reload|chunk|Login failed/i.test(text) ||
        (type === 'error' && !isAllowedError(text))
      if (interesting) {
        console.log(`[page console ${type}] ${text.substring(0, 500)}`)
      }
    })

    // Track console errors and fail immediately on critical ones
    page.on('console', async (message) => {
      if (message.type() === 'error') {
        // Combine text and location to match the format shown in test output
        let fullErrorText = message.text()
        const location = message.location()
        if (location && location.url) {
          const locationStr =
            location.lineNumber !== undefined
              ? `${location.url}:${location.lineNumber}`
              : location.url
          fullErrorText += ` (at ${locationStr})`
        }

        // Try to extract stack trace from console arguments. Only worth the
        // two round trips into the renderer when the error is one that will
        // fail the test: the stack goes into that failure message and
        // nowhere else, and the allowed Google/FedCM noise alone is several
        // hundred errors a run.
        let stackTrace = ''
        try {
          const args = isAllowedError(fullErrorText) ? [] : message.args()
          if (args.length > 0) {
            // Look for Error objects in the arguments that might contain stack traces
            for (const arg of args) {
              const argValue = await arg.jsonValue().catch(() => null)
              if (argValue && typeof argValue === 'object' && argValue.stack) {
                stackTrace = `\nStack trace:\n${argValue.stack}`
                break
              }
            }

            // If no stack found in args, try to get stack from the first argument
            if (!stackTrace) {
              const firstArg = await args[0]
                .evaluate((obj) => {
                  if (obj instanceof Error) return obj.stack
                  if (typeof obj === 'string' && obj.includes('\n    at '))
                    return obj
                  return null
                })
                .catch(() => null)

              if (firstArg) {
                stackTrace = `\nStack trace:\n${firstArg}`
              }
            }
          }
        } catch (e) {
          // Ignore errors when trying to extract stack trace
        }

        const fullErrorWithStack = fullErrorText + stackTrace

        consoleErrors.push({
          text: fullErrorWithStack,
          location,
        })

        // Check if this is a critical (not allowed) error and fail immediately
        if (!isAllowedError(fullErrorText)) {
          // Include recent API error details so CI artifacts show what actually happened
          const recentApiErrors = apiErrors
            .slice(-5)
            .map(
              (e) =>
                `  ${e.method} ${e.url} → ${e.status}` +
                (e.responseBody
                  ? ` | ${e.responseBody.substring(0, 200)}`
                  : '') +
                (e.requestBody
                  ? ` | Body: ${e.requestBody.substring(0, 200)}`
                  : '')
            )
            .join('\n')
          const apiContext = recentApiErrors
            ? `\nRecent API errors:\n${recentApiErrors}`
            : ''

          console.error('CRITICAL CONSOLE ERROR DETECTED:', fullErrorWithStack)
          if (apiContext) {
            console.error(apiContext)
          }
          throw new Error(
            `Critical console error detected: ${fullErrorWithStack}${apiContext}`
          )
        }
      }
    })

    // Track navigation events for debugging (no timer — Playwright's own
    // test timeout at 600s handles stuck tests reliably without the race
    // conditions inherent in a custom setTimeout-based inactivity timer).
    page.on('framenavigated', (frame) => {
      if (frame === page.mainFrame()) {
        const isHardNavigation =
          !frame._loaderId || frame._loaderId !== frame._lastLoaderId
        const url = frame.url()
        const timestamp = new Date().toISOString()
        const navType = isHardNavigation ? 'HARD' : 'SOFT'

        navigationEvents.push({
          type: navType,
          url,
          timestamp,
        })

        console.log(`[${timestamp}] [NAVIGATION:${navType}] ${url}`)
      }
    })

    // Micro-volunteering is national, so every member older than a week is invited to
    // it, in a modal over the first page they open. The seeded test members are that
    // old, and the invite would cover whatever a test is about to click. Record a
    // recent ask so the invite waits; the reply gate does not depend on this.
    await page.addInitScript(() => {
      try {
        const misc = JSON.parse(localStorage.getItem('misc') || '{}')
        misc.vals = misc.vals || {}
        if (!misc.vals.microvolunteeringlastask) {
          misc.vals.microvolunteeringlastask = new Date().toISOString()
          localStorage.setItem('misc', JSON.stringify(misc))
        }
      } catch {
        // No storage (e.g. an opaque origin): nothing to do.
      }
    })

    // Detect Nuxt SSR error pages on every load — catches cases where direct
    // page.goto() bypasses gotoAndVerify. Logs a [CRITICAL-SSR-ERROR] marker
    // that the CI "Evaluate overall test results" step scans for and surfaces
    // even when the test suite passes overall.
    page.on('load', () => {
      // Fire-and-forget — never throw from an event handler.
      // Use a short timeout so a slow/stuck renderer doesn't compound the problem.
      Promise.race([
        page.locator('body').textContent({ timeout: 2000 }),
        new Promise((resolve) => setTimeout(() => resolve(''), 2000)),
      ])
        .then((bodyText) => {
          if (bodyText && bodyText.includes('Something went wrong')) {
            console.error(
              `[CRITICAL-SSR-ERROR] Nuxt SSR error page at ${page.url()}`
            )
          }
        })
        .catch(() => {})
    })

    // Detect client-side "Something went wrong" error pages (Vue-rendered, not
    // caught by the load handler above). Runs inside the browser via addInitScript
    // so it survives client-side navigations. Uses a debounced MutationObserver to
    // avoid false positives during partial renders.
    await page.addInitScript(() => {
      // addInitScript runs in all frames including cross-origin iframes (e.g. YouTube
      // embeds). Bail out in subframes so we only report errors from the Nuxt app.
      try {
        /* c8 ignore next */ if (window !== window.top) return
      } catch {
        // Accessing window.top can throw in cross-origin contexts
        return
      }
      let t = null
      const obs = new MutationObserver(() => {
        clearTimeout(t)
        t = setTimeout(() => {
          if (document.body?.textContent?.includes('Something went wrong')) {
            // Include enough error detail so the allowlist can distinguish
            // known transient errors (e.g. focus-trap) from real bugs.
            const errorDetail =
              document.body?.textContent?.match(
                /"message":"([^"]{0,200})"/
              )?.[1] || ''
            console.error(
              '[CRITICAL-CLIENT-ERROR] client-side error page at ' +
                location.href +
                (errorDetail ? ' | ' + errorDetail : '')
            )
          }
        }, 200)
      })
      // document.documentElement may be null when addInitScript runs before HTML
      // is parsed (early navigation events). Guard against the TypeError.
      if (document.documentElement) {
        obs.observe(document.documentElement, {
          childList: true,
          subtree: true,
        })
      } else {
        window.addEventListener('DOMContentLoaded', () => {
          if (document.documentElement) {
            obs.observe(document.documentElement, {
              childList: true,
              subtree: true,
            })
          }
        })
      }
    })

    // Track API error responses with full request details for diagnostics.
    // Browser console only shows "Failed to load resource: 400" with no method,
    // body, or response — this captures everything needed to debug.
    //
    // IMPORTANT: Push entry to array SYNCHRONOUSLY (before any await) so the
    // console error handler can see it. The browser fires 'console' and
    // 'response' events near-simultaneously for failed requests — if we await
    // response.text() before pushing, the entry won't be in apiErrors when
    // the console handler throws.
    const apiErrors = []
    page.on('response', async (response) => {
      const status = response.status()
      const url = response.url()

      // Only track API errors (4xx/5xx) on our own API endpoints
      if (status >= 400 && url.includes('/api')) {
        const request = response.request()
        const entry = {
          timestamp: new Date().toISOString(),
          method: request.method(),
          url,
          status,
        }

        // Capture request body synchronously (postData() is sync)
        if (request.method() !== 'GET') {
          try {
            entry.requestBody = request.postData()
          } catch {
            // postData() can fail for some request types
          }
        }

        // Push to array IMMEDIATELY so console handler can see it
        apiErrors.push(entry)

        // Then fetch response body asynchronously and update the entry
        try {
          entry.responseBody = await response.text().catch(() => null)
        } catch {
          // response.text() can fail if response was aborted
        }

        console.log(
          `[API ERROR] ${entry.method} ${url} → ${status}` +
            (entry.responseBody
              ? ` | Response: ${entry.responseBody.substring(0, 200)}`
              : '') +
            (entry.requestBody
              ? ` | Request: ${entry.requestBody.substring(0, 200)}`
              : '')
        )
      }
    })

    // Access captured API errors (method, URL, request body, response body)
    page.apiErrors = () => apiErrors

    // Methods to access console errors
    page.consoleErrors = () => consoleErrors

    // Methods to access navigation data
    page.navigationEvents = () => navigationEvents

    // Get navigation history as a formatted string for debugging
    page.getNavigationHistory = () => {
      if (navigationEvents.length === 0) {
        return 'No navigation events recorded'
      }

      return navigationEvents
        .map((event) => `[${event.timestamp}] [${event.type}] ${event.url}`)
        .join('\n')
    }

    // Get navigation summary with counts
    page.getNavigationSummary = () => {
      const hardNavigations = navigationEvents.filter(
        (event) => event.type === 'HARD'
      )
      const softNavigations = navigationEvents.filter(
        (event) => event.type === 'SOFT'
      )

      return {
        total: navigationEvents.length,
        hardCount: hardNavigations.length,
        softCount: softNavigations.length,
        hard: hardNavigations,
        soft: softNavigations,
        all: navigationEvents,
      }
    }

    // Method to get all console errors grouped by allowed vs non-allowed
    page.getErrorSummary = () => {
      const allowed = consoleErrors.filter((err) => isAllowedError(err.text))
      const notAllowed = consoleErrors.filter(
        (err) => !isAllowedError(err.text)
      )

      return {
        allowed,
        notAllowed,
        total: consoleErrors.length,
        allowedCount: allowed.length,
        notAllowedCount: notAllowed.length,
      }
    }

    page.gotoAndVerify = async (path, options = {}) => {
      const timeout = options.timeout || timeouts.navigation.default
      const maxRetries = options.maxRetries || 3
      const waitUntil = options.waitUntil || 'domcontentloaded'

      // waitUntil:'load' blocks until ALL resources (GA, Maps, social SDKs) finish.
      // External scripts are blocked in CI, so 'load' hangs for the full 202500ms
      // timeout on every navigation — burning test budgets and causing flaky failures.
      // Two days were lost diagnosing this. Do not re-introduce it.
      if (options.waitUntil === 'load') {
        throw new Error(
          "[gotoAndVerify] waitUntil:'load' is banned. External scripts never " +
            "complete in CI, causing 202500ms navigation hangs. Use 'domcontentloaded'."
        )
      }

      for (let attempt = 1; attempt <= maxRetries; attempt++) {
        let failStep = 'none'
        try {
          console.log(
            `[gotoAndVerify] Navigating to ${path} timeout=${timeout}ms waitUntil=${waitUntil} attempt=${attempt}/${maxRetries}`
          )

          // Navigate with timeout and configurable waitUntil strategy.
          // Default 'load' waits for all resources; 'domcontentloaded' is faster
          // for pages with external resources (e.g., Stripe, PayPal) that may be slow in CI.
          failStep = 'page.goto'
          const navigatedAt = Date.now()
          await page.goto(path, { timeout, waitUntil })
          console.log(`[gotoAndVerify] page.goto done for ${path}`)

          // Wait for page to finish hydrating (loading spinner to disappear)
          // The LoadingIndicator component is always in the DOM but uses opacity for visibility.
          // We check if it's actually VISIBLE (opacity > 0), not just present in DOM.
          // Can't use Playwright's toBeVisible assertion since that doesn't check opacity.
          failStep = 'loading-indicator'
          const loadingIndicator = page.locator('.loading-indicator')
          if ((await loadingIndicator.count()) > 0) {
            await base.expect(loadingIndicator).toHaveCSS('opacity', '0')
          }
          console.log(`[gotoAndVerify] loading-indicator done for ${path}`)

          // Verify page content is visible
          failStep = 'body-visible'
          const body = page.locator('body')
          await base.expect(body).toBeVisible({
            timeout: Math.min(timeout, 30000),
          })

          // Wait for the client app to have mounted, which is the point by
          // which the route's own chunk has been imported and run. A test
          // that only loads a page and checks its title would otherwise end,
          // and stop coverage, before hydration reached that chunk, and the
          // page's source file then appears in the coverage report on some
          // runs and not others. A page that lost a script chunk during the
          // load never mounts; this reloads it once and otherwise fails here,
          // naming the lost URLs, rather than carrying on to selector waits
          // that cannot succeed (see utils/app-mount.js).
          failStep = 'hydration'
          await waitForAppMount(page, path, navigatedAt)

          // Check if page contains error messages
          failStep = 'content-check'
          const errorTextContent = await body.textContent()

          // Check for general error message
          if (errorTextContent.includes('Something went wrong')) {
            // Log critical marker — picked up by CI Evaluate step even when tests pass
            console.error(
              `[CRITICAL-SSR-ERROR] Nuxt SSR error page at ${path} (gotoAndVerify attempt ${attempt}/${maxRetries})`
            )
            // Take a screenshot of the error page — bounded so this can't hang indefinitely
            try {
              await page.screenshot({
                path: getScreenshotPath(`error-page-${Date.now()}.png`),
                fullPage: true,
                timeout: 15000,
              })
            } catch (ssErr) {
              console.warn(
                `[gotoAndVerify] error-page screenshot failed: ${ssErr.message}`
              )
            }

            // Extract the "Error was" text if present
            let errorDetails = ''
            const errorWasMatch = errorTextContent.match(
              /Error was[:\s]*(.*?)(?=\n|$)/i
            )
            if (errorWasMatch) {
              errorDetails = ` - Error was: ${errorWasMatch[1].trim()}`
              console.log(
                `[gotoAndVerify] Error details: ${errorWasMatch[1].trim()}`
              )
            }

            throw new Error(
              `Page loaded with 'Something went wrong' error message at ${path}${errorDetails}`
            )
          }

          // Check for 404 error message
          if (
            errorTextContent.includes("Oh no! That page doesn't seem to exist")
          ) {
            // Take a screenshot of the 404 page — bounded timeout
            try {
              await page.screenshot({
                path: getScreenshotPath(`404-error-${Date.now()}.png`),
                fullPage: true,
                timeout: 15000,
              })
            } catch (ssErr) {
              console.warn(
                `[gotoAndVerify] 404-page screenshot failed: ${ssErr.message}`
              )
            }
            throw new Error(
              `Page loaded with '404 page not found' error message at ${path}`
            )
          }
        } catch (error) {
          console.error(
            `[gotoAndVerify] FAILED step='${failStep}' path='${path}' attempt=${attempt}/${maxRetries}: ${error.message.substring(
              0,
              300
            )}`
          )

          // Take a screenshot if navigation fails — bounded so this can't hang indefinitely
          try {
            await page.screenshot({
              path: getScreenshotPath(`navigation-error-${Date.now()}.png`),
              fullPage: true,
              timeout: 15000,
            })
          } catch (screenshotError) {
            console.warn(
              `[gotoAndVerify] navigation-error screenshot failed: ${screenshotError.message}`
            )
          }

          // Log current page state for debugging
          try {
            const currentUrl = page.url()
            const currentTitle = await page.title()
            console.log(
              `[gotoAndVerify] State after failure: URL=${currentUrl} title="${currentTitle}"`
            )
          } catch (debugError) {
            console.warn(
              `[gotoAndVerify] Could not get page state: ${debugError.message}`
            )
          }

          // Check if it's a connection refused error (dev server not running)
          if (error.message.includes('ERR_CONNECTION_REFUSED')) {
            throw new Error(
              `Cannot connect to dev server at ${path}. Make sure the dev server is running`
            )
          }

          // Check if it's a retryable connection/navigation error. A page
          // that did not mount has already had its one reload, and its
          // message names the lost loads, so it is not retried again here
          // whatever error text it quotes.
          const isRetryable =
            !error.message.startsWith('App did not mount') &&
            (error.message.includes('ERR_CONNECTION_RESET') ||
              error.message.includes('ERR_SOCKET_NOT_CONNECTED') ||
              error.message.includes('ERR_NETWORK_CHANGED') ||
              error.message.includes('net::ERR_') ||
              error.message.includes('Execution context was destroyed') ||
              error.message.includes('is interrupted by another navigation') ||
              error.message.includes(
                'Target page, context or browser has been closed'
              ))

          if (isRetryable && attempt < maxRetries) {
            console.log(
              `[gotoAndVerify] Retryable error on attempt ${attempt}, waiting before retry...`
            )
            await new Promise((resolve) =>
              setTimeout(resolve, 1000 * Math.pow(2, attempt - 1))
            )
            continue
          }

          // Re-throw with more context
          throw new Error(`Failed to navigate to ${path}: ${error.message}`)
        }

        // If no error, then this navigation succeeded - no need to keep retrying.
        console.log(`[gotoAndVerify] SUCCESS path='${path}'`)
        break
      }

      // If we get here, navigation succeeded - return the page
      return page
    }

    // Internal method to handle teardown with error handling
    const performTeardown = async (options = {}) => {
      const timeout = options.timeout || timeouts.teardown.networkIdle
      try {
        // Clear browser storage before ending the test.
        // Wrapped in Promise.race — page.evaluate() hangs indefinitely when
        // the Chrome renderer is unresponsive (same failure mode as clearSessionData).
        try {
          await Promise.race([
            page
              .evaluate(() => {
                try {
                  // Check if localStorage is accessible before trying to clear it
                  if (typeof Storage !== 'undefined' && window.localStorage) {
                    localStorage.clear()
                    console.log('LocalStorage cleared during teardown')
                  }
                } catch (e) {
                  console.warn('Could not clear localStorage:', e.message)
                }

                try {
                  // Check if sessionStorage is accessible before trying to clear it
                  if (typeof Storage !== 'undefined' && window.sessionStorage) {
                    sessionStorage.clear()
                    console.log('SessionStorage cleared during teardown')
                  }
                } catch (e) {
                  console.warn('Could not clear sessionStorage:', e.message)
                }

                // Safe IndexedDB cleanup
                if (window.indexedDB) {
                  try {
                    // Add common database names that might be used in the application
                    // This approach is more reliable than indexedDB.databases() which is not widely supported
                    const possibleDBNames = [
                      'localforage',
                      'keyval-store',
                      'firebaseLocalStorageDb',
                      'iznik-db', // Add app-specific DB names
                      'app-state',
                      'user-data',
                    ]

                    for (const dbName of possibleDBNames) {
                      try {
                        console.log(`Attempting to delete IndexedDB: ${dbName}`)
                        indexedDB.deleteDatabase(dbName)
                      } catch (e) {
                        // Silent fail is acceptable for DB deletion attempts
                      }
                    }
                  } catch (e) {
                    // Ignore IndexedDB errors during cleanup
                  }
                }

                // Clear all cookies via JavaScript as an extra precaution
                try {
                  if (document.cookie) {
                    const cookies = document.cookie.split(';')
                    cookies.forEach((cookie) => {
                      const name = cookie.split('=')[0].trim()
                      document.cookie = `${name}=; expires=Thu, 01 Jan 1970 00:00:00 GMT; path=/;`
                    })
                    console.log('Cookies cleared during teardown')
                  }
                } catch (e) {
                  console.warn('Could not clear cookies:', e.message)
                }
              })
              .catch((e) => {
                // Only log if it's not a SecurityError about localStorage access
                if (
                  !e.message.includes('localStorage') &&
                  !e.message.includes('Access is denied')
                ) {
                  console.warn(`Storage cleanup error: ${e.message}`)
                }
              }),
            new Promise((resolve) => setTimeout(resolve, 5000)),
          ])
        } catch (err) {
          // Log but continue if this fails
          console.warn(`Unable to clear page storage: ${err.message}`)
        }

        // Don't use networkidle - the app has background polling that prevents idle state
        await page.waitForLoadState('domcontentloaded', { timeout })
        return true
      } catch (error) {
        console.warn(`Teardown warning: ${error.message}`)
        // Take a screenshot if network doesn't become idle — guarded with
        // a timeout because page.screenshot() also hangs on an unresponsive renderer.
        await Promise.race([
          page
            .screenshot({
              path: getScreenshotPath(`teardown-warning-${Date.now()}.png`),
            })
            .catch(() => {}),
          new Promise((resolve) => setTimeout(resolve, 5000)),
        ])
        return false
      }
    }

    // Public method for manual teardown invocation
    page.waitForTeardown = async (options = {}) => {
      return await performTeardown(options)
    }

    // Copy all custom methods from the original page to the logging page
    Object.keys(page).forEach((key) => {
      if (typeof page[key] === 'function' && !loggingPage[key]) {
        loggingPage[key] = page[key]
      }
    })

    // Override methods that need both the original page and logging functionality
    loggingPage.gotoAndVerify = page.gotoAndVerify
    loggingPage.waitForTeardown = page.waitForTeardown

    // Add configuration options for the logger
    console.log('Command logging enabled for Playwright tests')
    logger.configure({
      enabled: true,
      timestampFormat: 'simple',
      level: 'normal',
    })

    // Every test gets a brand-new context with no cookies and empty storage
    // (see the context fixture above), so nobody is signed in and there is no
    // app page open yet. Do not call logoutIfLoggedIn() here: on about:blank
    // it waits its full ten seconds for a logout button that cannot exist and
    // then loads the homepage, and across 205 tests that was 36 of the 80
    // minutes of test time in a profiled run. The one thing it did for the
    // test is kept: in-flight requests can still answer 401 while a test
    // signs in and out, and specs are written against that being allowed.
    page.addAllowedErrorPattern(
      /Failed to load resource: the server responded with a status of 401/
    )
    console.log('Fresh context, nobody signed in')

    // Freeze-detection heartbeat. Sends a trivial page.evaluate() every 8s with a
    // 35s timeout. If the renderer stops responding the spec file is appended to
    // /tmp/playwright-freeze-specs.txt so the status container can re-run it in a
    // fresh Playwright process, and the page is closed to abort the frozen test in
    // seconds rather than waiting for the 600s test timeout.
    //
    // The timeout is 35s to avoid false positives: page.evaluate() can legitimately
    // block for >20s under heavy parallel load (11 workers competing for CPU).
    // Genuine V8 renderer freezes are indefinite, so 35s is still enough to
    // distinguish real freezes from transient CPU starvation.
    const FREEZE_SPECS_FILE = '/tmp/playwright-freeze-specs.txt'
    let heartbeatTimer = null
    let heartbeatBusy = false
    let heartbeatFreezeDetected = false
    heartbeatTimer = setInterval(async () => {
      if (heartbeatFreezeDetected || page.isClosed()) {
        clearInterval(heartbeatTimer)
        heartbeatTimer = null
        return
      }
      if (heartbeatBusy) return // previous check still in flight — skip this tick
      heartbeatBusy = true
      try {
        await Promise.race([
          page.evaluate(() => 1),
          new Promise((_resolve, reject) =>
            setTimeout(() => reject(new Error('freeze')), 35000)
          ),
        ])
      } catch (err) {
        // Only treat as a renderer freeze if the race was won by OUR 35s timeout
        // sentinel. page.evaluate() can also throw immediately (e.g. "Execution
        // context was destroyed" during a navigation) — that is healthy renderer
        // behaviour, not a freeze. Treating any exception as a freeze produces
        // false positives that abort tests unnecessarily.
        const isOurTimeout = err && err.message === 'freeze'
        if (isOurTimeout && !heartbeatFreezeDetected && !page.isClosed()) {
          heartbeatFreezeDetected = true
          clearInterval(heartbeatTimer)
          heartbeatTimer = null
          console.error(
            `[FREEZE-DETECTED] Renderer unresponsive in ${testInfo.file}`
          )
          try {
            fs.appendFileSync(FREEZE_SPECS_FILE, testInfo.file + '\n')
          } catch {}
          // The app's WebView is its only page; closing it would close the app.
          if (!appWebView) {
            try {
              await page.close()
            } catch {}
          }
        }
      } finally {
        heartbeatBusy = false
      }
    }, 8000)

    // Wrap the use() call in a try-catch block to add automatic screenshot capturing
    try {
      // Call use() with the logging page instead of the original page
      await use(loggingPage)

      // Log navigation summary at the end of successful tests
      const navSummary = loggingPage.getNavigationSummary()
      console.log(
        `Navigation summary: ${navSummary.total} total (${navSummary.hardCount} hard, ${navSummary.softCount} soft)`
      )
    } catch (error) {
      // Take a full page screenshot on any test failure — bounded timeout prevents hang on unresponsive renderer
      const screenshotPath = getScreenshotPath(`test-failure-${Date.now()}.png`)
      await loggingPage
        .screenshot({ path: screenshotPath, fullPage: true, timeout: 15000 })
        .catch(() => {})

      // Log the navigation history on failure for debugging
      console.log('Navigation history:')
      console.log(loggingPage.getNavigationHistory())

      // Log the error with screenshot info
      console.error(
        `Test failed: ${error.message}\nScreenshot saved to: ${screenshotPath}`
      )

      // Re-throw the error to fail the test
      throw error
    } finally {
      // Disarm the heartbeat. Setting the flag FIRST ensures any async heartbeat
      // callback that is already in-flight (e.g. awaiting page.evaluate() during
      // teardown) will see heartbeatFreezeDetected=true and skip freeze detection.
      // clearInterval alone doesn't cancel an in-flight async callback.
      heartbeatFreezeDetected = true
      if (heartbeatTimer) {
        clearInterval(heartbeatTimer)
        heartbeatTimer = null
      }

      // Stop coverage collection and save results before teardown.
      // Wrap CDP coverage stops in a Promise.race timeout — if the Chrome
      // renderer is unresponsive the stop calls never return, hanging the
      // entire afterEach hook indefinitely (same failure mode as clearSessionData).
      if (coverageStarted) {
        try {
          const coverageTimeout = new Promise((resolve) =>
            setTimeout(resolve, 10000)
          )
          const coverageResult = await Promise.race([
            Promise.all([
              page.coverage.stopJSCoverage(),
              page.coverage.stopCSSCoverage(),
            ]),
            coverageTimeout,
          ])

          if (Array.isArray(coverageResult)) {
            const [jsCoverage, cssCoverage] = coverageResult
            // Combine coverage data
            const coverage = [...jsCoverage, ...cssCoverage]
            if (coverage.length > 0) {
              // Add coverage data to monocart-reporter using the proper API
              await addCoverageReport(coverage, test.info())
              console.log(`Collected ${coverage.length} coverage entries`)
            }
          } else {
            console.warn(
              'Coverage collection timed out (renderer unresponsive) — skipping'
            )
          }
        } catch (error) {
          console.warn('Failed to collect coverage data:', error.message)
        }
      }

      // Always perform teardown operations, regardless of test success/failure
      await performTeardown()
    }
  },
}

if (APP_MODE) {
  // The app's WebView is the page under test, but a flow with a second member (the
  // reply fixtures open a fresh context for them) needs a browser: a headless
  // Chromium against the web front end, which run.sh names in TEST_BASE_URL. It is
  // launched on first use, so a worker that never needs it never pays for it.
  fixtures.browser = [
    // eslint-disable-next-line no-empty-pattern
    async ({}, use) => {
      const { chromium } = require('playwright')
      let launched = null
      const launch = async () => {
        if (!launched) {
          launched = await chromium.launch({
            headless: true,
            args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-gpu'],
          })
        }
        return launched
      }
      const webBaseURL =
        process.env.TEST_BASE_URL || 'http://freegle-prod-local.localhost'
      const proxy = {
        newContext: async (options = {}) => {
          const b = await launch()
          return b.newContext({
            baseURL: webBaseURL,
            ignoreHTTPSErrors: true,
            ...options,
          })
        },
        browserType: () => chromium,
        contexts: () => (launched ? launched.contexts() : []),
        close: async () => {
          if (launched) await launched.close()
        },
      }
      await use(proxy)
      await proxy.close().catch(() => {})
    },
    { scope: 'worker' },
  ]
}

const test = base.test.extend(fixtures)

// Add a global hook to cleanup screenshots after all tests
test.afterAll(async () => {
  // Only clean up if the tests succeeded
  if (process.exitCode === undefined || process.exitCode === 0) {
    await cleanupScreenshots()
  } else {
    console.log('Tests failed, keeping screenshots for debugging')
  }
})

// Progress tracking functions
// Define our extended test with custom fixtures
const testWithFixtures = test.extend({
  postMessage: async ({ page, setNewUserPassword, testEnv }, use) => {
    /**
     * Helper function to post a message to Freegle
     * @param {Object} options - Configuration options for posting
     * @param {string} options.type - The type of post ('OFFER' or 'WANTED')
     * @param {string} options.item - The item title/name
     * @param {string} options.description - The item description
     * @param {string} options.postcode - The postcode for the item (defaults to testEnv postcode)
     * @param {string} options.email - The email to use for posting
     * @returns {Promise<{id: string|null, description: string}>} - Information about the created post
     */
    const postMessage = async (options) => {
      const {
        type = 'OFFER',
        item = 'test post - please delete',
        description = `Created by automated test at ${new Date().toISOString()}`,
        postcode = testEnv?.postcode || environment.postcode,
        email,
        deadline,
        mobile = false,
      } = options

      if (!email) {
        throw new Error('Email is required for posting a message')
      }

      // The mobile flow is asked for (mobile: true) or arrived at: /give and /ask send a
      // phone-sized screen (the app, or a mobile viewport) to /<type>/mobile/photos.
      let mobileFlow = mobile
      const mobileBase =
        type.toLowerCase() === 'wanted' ? '/ask/mobile' : '/give/mobile'
      const desktopItemInput = page.locator(
        '[id^="what"], .type-input, input[placeholder*="give"]'
      )
      if (!mobileFlow) {
        // Navigate to the correct page based on type
        const startPath = type.toLowerCase() === 'wanted' ? '/ask' : '/give'
        await page.gotoAndVerify(startPath, {
          timeout: timeouts.navigation.initial,
          waitUntil: 'domcontentloaded',
          maxRetries: 1,
        })
        await Promise.race([
          desktopItemInput
            .waitFor({ state: 'visible', timeout: timeouts.ui.appearance })
            .catch(() => {}),
          page
            .waitForURL(/\/mobile\/photos/, { timeout: timeouts.ui.appearance })
            .catch(() => {}),
        ])
        mobileFlow = /\/mobile\/photos/.test(page.url())
      }

      if (mobileFlow) {
        // Mobile flow: /<type>/mobile/photos → skip → details → (give: options) →
        // whereami, which has postcode, email and the submit button on one page.
        if (!page.url().includes(`${mobileBase}/photos`)) {
          await page.gotoAndVerify(`${mobileBase}/photos`, {
            timeout: timeouts.navigation.initial,
            waitUntil: 'domcontentloaded',
            maxRetries: 1,
          })
        }

        // Skip the photo upload step
        const skipLink = page.locator('button').filter({ hasText: /skip/i })
        await skipLink.waitFor({
          state: 'visible',
          timeout: timeouts.ui.appearance,
        })
        await skipLink.click()

        // Fill item and description on the details page
        await page.waitForURL(new RegExp(`${mobileBase}/details`), {
          timeout: timeouts.navigation.default,
        })

        const mobileItemInput = page.locator('#item-name')
        await mobileItemInput.waitFor({
          state: 'visible',
          timeout: timeouts.ui.appearance,
        })
        await mobileItemInput.fill(item)

        const mobileDescInput = page.locator('#description')
        await mobileDescInput.fill(description)

        // Click Next to proceed (ask: whereami; give: options, then whereami)
        const mobileNextBtn = page.locator('button.btn', { hasText: 'Next' })
        await mobileNextBtn.waitFor({
          state: 'visible',
          timeout: timeouts.ui.appearance,
        })
        await mobileNextBtn.click()

        if (type.toLowerCase() !== 'wanted') {
          // Options page: delivery "Maybe" (the UX telemetry spec expects that one choice), no
          // deadline unless one is asked for.
          await page.waitForURL(/\/give\/mobile\/options/, {
            timeout: timeouts.navigation.default,
          })
          const maybeDelivery = page.locator('.toggle-btn:has-text("Maybe")')
          await maybeDelivery.waitFor({
            state: 'visible',
            timeout: timeouts.ui.appearance,
          })
          await maybeDelivery.click()
          if (deadline) {
            const setDeadlineButton = page.locator(
              '.toggle-btn:has-text("Set deadline")'
            )
            await setDeadlineButton.waitFor({
              state: 'visible',
              timeout: timeouts.ui.appearance,
            })
            await setDeadlineButton.click()
            const deadlineInput = page.locator('input[type="date"]').first()
            await deadlineInput.waitFor({
              state: 'visible',
              timeout: timeouts.ui.appearance,
            })
            await deadlineInput.fill(deadline)
          }
          const optionsNext = page
            .locator('button.w-100')
            .filter({ hasText: 'Next' })
          await optionsNext.waitFor({
            state: 'visible',
            timeout: timeouts.ui.appearance,
          })
          await optionsNext.click()
        }

        await page.waitForURL(new RegExp(`${mobileBase}/whereami`), {
          timeout: timeouts.navigation.default,
        })

        // Postcode, email, and submit are all on the mobile whereami page —
        // fall through to the shared postcode-entry code below, skipping the
        // desktop-only second "Next" and whoami navigation.
      } else {
        // Verify we're on the correct page
        const pageTitle = await page.title()
        base.expect(pageTitle).toContain(type.toUpperCase())

        // Fill in the item type using fill() — triggers Vue v-model via input event
        const itemInput = desktopItemInput
        await itemInput.click()
        await itemInput.fill(item)

        // Fill in the post details
        await page.waitForSelector(
          '[id^="description"], textarea.description, textarea.form-control',
          { timeout: timeouts.ui.appearance }
        )

        // Fill description using fill() instead of type() with delay
        const descInput = page.locator(
          '[id^="description"], textarea.description, textarea.form-control'
        )
        await descInput.click()
        await descInput.fill(description)

        // Wait for Vue reactivity to process the form changes and make the Next button available
        // This replaces the fixed 2000ms wait with a responsive check
        await page.waitForFunction(
          () => {
            // Check both mobile and desktop buttons using textContent instead of :has-text()
            const allButtons = document.querySelectorAll('.btn, button')
            let mobileBtn = null
            let desktopBtn = null

            for (const btn of allButtons) {
              if (btn.textContent && btn.textContent.includes('Next')) {
                // Check if it's a mobile button (has d-md-none parent or class)
                if (
                  btn.closest('.d-block.d-md-none') ||
                  btn.classList.contains('d-md-none')
                ) {
                  mobileBtn = btn
                }
                // Check if it's a desktop button (has d-none.d-md-flex parent or class)
                if (
                  btn.closest('.d-none.d-md-flex') ||
                  (btn.classList.contains('d-none') &&
                    btn.classList.contains('d-md-flex'))
                ) {
                  desktopBtn = btn
                }
                // If we can't determine mobile vs desktop, treat as general button
                if (!mobileBtn && !desktopBtn) {
                  mobileBtn = btn // Default to treating as mobile (disabled check)
                }
              }
            }

            return (
              (mobileBtn && !mobileBtn.disabled) ||
              (desktopBtn && desktopBtn.offsetParent !== null)
            )
          },
          null,
          { timeout: timeouts.ui.appearance }
        )

        // Click the Next/Continue button to go to location page
        // Playwright's click() auto-scrolls the element into view
        await page.locator('.next-btn:has-text("Next")').click()
      }

      // Fill in location details
      await page.waitForSelector('.pcinp, input[placeholder="Type postcode"]', {
        timeout: timeouts.ui.appearance,
      })

      // Fill in the postcode
      await page
        .locator('.pcinp, input[placeholder="Type postcode"]')
        .fill(postcode)

      // Wait for the location to be confirmed using locator.waitFor()
      const confirmationIcon = page.locator(
        '.validation-tick, .text-success.fa-bh, .fa-check-circle, .v-icon[icon="check-circle"]'
      )
      await confirmationIcon.waitFor({
        state: 'visible',
        timeout: timeouts.api.default,
      })

      // Desktop only: click Next to advance from whereami to whoami/options page.
      // Mobile flow has postcode, email, and submit all on one page — no Next click needed.
      if (!mobileFlow) {
        await page.locator('.next-btn:has-text("Next")').click()
      }

      // For OFFER posts, handle the /give/options page (delivery and deadline options)
      // WANTED posts go directly to whoami (no options page)
      if (!mobileFlow && type.toUpperCase() === 'OFFER') {
        console.log(
          'Handling /give/options page - inline deadline and delivery options'
        )

        // Wait for the options page to load
        await page.waitForURL(/\/give\/options/, {
          timeout: timeouts.navigation.default,
        })

        // Set "Maybe" for delivery (it's a toggle button, not modal)
        const maybeDeliveryButton = page.locator(
          '.toggle-btn:has-text("Maybe")'
        )
        await maybeDeliveryButton.waitFor({
          state: 'visible',
          timeout: timeouts.ui.appearance,
        })
        await maybeDeliveryButton.click()
        console.log('Clicked "Maybe" for delivery option')

        if (deadline) {
          // Click "Set a deadline" and fill the date
          const setDeadlineButton = page.locator(
            '.toggle-btn:has-text("Set deadline")'
          )
          await setDeadlineButton.waitFor({
            state: 'visible',
            timeout: timeouts.ui.appearance,
          })
          await setDeadlineButton.click()
          const deadlineInput = page.locator('input[type="date"]').first()
          await deadlineInput.waitFor({
            state: 'visible',
            timeout: timeouts.ui.appearance,
          })
          await deadlineInput.fill(deadline)
          console.log(`Set deadline to: ${deadline}`)
        } else {
          // "No deadline" should be selected by default, but click it to be sure
          const noDeadlineButton = page.locator(
            '.toggle-btn:has-text("No deadline")'
          )
          await noDeadlineButton.waitFor({
            state: 'visible',
            timeout: timeouts.ui.appearance,
          })
          await noDeadlineButton.click()
          console.log('Clicked "No deadline" for deadline option')
        }

        // Click Next to go to email/whoami page (Playwright auto-scrolls)
        await page.locator('.next-btn:has-text("Next")').click()
      }

      // Wait for either the logged-in email display or the email input to appear
      console.log(
        'Waiting for either logged-in email display or email input field to appear'
      )

      const loggedInEmailDisplay = page.locator('text=Your email address is')
      const emailInput = page
        .locator('input[name="email"], input.email, input[type="email"]')
        .first()
      // The mobile whereami page shows no email section at all to a signed-in
      // member: its submit button simply becomes available.
      const mobileSubmitReady = page
        .locator('button:has-text("Freegle it!")')
        .first()

      // Wait once for whichever of the states renders. On desktop they are a
      // v-if/v-else pair in PostLoggedInEmail.vue, so only one ever exists.
      // Two racing waitFor() calls would leave the loser polling the page in
      // the background for its whole timeout after the winner had resolved.
      let winner
      try {
        let candidates = loggedInEmailDisplay.or(emailInput)
        if (mobileFlow) {
          candidates = candidates.or(mobileSubmitReady)
        }
        await candidates
          .filter({ visible: true })
          .first()
          .waitFor({ state: 'visible', timeout: timeouts.ui.appearance })
        if (await loggedInEmailDisplay.isVisible()) {
          winner = 'loggedIn'
        } else if (await emailInput.isVisible()) {
          winner = 'notLoggedIn'
        } else {
          winner = 'loggedInMobile'
        }
      } catch {
        winner = null
      }

      if (winner === 'loggedInMobile') {
        console.log('Signed in on the mobile flow: no email to enter')
      } else if (winner === 'loggedIn') {
        console.log('User is already logged in, skipping email input')

        // Assert that the displayed email matches the one passed to the function
        const emailDisplay = page.locator('p.text--large strong')
        const displayedEmail = await emailDisplay.textContent()
        console.log(
          `Found displayed email: "${displayedEmail}", expected: "${email}"`
        )
        if (displayedEmail !== email) {
          // Wrong user is logged in - clear session so the page reactively
          // switches to the email input form, then fill in the correct email.
          console.log(
            `Wrong user logged in (${displayedEmail}), clearing session to use ${email}`
          )
          await logoutIfLoggedIn(page, false)

          // Wait for the email input to appear as the page reacts to logout
          const retryEmailInput = page
            .locator('input[name="email"], input.email, input[type="email"]')
            .first()
          await retryEmailInput.waitFor({
            state: 'visible',
            timeout: timeouts.ui.appearance,
          })
          await retryEmailInput.click()
          await retryEmailInput.fill(email)
          console.log(`Filled email ${email} after clearing wrong session`)
        } else {
          console.log(`Verified displayed email matches expected: ${email}`)
        }
      } else if (winner === 'notLoggedIn') {
        console.log('User not logged in, filling email input')

        // Fill in our generated test email
        await emailInput.click()
        await emailInput.fill(email)
      } else {
        throw new Error(
          'Neither logged-in email display nor email input appeared within timeout'
        )
      }

      // No debug screenshot here: nothing reads it (the directory is cleared
      // after a passing run and a failing test gets Playwright's own
      // screenshot and trace), and a full-page capture under load cost up
      // to a second per post.

      // Wait for validation to complete and the button to appear using web assertions
      console.log(
        'Waiting for Freegle it button to appear after email validation'
      )
      const freegleButton = page
        .locator('button:has-text("Freegle it!")')
        .first()

      // Wait for button to be visible
      await freegleButton.waitFor({
        state: 'visible',
        timeout: timeouts.api.default,
      })

      console.log('Button appeared, submit')

      // Wait for Vue to attach event handlers by checking the button is enabled
      await base.expect(freegleButton).toBeEnabled({
        timeout: timeouts.ui.appearance,
      })

      // Set up console listener to capture browser errors
      const consoleMessages = []
      const consoleListener = (msg) => {
        const msgType = msg.type()
        const msgText = msg.text()
        if (
          msgType === 'error' ||
          msgType === 'warning' ||
          msgText.includes('Error')
        ) {
          consoleMessages.push(`[${msgType}] ${msgText}`)
          console.log(`BROWSER CONSOLE [${msgType}]: ${msgText}`)
        }
      }
      page.on('console', consoleListener)

      // Click the Submit/Post button to finalize
      console.log('=== POST-SUBMISSION NAVIGATION DEBUG START ===')
      console.log('Current URL before submit button click:', page.url())

      // Click without force: true — Playwright's default actionability checks
      // ensure the button is stable and receiving events. With force: true, the
      // click can land before Vue has attached the @click handler, especially
      // on client-only rendered pages.
      await freegleButton.click()
      console.log('Submit button clicked successfully')

      // Wait for page url to contain myposts
      console.log('Waiting for navigation to My Posts page')
      console.log('Current URL before waitForURL:', page.url())

      const myPostsUrl = /\/myposts/

      try {
        // Add additional logging during the wait
        const startTime = Date.now()
        console.log(
          `Starting waitForURL at ${startTime} with timeout: ${timeouts.navigation.default}ms`
        )

        await page.waitForURL(myPostsUrl, {
          timeout: timeouts.navigation.default,
        })

        const endTime = Date.now()
        console.log(
          `Navigation completed successfully after ${endTime - startTime}ms`
        )
        console.log('Final URL after navigation:', page.url())
      } catch (navigationError) {
        const currentTime = Date.now()
        console.log('=== NAVIGATION TIMEOUT DEBUG ===')
        console.log('Navigation failed with error:', navigationError.message)
        console.log('Current URL at timeout:', page.url())
        console.log('Expected URL pattern:', myPostsUrl)
        console.log('Time elapsed during navigation attempt:', currentTime)

        // Log all captured console messages
        console.log('=== CAPTURED BROWSER CONSOLE MESSAGES ===')
        if (consoleMessages.length === 0) {
          console.log('No error/warning messages captured')
        } else {
          consoleMessages.forEach((msg, i) => {
            console.log(`Console message ${i + 1}: ${msg}`)
          })
        }
        console.log('=== END BROWSER CONSOLE MESSAGES ===')

        // Check page state at timeout
        try {
          const title = await page.title()
          console.log('Current page title:', title)
        } catch (e) {
          console.log('Could not get page title:', e.message)
        }

        // Check if there are any visible loading indicators
        try {
          const loadingElements = await page
            .locator(
              '[data-testid="loading"], .spinner, .loading, [aria-label*="loading" i]'
            )
            .count()
          console.log('Loading elements visible:', loadingElements)
        } catch (e) {
          console.log('Could not check loading elements:', e.message)
        }

        // Check if there are any error messages visible (including NoticeMessage component)
        try {
          const errorElements = await page
            .locator('.error, .alert-danger, [role="alert"], .notice--danger')
            .count()
          console.log('Error elements visible:', errorElements)
          if (errorElements > 0) {
            const errorText = await page
              .locator('.error, .alert-danger, [role="alert"], .notice--danger')
              .first()
              .textContent()
            console.log('First error message text:', errorText)
          }
        } catch (e) {
          console.log('Could not check error elements:', e.message)
        }

        // Also check for any text containing common error keywords
        try {
          const errorKeywords = await page
            .locator('text=/Something went wrong|Error|failed|not allowed/i')
            .count()
          console.log('Error keyword elements:', errorKeywords)
        } catch (e) {
          console.log('Could not check error keywords:', e.message)
        }

        // Check compose store debug info if on whoami page
        try {
          const debugElement = page.locator('.debug-compose-state')
          const debugExists = (await debugElement.count()) > 0
          console.log('Debug element exists:', debugExists)
          if (debugExists) {
            const messageCount =
              await debugElement.getAttribute('data-message-count')
            const hasApi = await debugElement.getAttribute('data-has-api')
            const postcodeId =
              await debugElement.getAttribute('data-postcode-id')
            const messageValid =
              await debugElement.getAttribute('data-message-valid')
            const postcodeValid = await debugElement.getAttribute(
              'data-postcode-valid'
            )
            const loggedIn = await debugElement.getAttribute('data-logged-in')
            const emailValid =
              await debugElement.getAttribute('data-email-valid')
            console.log('=== COMPOSE STORE DEBUG ===')
            console.log('Message count:', messageCount)
            console.log('Has $api:', hasApi)
            console.log('Postcode ID:', postcodeId)
            console.log('Message valid:', messageValid)
            console.log('Postcode valid:', postcodeValid)
            console.log('Logged in:', loggedIn)
            console.log('Email valid:', emailValid)
            console.log('=== END COMPOSE STORE DEBUG ===')
          } else {
            console.log(
              'Debug element NOT found - checking page HTML for client-only wrapper...'
            )
            const pageHtml = await page.content()
            const hasClientOnly = pageHtml.includes('client-only')
            console.log('Page has client-only wrapper:', hasClientOnly)
          }

          // Check localStorage for compose store data (always)
          const localStorageData = await page.evaluate(() => {
            const composeData = localStorage.getItem('compose')
            try {
              return composeData ? JSON.parse(composeData) : null
            } catch (e) {
              return { error: e.message, raw: composeData?.substring(0, 500) }
            }
          })
          console.log('=== LOCALSTORAGE COMPOSE DEBUG ===')
          console.log(
            'Compose store in localStorage:',
            JSON.stringify(localStorageData, null, 2)
          )
          console.log('=== END LOCALSTORAGE DEBUG ===')
        } catch (e) {
          console.log('Could not check compose store debug:', e.message)
        }

        console.log('=== END NAVIGATION TIMEOUT DEBUG ===')
        throw navigationError
      }

      console.log('=== POST-SUBMISSION NAVIGATION DEBUG END ===')

      // Check for the posted item (no success screenshot: see the note above
      // the email step; the full-page capture of /myposts averaged over a
      // second and peaked at eight under load).
      // Look for the message card which uses .message-card class (with hyphen)
      const messageCard = page
        .locator(`.message-card:has-text("${item}")`)
        .first()
      await messageCard.waitFor({
        state: 'visible',
        timeout: timeouts.ui.appearance,
      })

      // Try to extract the post ID from the message card's data-message-id attribute
      let postId = null
      try {
        postId =
          (await messageCard.getAttribute('data-message-id')) ||
          (await messageCard.getAttribute('data-id')) ||
          (await messageCard.getAttribute('id'))

        if (postId) {
          console.log(`Successfully created post with ID: ${postId}`)
        }
      } catch (error) {
        console.log(
          'Post appears to be created but could not find details:',
          error.message
        )
      }

      // Set password to default test password in NewUserInfo component
      await setNewUserPassword()

      // Run content check so the new message gets contentcheck_checked_at set
      // and becomes visible in the ModTools pending queue immediately.
      try {
        const statusUrl = process.env.STATUS_API_URL || 'http://localhost:8081'
        const ccResp = await fetch(
          `${statusUrl}/api/utility/run-contentcheck`,
          { method: 'POST' }
        )
        if (!ccResp.ok) {
          console.warn(
            `postMessage: run-contentcheck returned ${ccResp.status} — message may be hidden in pending queue`
          )
        }
      } catch (e) {
        console.warn(
          `postMessage: run-contentcheck failed — message may be hidden in pending queue: ${e.message}`
        )
      }

      // Return information about the post
      return {
        id: postId,
        item,
        description,
      }
    }

    await use(postMessage)
  },

  waitForNuxtPageLoad: async ({ page }, use) => {
    const waitForNuxtPageLoad = async (options = {}) => {
      const timeout = options.timeout || 30000
      return await page.waitForFunction(
        () => {
          return (
            document.title !== 'Starting Nuxt... | Nuxt' &&
            document.title !==
              'Error while loading Nuxt. Please check console and fix errors. | Nuxt' &&
            document.title.length > 0 &&
            document.body?.textContent?.includes('Loading... Stuck here') ===
              false
          )
        },
        null,
        { timeout }
      )
    }
    await use(waitForNuxtPageLoad)
  },

  findAndClickButton: async ({ page }, use) => {
    const findAndClickButton = async (selectors, options = {}) => {
      for (const selector of selectors) {
        const modifiedSelector = `${selector}:not([disabled]):not([disabled="true"])`
        const button = page.locator(modifiedSelector)
        if (
          (await button.count()) > 0 &&
          (await button.isVisible({ timeout: 5000 }).catch(() => false))
        ) {
          await button.click()
          return true
        }
      }
      return false
    }
    await use(findAndClickButton)
  },

  setupTestPage: async ({ page }, use) => {
    const setupTestPage = async (options = {}) => {
      await page.setViewportSize(
        options.viewport || { width: 1280, height: 800 }
      )
      await page.gotoAndVerify(options.path || '/', {
        timeout: timeouts.navigation.initial,
        maxRetries: 1,
      })
      if (options.waitForLoad !== false) {
        await page.waitForFunction(
          () => {
            return (
              document.title !== 'Starting Nuxt... | Nuxt' &&
              document.title !==
                'Error while loading Nuxt. Please check console and fix errors. | Nuxt' &&
              document.title.length > 0 &&
              document.body?.textContent?.includes('Loading... Stuck here') ===
                false
            )
          },
          null,
          { timeout: options.timeout || 30000 }
        )
      }
    }
    await use(setupTestPage)
  },

  takeTimestampedScreenshot: async ({ page }, use) => {
    const takeTimestampedScreenshot = async (description, options = {}) => {
      const timestamp = options.timestamp || Date.now()
      const path = getScreenshotPath(`${description}-${timestamp}.png`)
      return await page.screenshot({ path, fullPage: true, ...options })
    }
    await use(takeTimestampedScreenshot)
  },

  // Approve a post as the admin test mod, through the Go API. A fresh member's
  // post is Pending (message_submit.go: an auto-joined member has no posting
  // status), so it never reaches the browse or explore lists for anyone else.
  // A test that replies from a list has to approve its post first. Leaves the
  // browser logged out on the Freegle site.
  approvePost: async ({ page, testEnv }, use) => {
    const approvePost = async (msgId) => {
      if (!msgId) {
        throw new Error('A message id is required to approve a post')
      }
      // The Freegle site and ModTools are different origins with their own
      // stored logins. Log the poster out of the Freegle site first, or they
      // are still signed in there afterwards and see their own post with no
      // Reply button.
      await logoutIfLoggedIn(page)
      await loginViaModTools(page, testEnv.mod.email)
      const jwt = await page.evaluate(() => {
        const auth = JSON.parse(localStorage.getItem('auth') || '{}')
        return auth?.auth?.jwt
      })
      if (!jwt) {
        throw new Error('No JWT after ModTools login, cannot approve the post')
      }
      // There is no approve queue: PATCH /message with Restore is the moderator action
      // that sets a post Approved. Authorization is the raw JWT, no "Bearer " prefix.
      // The id must be a JSON number: postMessage returns it as a string, and a quoted
      // id fails the Go body parse with "Invalid request body".
      const response = await page.request.patch(
        `${environment.apiV2BaseUrl}/message`,
        {
          data: { id: Number(msgId), action: 'Restore' },
          headers: { Authorization: jwt },
        }
      )
      if (!response.ok()) {
        throw new Error(
          `Approving post ${msgId} failed: ${response.status()} ${await response.text()}`
        )
      }
      console.log(`[Approve] Post ${msgId} approved as ${testEnv.mod.email}`)
      await logoutIfLoggedIn(page)
      // Back to the Freegle site, signed out, for whatever the test does next.
      await page.goto('/', { waitUntil: 'domcontentloaded' })
    }
    await use(approvePost)
  },

  withdrawPost: async ({ page }, use) => {
    /**
     * Finds a post on the My Posts page and withdraws it
     * @param {Object} options - The withdrawal options
     * @param {string} options.item - The item text to search for
     * @returns {Promise<boolean>} - True if post was withdrawn successfully
     */
    const withdrawPost = async (options) => {
      const { item, expectReplies } = options

      if (!item) {
        throw new Error('Item text is required for withdrawing a post')
      }

      try {
        // Load My Posts page from scratch
        await page.goto('/myposts', {
          timeout: timeouts.navigation.default,
          waitUntil: 'domcontentloaded',
        })

        // Find the post we want to withdraw.
        // Use .card or .message-card (with hyphen, consistent with MyMessage component)
        const postSelector = `.card:has-text("${item}"), .message-card:has-text("${item}")`
        console.log(`Looking for post with selector: ${postSelector}`)
        const postCard = page.locator(postSelector).first()

        await postCard.waitFor({
          state: 'visible',
          timeout: timeouts.ui.appearance,
        })

        console.log(
          `Post card for "${item}" is visible, proceeding with withdrawal`
        )

        // A reply-flow test knows how many replies the poster should see.
        // Check it here: the replies header is what proves the reply reached
        // the poster, and MyMessage's reply code only runs once it renders.
        if (expectReplies) {
          await base
            .expect(postCard.locator('.replies-count'))
            .toHaveText(
              new RegExp(`^\\s*${expectReplies}\\s+repl(y|ies)\\s*$`),
              { timeout: timeouts.api.default }
            )
          await base
            .expect(postCard.locator('.reply-avatar').first())
            .toBeVisible({ timeout: timeouts.ui.appearance })
        }

        // Look for the withdraw button within the post card
        // Note: MyMessage.vue uses .action-btn class, not .btn
        console.log(`Looking for withdraw button in post card for "${item}"`)
        // MyMessage.vue renders the desktop and the phone action bars both,
        // and shows one by breakpoint, so take the visible Withdraw button.
        const withdrawButton = postCard
          .locator(
            '.action-btn:has-text("Withdraw"), .btn:has-text("Withdraw")'
          )
          .filter({ visible: true })
          .first()

        try {
          await withdrawButton.waitFor({
            state: 'visible',
            timeout: timeouts.ui.appearance,
          })
          console.log('Withdraw button found and visible')
        } catch (error) {
          console.log(
            'Withdraw button not found with strict selector, trying broader selector'
          )
          const allButtons = await postCard
            .locator('.action-btn, .btn')
            .allTextContents()
          console.log(
            `Available buttons in post card: ${JSON.stringify(allButtons)}`
          )

          // Try a broader selector
          const broadWithdrawButton = postCard
            .locator('.action-btn, .btn')
            .filter({ hasText: /withdraw/i })
            .filter({ visible: true })
          const broadButtonCount = await broadWithdrawButton.count()
          console.log(`Found ${broadButtonCount} buttons with "withdraw" text`)

          if (broadButtonCount > 0) {
            console.log('Using broader withdraw button selector')
            await broadWithdrawButton
              .first()
              .waitFor({ state: 'visible', timeout: timeouts.ui.appearance })
          } else {
            throw new Error(
              `No withdraw button found. Available buttons: ${JSON.stringify(
                allButtons
              )}`
            )
          }
        }

        // Count before clicking, so the drop can be seen afterwards.
        const postsBeforeWait = await page.locator(postSelector).count()
        console.log(
          `Posts with "${item}" before withdrawing: ${postsBeforeWait}`
        )

        // Ensure button is enabled before clicking
        const isEnabled = await withdrawButton
          .isEnabled({ timeout: 5000 })
          .catch(() => false)
        if (!isEnabled) {
          console.log(
            'Withdraw button is disabled, checking if broad selector button is enabled'
          )
          const broadWithdrawButton = postCard
            .locator('.action-btn, .btn')
            .filter({ hasText: /withdraw/i })
            .filter({ visible: true })
            .first()
          const isBroadEnabled = await broadWithdrawButton
            .isEnabled({ timeout: 5000 })
            .catch(() => false)
          if (!isBroadEnabled) {
            throw new Error('All withdraw buttons are disabled')
          }
          console.log('Using broad selector button instead')
          await broadWithdrawButton.click()
        } else {
          // Click the withdraw button
          console.log('Clicking withdraw button...')
          await withdrawButton.click()
        }

        // The confirmation is OutcomeModal, an async component, so it can
        // arrive late while its chunk loads: wait for it rather than probe with
        // isVisible(), which ignores its timeout. Every withdraw path in
        // MyMessage opens this modal, so its absence fails the withdrawal.
        const dialog = page
          .locator('[role="dialog"], .modal')
          .filter({ visible: true })
          .filter({ has: page.locator('.btn:has-text("Withdraw")') })
          .first()
        await dialog.waitFor({
          state: 'visible',
          timeout: timeouts.ui.appearance,
        })
        console.log('Found withdraw confirmation modal')

        const confirmButton = dialog
          .locator('.btn:has-text("Withdraw")')
          .filter({ visible: true })
          .last()

        // Withdrawing pending posts can cause legitimate "not found" errors when refetching
        page.addAllowedErrorPattern(/the server responded with a status of 404/)

        console.log('Clicking confirmation button in withdraw modal')
        await confirmButton.click()

        // Wait for the list to drop the post. Vue may re-render the whole list
        // rather than detach one card, so watch the count rather than the card.
        // This polls instead of sleeping for fixed settle times: the list
        // usually catches up well inside a second. It is an assertion: a
        // withdrawal that leaves the post on the list has failed, and this
        // used to log a warning and return true. In every green run all the
        // withdrawals dropped the post, so this costs a healthy run nothing.
        await base.expect
          .poll(() => page.locator(postSelector).count(), {
            message: `post "${item}" should leave the list after withdrawing it`,
            timeout: timeouts.api.default,
          })
          .toBeLessThan(postsBeforeWait)
        console.log('✓ Post count decreased - withdrawal successful')

        page.resetAllowedErrorPatterns()
        return true
      } finally {
        // Reset error patterns back to the original set to clean up any temporary patterns
        page.resetAllowedErrorPatterns()
      }
    }

    await use(withdrawPost)
  },

  setNewUserPassword: async ({ page }, use) => {
    /**
     * Sets the password for a new user in the NewUserInfo component
     * @param {string} [password=DEFAULT_TEST_PASSWORD] - The password to set
     * @returns {Promise<boolean>} - True if password was set successfully
     */
    const setNewUserPassword = async (password = DEFAULT_TEST_PASSWORD) => {
      console.log('Looking for password input field to set password')

      try {
        const passwordInput = page
          .locator('input[type="password"]')
          .filter({ visible: true })
        const saveButton = page
          .locator('.btn:has-text("Save")')
          .filter({ visible: true })

        // Check if password input is visible (NewUserInfo component)
        if (
          (await passwordInput.count()) > 0 &&
          (await saveButton.count()) > 0
        ) {
          console.log('Found password input, setting password')
          await passwordInput.type(password)

          // NewUserInfo saves through PATCH /session. Wait for that response
          // rather than a fixed second, so the test moves on as soon as the
          // password really is saved and never before. A save that never
          // happens, or that the server refuses, fails here: later steps log
          // in with this password, and a silent miss would surface there as
          // a confusing login failure.
          const saved = page.waitForResponse(
            (r) =>
              r.request().method() === 'PATCH' &&
              /\/api\/session(\?|$)/.test(r.url()),
            { timeout: timeouts.api.default }
          )
          await saveButton.click()
          let response
          try {
            response = await saved
          } catch (error) {
            error.passwordSaveFailed = true
            throw error
          }
          if (!response.ok()) {
            const error = new Error(
              `Saving the new password failed: PATCH /session returned ${response.status()}`
            )
            error.passwordSaveFailed = true
            throw error
          }
          console.log('Set password successfully')
          return true
        } else {
          console.log('Password input not visible, may not be needed')
          return false
        }
      } catch (error) {
        // Not finding the password box is a normal outcome (the user may not need
        // one). A save that was attempted and failed is not, and must reach the test.
        if (error.passwordSaveFailed) throw error
        console.log('Password input not found or not needed:', error.message)
        return false
      }
    }

    await use(setNewUserPassword)
  },

  replyToMessageWithSignup: async ({ page, browser }, use) => {
    /**
     * Navigates to a message page and replies with signup as a new user
     * @param {Object} options - The reply options
     * @param {string} options.messageId - The message ID to reply to
     * @param {string} options.itemName - The item name to verify on the page
     * @param {string} options.email - The email address to use for signup
     * @param {string} [options.replyMessage] - The reply message text
     * @param {string} [options.collectDetails] - Collection details for OFFER messages
     * @returns {Promise<boolean>} - True if reply was sent successfully
     */
    const replyToMessageWithSignup = async (options) => {
      const {
        messageId,
        itemName,
        email,
        replyMessage = 'I would love to have this item please! I can collect anytime this week.',
        collectDetails = 'I can collect Monday-Friday after 6pm or weekends anytime',
      } = options

      if (!messageId || !itemName || !email) {
        throw new Error(
          'messageId, itemName, and email are required for replying to a message'
        )
      }

      // Create a completely fresh browser context to ensure clean state
      // This is more reliable than trying to clear storage/cookies
      // Use explicit viewport to avoid two-column layout (triggered at width >= 992px AND height <= 800px)
      // The browser fixture, not page.context().browser(): in the app project the
      // page is the app's WebView, and the second member replies from a browser.
      const freshContext = await browser.newContext({
        viewport: { width: 1280, height: 900 },
        storageState: { cookies: [], origins: [] },
      })
      const freshPage = await freshContext.newPage()

      // Capture console logs from the fresh page for debugging.
      // Without this, ReplyStateMachine logs are invisible when the flow fails.
      const freshConsoleMessages = []
      freshPage.on('console', (msg) => {
        const text = msg.text()
        if (
          text.includes('ReplyStateMachine') ||
          text.includes('openChat') ||
          text.includes('fallback') ||
          text.includes('timeout') ||
          msg.type() === 'error'
        ) {
          freshConsoleMessages.push(`[fresh:${msg.type()}] ${text}`)
          console.log(`[FreshContext] ${text}`)
        }
      })

      // Add gotoAndVerify helper to the fresh page
      // Don't use networkidle - the app has background polling that prevents idle state
      freshPage.gotoAndVerify = async (path, options = {}) => {
        const baseUrl =
          process.env.TEST_BASE_URL || 'http://freegle-prod-local.localhost'
        const fullUrl = path.startsWith('http') ? path : `${baseUrl}${path}`
        await freshPage.goto(fullUrl, {
          waitUntil: 'domcontentloaded',
          timeout: options.timeout || 60000,
        })
        return freshPage
      }

      console.log('Created fresh browser context for reply flow')

      // Navigate to the specific message page
      const messageUrl = `/message/${messageId}`
      await freshPage.gotoAndVerify(messageUrl, { maxRetries: 1 })
      console.log(`Navigated to message page: ${messageUrl}`)

      // Wait for the message content to load (the .message-expanded-wrapper contains the loaded message)
      await freshPage
        .locator('.message-expanded-wrapper, .message-expanded-mobile')
        .first()
        .waitFor({
          state: 'visible',
          timeout: timeouts.ui.appearance,
        })
      console.log('Message content loaded')

      // Wait for the Reply button in the app-footer and click it to expand the reply section
      // With viewport height 900px, we avoid the two-column layout so only app-footer button is visible
      const replyButton = freshPage.locator(
        '.app-footer .reply-button:has-text("Reply")'
      )
      await replyButton.waitFor({
        state: 'visible',
        timeout: timeouts.ui.appearance,
      })
      console.log('Reply button visible')

      // Wait for Vue hydration by checking the button is enabled and clickable
      // Don't use networkidle - the app has background polling that prevents idle state
      await freshPage.waitForFunction(
        (selector) => {
          const btn = document.querySelector(selector)
          if (!btn) return false
          // Check button is not disabled and has event handlers attached (Vue hydrated)
          return !btn.disabled && !btn.classList.contains('disabled')
        },
        '.app-footer .reply-button',
        { timeout: timeouts.navigation.default }
      )
      console.log('Reply button hydrated and enabled, attempting click')

      // Click the Reply button with retry — Vue SSR hydration can swallow
      // the first click if event handlers aren't fully attached yet.
      const replyOverlay = freshPage.locator('.reply-overlay')
      const maxReplyRetries = 3

      for (let attempt = 1; attempt <= maxReplyRetries; attempt++) {
        await replyButton.click({ force: attempt > 1 })
        console.log(
          `Clicked Reply button (attempt ${attempt}/${maxReplyRetries})`
        )

        try {
          await replyOverlay.waitFor({
            state: 'visible',
            timeout: attempt < maxReplyRetries ? 5000 : timeouts.ui.appearance,
          })
          console.log('Reply overlay opened')
          break
        } catch (e) {
          if (attempt === maxReplyRetries) {
            throw new Error(
              `Reply overlay did not open after ${maxReplyRetries} attempts`
            )
          }
          console.log(
            `Reply overlay not visible after attempt ${attempt}, retrying...`
          )
        }
      }

      // Wait for the reply textarea to be visible after expanding
      // The textarea is inside client-only and may take time to render
      await freshPage.locator('textarea[name="reply"]').waitFor({
        state: 'visible',
        timeout: timeouts.ui.appearance,
      })

      // Fill in the email field (for non-logged-in users)
      const emailInput = freshPage
        .locator('.test-email-reply-validator input[type="email"]')
        .filter({ visible: true })
      await emailInput.waitFor({
        state: 'visible',
        timeout: timeouts.ui.appearance,
      })
      await emailInput.fill(email)
      console.log(`Filled email: ${email}`)

      // Fill in the reply message
      const replyTextarea = freshPage
        .locator('textarea[name="reply"]')
        .filter({ visible: true })
      await replyTextarea.waitFor({
        state: 'visible',
        timeout: timeouts.ui.appearance,
      })
      await replyTextarea.fill(replyMessage)
      console.log('Filled reply message')

      // Fill in collection details (for OFFER messages)
      const collectTextarea = freshPage
        .locator('textarea[name="collect"]')
        .filter({ visible: true })
      await collectTextarea.waitFor({
        state: 'visible',
        timeout: timeouts.ui.appearance,
      })
      await collectTextarea.fill(collectDetails)
      console.log('Filled collection details')

      // Click the Send button in the reply composer
      const sendReplyButton = freshPage
        .locator('.composer-send-btn')
        .filter({ visible: true })
      await sendReplyButton.waitFor({
        state: 'visible',
        timeout: timeouts.ui.appearance,
      })
      await sendReplyButton.click()
      console.log('Clicked Send reply button')

      // The reply state machine handles authentication for new users automatically:
      // 1. Calls user.add(email) to register the user
      // 2. Joins the message's group
      // 3. Creates the chat and sends the reply
      // 4. Shows a "Welcome to Freegle" modal for new users
      // 5. Navigates to /chats/
      //
      // We need to handle the Welcome modal if it appears, then verify
      // we end up at /chats/ with a chat entry.

      try {
        // Handle the Welcome modal and Contact details modal concurrently
        // with waiting for navigation. The state machine flow is:
        // register → join group → create chat → (maybe show Welcome) → navigate to /chats/
        // Any of these steps can be slow under load, so we handle modals
        // asynchronously while waiting for the URL change.

        // Start handling modals in the background — don't block the URL wait
        const handleModals = async () => {
          // Welcome modal may appear for new users
          const welcomeModal = freshPage.locator('.modal-content').filter({
            hasText: 'Welcome to Freegle',
          })
          try {
            // The modal lives in the reply pane, which the state machine
            // unmounts when it routes to /chats/, so once the chat page is
            // showing there is no modal coming and nothing to close. Stop
            // then, rather than wait the whole modal timeout on the runs
            // where the modal is not shown (67 seconds in a test that
            // otherwise takes 30).
            const arrived = await Promise.race([
              welcomeModal
                .waitFor({ state: 'visible', timeout: 30000 })
                .then(() => true),
              freshPage
                .waitForURL('**/chats/**', { timeout: 30000 })
                .then(() => false),
            ])
            if (!arrived) {
              console.log(
                'Chat page showing with no Welcome to Freegle modal, nothing to close'
              )
              return
            }
            console.log('Welcome to Freegle modal appeared')
            const closeButton = welcomeModal.locator(
              '.btn:has-text("Close and Continue")'
            )
            await closeButton.waitFor({
              state: 'visible',
              timeout: timeouts.ui.appearance,
            })
            // The reply state machine routes to /chats/ by itself, and that
            // unmounts the reply pane this modal lives in. Once the modal has
            // gone there is nothing left to click, so stop then instead of
            // retrying a click against a detached button until the action
            // timeout runs out.
            await Promise.race([
              closeButton.click({ timeout: timeouts.ui.interaction }),
              welcomeModal
                .waitFor({
                  state: 'detached',
                  timeout: timeouts.navigation.default,
                })
                .then(() => {
                  throw new Error('welcome modal was closed by the navigation')
                }),
            ])
            console.log('Clicked Close and Continue')
          } catch (e) {
            console.log(
              `Welcome modal not clicked: ${e.message.split('\n')[0]}`
            )
          }
        }

        // Run modal handling and URL wait concurrently
        const modalPromise = handleModals()
        await freshPage.waitForURL('**/chats/**', {
          timeout: timeouts.navigation.default,
        })
        console.log('Successfully navigated to chats page')
        // Wait for modal handling to finish (it may have already)
        await modalPromise

        // Handle ContactDetailsAskModal if it appears
        try {
          const contactModal = freshPage.locator('.modal-content').filter({
            hasText: 'Contact details',
          })
          await contactModal.waitFor({ state: 'visible', timeout: 3000 })
          console.log('ContactDetailsAskModal appeared, filling postcode')

          const postcodeInput = contactModal.locator(
            'input[placeholder*="postcode"], .pcinp'
          )
          await postcodeInput.waitFor({
            state: 'visible',
            timeout: timeouts.ui.appearance,
          })
          await postcodeInput.fill('EH3 6SS')

          const modalCloseButton = contactModal.locator(
            '.btn-close, .close, button[aria-label="Close"]'
          )
          if ((await modalCloseButton.count()) > 0) {
            await modalCloseButton.click()
          }
          await contactModal.waitFor({
            state: 'detached',
            timeout: timeouts.ui.appearance,
          })
          console.log('ContactDetailsAskModal closed')
        } catch {
          // Modal didn't appear, that's fine
        }

        // Verify a chat entry exists. The background worker may not have
        // processed the reply message yet (processingsuccessful=0 -> lastmsg=0
        // -> ChatListEntry hidden). Navigation to /chats/ is the definitive
        // success indicator, so treat missing chat entries as acceptable.
        try {
          await freshPage.waitForSelector('.chat-entry', {
            timeout: 10000,
          })
          const chatCount = await freshPage
            .locator('.chat-entry')
            .filter({ visible: true })
            .count()
          console.log(`Reply completed successfully, ${chatCount} chat entries`)
        } catch {
          console.log(
            'Chat entry not visible yet (background worker pending) — reply still successful'
          )
        }
        await freshContext.close()
        return true
      } catch (error) {
        console.log('Reply with signup failed:', error.message)
        // Capture current URL and page state for debugging
        try {
          const url = freshPage.url()
          console.log('Page URL at failure:', url)
          if (freshConsoleMessages.length > 0) {
            console.log(
              'Fresh context console logs:',
              freshConsoleMessages.join('\n  ')
            )
          } else {
            console.log(
              'No relevant console messages captured from fresh context'
            )
          }
        } catch {}
        await freshContext.close()
        return false
      }
    }

    await use(replyToMessageWithSignup)
  },
})

// Export our enhanced test function with all fixtures and expect
exports.test = testWithFixtures
exports.expect = base.expect
exports.NUXT_TEST_UTILS_AVAILABLE = NUXT_TEST_UTILS_AVAILABLE
