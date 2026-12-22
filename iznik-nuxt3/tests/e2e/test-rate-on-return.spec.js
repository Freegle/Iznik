/**
 * On arrival, a signed-in member who handed an item over in the last 14 days and has not rated the
 * other person is asked to, in a modal. Shown at most once a day.
 *
 * Who to rate comes from GET /user/unrated; the first part of the test serves that, naming a real
 * member (the one who replied to the post), so the thumbs up goes to the real API. The last part
 * lets the real endpoint answer: this member handed nothing over, so nothing is asked.
 */

const { test, expect } = require('./fixtures')
const { timeouts } = require('./config')
const { loginViaHomepage, logoutIfLoggedIn } = require('./utils/user')

const PATH = '/browse'

function cors(route) {
  return {
    'access-control-allow-origin': route.request().headers().origin || '*',
    'access-control-allow-credentials': 'true',
  }
}

/**
 * Forget the day gate and any skips, so the arrival under test is a first one.
 */
async function resetGate(page) {
  // The init script runs on every document, so the gate and the skips are cleared once per call
  // (marked by `stamp`), not on every arrival: a later arrival must see the gate the first one set.
  const stamp = String(Date.now())
  await page.addInitScript(
    ({ stamp }) => {
      try {
        const marker = 'freegle_rate_on_return_test_' + stamp
        if (!localStorage.getItem(marker)) {
          localStorage.setItem(marker, '1')
          localStorage.removeItem('freegle_rating_nudge_last')
          localStorage.removeItem('freegle_rating_nudge_skipped')
          sessionStorage.removeItem('freegle_rating_nudge_last')
        }
      } catch {
        // No storage: nothing to clear.
      }
    },
    { stamp }
  )
}

async function serveUnrated(page, people) {
  await page.unroute('**/user/unrated*')
  await page.route('**/user/unrated*', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      headers: cors(route),
      body: JSON.stringify(people),
    })
  )
}

function nudge(page) {
  return page.locator('.modal-dialog').filter({ hasText: 'How did it go?' })
}

async function arrive(page) {
  await page.goto(PATH, {
    waitUntil: 'domcontentloaded',
    timeout: timeouts.navigation.default,
  })
}

test.describe('rating-nudge', () => {
  test('a member is asked on arrival, a thumbs up reaches the server, and a day passes before the next ask', async ({
    page,
    testEmail,
    getTestEmail,
    postMessage,
    withdrawPost,
    replyToMessageWithSignup,
  }) => {
    test.setTimeout(timeouts.background * 4)

    const uniqueItem = `rating-nudge-${Date.now()}-${Math.random()
      .toString(36)
      .substr(2, 5)}`

    const result = await postMessage({
      type: 'OFFER',
      item: uniqueItem,
      description: `rating-nudge test post at ${new Date().toISOString()}`,
      email: testEmail,
    })
    expect(result.id).toBeTruthy()

    // Somebody replies, so there is a real member to rate.
    const takerEmail = getTestEmail('taker')
    await logoutIfLoggedIn(page)
    expect(
      await replyToMessageWithSignup({
        messageId: result.id,
        itemName: result.item,
        email: takerEmail,
      })
    ).toBeTruthy()

    await logoutIfLoggedIn(page)
    expect(await loginViaHomepage(page, testEmail)).toBeTruthy()

    // The taker's id is only shown in the chat header. The reply is processed in the background, so
    // the chat can take a while to appear.
    const chatEntry = page.locator('.chat-entry').first()
    let found = false
    for (let attempt = 1; attempt <= 20 && !found; attempt++) {
      await page.gotoAndVerify('/chats')
      try {
        await chatEntry.waitFor({ state: 'visible', timeout: 15000 })
        found = true
      } catch (e) {
        // Not processed yet.
      }
    }
    expect(found).toBeTruthy()
    await chatEntry.click()
    await page.waitForTimeout(timeouts.ui.settleTime)

    const contactDetails = page.locator(
      '.modal-content:has-text("Contact details")'
    )
    try {
      await contactDetails.waitFor({ state: 'visible', timeout: 5000 })
      await contactDetails.locator('button:has-text("Cancel")').click()
      await contactDetails.waitFor({ state: 'hidden', timeout: 5000 })
    } catch (e) {
      // It did not appear.
    }

    const ratings = page
      .locator('.user-ratings')
      .filter({ visible: true })
      .first()
    await ratings.waitFor({ state: 'visible', timeout: timeouts.ui.appearance })
    const takerId = Number(await ratings.getAttribute('data-debug-id'))
    expect(takerId).toBeGreaterThan(0)

    // The server says this member gave the item to the taker.
    await resetGate(page)
    await serveUnrated(page, [
      {
        userid: takerId,
        msgid: result.id,
        subject: `OFFER: ${result.item}`,
        item: result.item,
        gave: true,
        timestamp: new Date().toISOString(),
      },
    ])
    await arrive(page)

    const dialog = nudge(page)
    await expect(dialog).toBeVisible({ timeout: timeouts.ui.appearance })
    await expect(dialog).toContainText('You gave them')
    await expect(dialog).toContainText(result.item)
    await expect(dialog.locator('.person')).toHaveCount(1)

    // The thumbs up goes to the real API, and the refetch that follows shows it as the member's own.
    const posted = page.waitForResponse(
      (r) =>
        r.request().method() === 'POST' &&
        /\/user(\?|$)/.test(r.url()) &&
        r.status() === 200,
      { timeout: timeouts.api.default }
    )
    const refetched = page.waitForResponse(
      (r) =>
        r.request().method() === 'GET' &&
        r.url().includes('/user/') &&
        r.url().includes(String(takerId)) &&
        r.status() === 200,
      { timeout: timeouts.api.default }
    )
    await dialog.locator('.rate-up').click()
    await posted
    const body = await (await refetched).json()
    const taker = Array.isArray(body)
      ? body.find((u) => u.id === takerId)
      : body
    expect(taker?.info?.ratings?.Mine).toBe('Up')

    // Nobody left: the modal says thanks for a second and a half, then goes. The unit test
    // checks the thanks; here it is enough that the modal closes.
    await expect(dialog).toBeHidden({ timeout: timeouts.ui.appearance })

    // Another arrival the same day, with the server still naming someone, asks nothing.
    await arrive(page)
    await page.waitForTimeout(3000)
    await expect(nudge(page)).toHaveCount(0)

    // The real endpoint: this member handed nothing over, so there is nobody to ask about.
    await page.unroute('**/user/unrated*')
    await resetGate(page)
    const unrated = page.waitForResponse(
      (r) => r.url().includes('/user/unrated'),
      { timeout: timeouts.api.default }
    )
    await arrive(page)
    const answer = await unrated
    expect(answer.status()).toBe(200)
    expect(await answer.json()).toEqual([])
    await page.waitForTimeout(2000)
    await expect(nudge(page)).toHaveCount(0)

    await withdrawPost({ item: result.item })
  })
})
