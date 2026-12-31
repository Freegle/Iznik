// Opening an emailed sign-in link (?u=&k=) still signs the member in, while the key is taken out of
// the address before any other script on the page can read it, and the router does not put it back.
// src and utm_* stay, because the reports use them. / and /donate are rendered on the server, and
// /settings in the browser.
const { test, expect } = require('./fixtures')
const { timeouts } = require('./config')

const KEY = 'made-up-login-key'

for (const path of ['/', '/settings', '/donate']) {
  test(`a sign-in link on ${path} sends the key and leaves it out of the address`, async ({
    page,
    waitForNuxtPageLoad,
  }) => {
    const sent = []
    await page.route(/\/session(\?|$)/, async (route) => {
      const body = route.request().postData() || ''
      if (route.request().method() === 'POST' && body.includes(KEY)) {
        sent.push(JSON.parse(body))
      }
      await route.continue()
    })

    await page.gotoAndVerify(`${path}?u=42&k=${KEY}&src=digest&utm_source=mail`)
    await waitForNuxtPageLoad({ timeout: timeouts.navigation.default })

    await expect
      .poll(() => sent.length, { timeout: timeouts.api.default })
      .toBeGreaterThan(0)
    expect(sent[0]).toMatchObject({ u: '42', k: KEY })

    const search = await page.evaluate(() => window.location.search)
    expect(search).not.toContain(KEY)
    expect(search).toContain('src=digest')
    expect(search).toContain('utm_source=mail')
    const referrerSeen = await page.evaluate(() => document.location.href)
    expect(referrerSeen).not.toContain(KEY)
  })
}
