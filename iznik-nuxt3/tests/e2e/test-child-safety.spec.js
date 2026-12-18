/**
 * /child-safety is the address Freegle gives Google Play as its published child
 * safety standards. Google fetches it when it reviews the Freegle and ModTools
 * apps, and rejected an app update in December 2026 because there was nothing
 * to find.
 *
 * Our other policy pages keep their whole body away from the server (Bootstrap
 * components are not safe to render there), so a fetch of /terms or /privacy
 * returns a page with a title and no words. This page must not go the same way,
 * and nothing in a browser would show that it had: so the first test asks the
 * server for the page and reads the reply itself, with no script run.
 */

const { test, expect } = require('./fixtures')
const { timeouts } = require('./config')

test.describe('Child safety standards page', () => {
  test('the server sends the standards in the page itself', async ({
    request,
  }) => {
    const res = await request.get('/child-safety')
    expect(res.status()).toBe(200)

    const html = (await res.text()).replace(/\s+/g, ' ')

    // The four things a reviewer looks for: the prohibition in those words,
    // the app and developer names as the store listing shows them, and the
    // child safety contact.
    expect(html).toContain(
      'We do not allow child sexual abuse and exploitation (CSAE)'
    )
    expect(html).toContain('the Freegle app')
    expect(html).toContain('under the name Freegle UK')
    expect(html).toContain('mailto:safeguarding@ilovefreegle.org')
  })

  test('a member can reach the standards from the terms of use', async ({
    page,
    waitForNuxtPageLoad,
  }) => {
    await page.gotoAndVerify('/terms')
    await waitForNuxtPageLoad({ timeout: timeouts.navigation.default })

    await page.locator('.terms-page__content a[href="/child-safety"]').click()

    await expect(page.locator('.child-safety__title')).toHaveText(
      'Freegle child safety standards',
      { timeout: timeouts.ui.appearance }
    )
    await expect(
      page.locator('.child-safety__urgent').filter({ hasText: '999' })
    ).toBeVisible()
  })
})
