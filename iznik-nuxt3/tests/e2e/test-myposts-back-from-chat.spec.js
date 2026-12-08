/**
 * Back from a chat opened on My Posts lands on the same post.
 *
 * A member with many replies opens one of the lower ones, reads the chat, and
 * comes back. My Posts is kept alive while they are in the chat, so it comes
 * back with the same replies open and the browser puts it back at the same
 * scroll position. The row they left from is briefly highlighted.
 *
 * Both ways back are covered: the arrow in the chat's own header on a phone
 * (which used to go to the chat list) and the browser's back.
 */

const { test, expect } = require('./fixtures')
const { timeouts, environment } = require('./config')

const API_V2 = environment.apiV2BaseUrl
const MOBILE_VIEWPORT = { width: 375, height: 812 }
const REPLIES = 10
// The row to open: low enough that the page has to be scrolled to reach it.
const OPEN_INDEX = 7

async function apiJson(request, method, url, jwt, data) {
  const resp = await request.fetch(url, {
    method,
    data,
    headers: jwt ? { Authorization: jwt } : {},
  })
  const body = await resp.json().catch(() => ({}))
  if (!resp.ok()) {
    throw new Error(
      `${method} ${url} -> ${resp.status()} ${JSON.stringify(body)}`
    )
  }
  return body
}

// Each replier is a separate member who says they are interested in the post,
// which is what puts a row in the post's reply list.
async function addReplies(request, posterId, msgId, getTestEmail) {
  for (let i = 0; i < REPLIES; i++) {
    const signup = await apiJson(request, 'PUT', `${API_V2}/user`, null, {
      email: getTestEmail(`mpback-r${i}`),
      password: 'freegle',
      displayname: `Back Test Replier ${i}`,
    })
    expect(signup.jwt, 'signup returns a JWT').toBeTruthy()

    const room = await apiJson(
      request,
      'PUT',
      `${API_V2}/chat/rooms`,
      signup.jwt,
      { userid: Number(posterId) }
    )
    expect(room.id, 'chat room created').toBeTruthy()

    await apiJson(
      request,
      'POST',
      `${API_V2}/chat/${room.id}/message`,
      signup.jwt,
      { message: `Is it still available? (${i})`, refmsgid: Number(msgId) }
    )
  }
}

async function posterIdFromPage(page, request) {
  const auth = await page.evaluate(() =>
    JSON.parse(localStorage.getItem('auth') || '{}')
  )
  const fromStore = auth?.auth?.persistent?.userid
  if (fromStore) {
    return fromStore
  }
  const session = await apiJson(
    request,
    'GET',
    `${API_V2}/session`,
    auth?.auth?.jwt
  )
  return session?.me?.id
}

// Reached through the bottom navigation, not by loading /myposts. The first
// page shown after the site or app opens cannot be kept: Nuxt rebuilds the
// layout the first time anyone returns to it (nuxt/nuxt#15214), so a session
// that starts on My Posts gets the old behaviour on its first trip only.
async function openMyPostsWithReplies(page, item) {
  await page.setViewportSize(MOBILE_VIEWPORT)
  await page.gotoAndVerify('/settings')
  await page.locator('a[href="/myposts"]:visible').first().click()
  await page.waitForURL(/\/myposts/, { timeout: timeouts.navigation.default })

  const card = page.locator(`.message-card:has-text("${item}")`).first()
  await expect(card).toBeVisible({ timeout: timeouts.ui.appearance })

  const rows = card.locator('.reply-mobile')
  // The header appears once the replies are known. A post is open by default
  // when the member has few posts, and that is decided before the header shows,
  // so look at the list itself, not at the rows: the rows can still be on
  // their way in when the list is already open, and clicking then closes it.
  const header = card.locator('.replies-header')
  await expect(header).toBeVisible({ timeout: timeouts.ui.appearance })
  if ((await card.locator('.replies-list').count()) === 0) {
    await header.click()
  }
  await expect(rows).toHaveCount(REPLIES, {
    timeout: timeouts.ui.appearance,
  })
  return rows
}

// Where the row is on screen, and how far the page is scrolled.
async function placeOf(row) {
  return await row.evaluate((el) => ({
    top: Math.round(el.getBoundingClientRect().top),
    scrollY: Math.round(window.scrollY),
  }))
}

async function openChatFrom(page, row, shot) {
  await row.scrollIntoViewIfNeeded()
  // Leave it part-way down the screen, as a member would.
  await page.evaluate(() => window.scrollBy(0, -200))
  const before = await placeOf(row)
  expect(before.scrollY, 'the page had to be scrolled').toBeGreaterThan(300)

  // Tag this element. Finding the tag again afterwards proves the page was
  // kept rather than rebuilt, and the listener records the highlight however
  // quickly it fades.
  await row.evaluate((el) => {
    el.dataset.keptMarker = 'yes'
    el.dataset.sawReturned = ''
    el.addEventListener('animationstart', (e) => {
      if (e.target === el && e.animationName.includes('reply-returned')) {
        el.dataset.sawReturned = 'yes'
      }
    })
  })
  await shot('1-before-opening-chat')

  await row.locator('.chat-btn').click()
  await page.waitForURL(/\/chats\/\d+/, {
    timeout: timeouts.navigation.default,
  })
  return before
}

async function expectBackWhereLeft(page, row, before, shot) {
  await page.waitForURL(/\/myposts/, { timeout: timeouts.navigation.default })

  await expect(row, 'the same element: the page was kept').toHaveAttribute(
    'data-kept-marker',
    'yes',
    { timeout: timeouts.ui.appearance }
  )
  await expect(
    page.locator('h1.text-white:visible').first(),
    'the phone header says My Posts again'
  ).toHaveText('My Posts', { timeout: timeouts.ui.appearance })
  await expect(row, 'the row was highlighted').toHaveAttribute(
    'data-saw-returned',
    'yes'
  )
  await shot('3-back-on-my-posts')
  // The reply is back at the same place on screen. The page scroll itself can
  // differ: the "waiting for you to reply" warning above it can appear or go
  // while the member is in the chat, and the page makes up for that.
  await expect
    .poll(async () => (await placeOf(row)).top, {
      timeout: timeouts.ui.appearance,
    })
    .toBe(before.top)
}

test.describe('My Posts: back from a chat', () => {
  test('the chat back arrow and browser back both return to the same reply', async ({
    page,
    postMessage,
    getTestEmail,
  }, testInfo) => {
    const item = `BackFromChat ${Date.now()}`
    const posted = await postMessage({
      type: 'OFFER',
      item,
      description: 'Testing the way back from a chat to My Posts',
      email: getTestEmail('mpback-poster'),
    })
    expect(posted.id).toBeTruthy()

    const posterId = await posterIdFromPage(page, page.request)
    expect(posterId, 'poster id').toBeTruthy()
    await addReplies(page.request, posterId, posted.id, getTestEmail)

    const rows = await openMyPostsWithReplies(page, item)
    const row = rows.nth(OPEN_INDEX)

    // Screenshots of the first trip, for the pull request.
    let shoot = true
    const shot = async (name) => {
      if (shoot) {
        await page.screenshot({ path: testInfo.outputPath(`${name}.png`) })
      }
    }

    // 1. The back arrow in the chat's header on a phone.
    let before = await openChatFrom(page, row, shot)
    const arrow = page.locator('.nav-back-btn').first()
    await expect(arrow).toBeVisible({ timeout: timeouts.ui.appearance })
    await shot('2-chat')
    await arrow.click()
    await expectBackWhereLeft(page, row, before, shot)
    shoot = false

    // 2. The browser's back.
    await expect(row).not.toHaveClass(/reply-mobile--returned/, {
      timeout: timeouts.ui.appearance,
    })
    before = await openChatFrom(page, row, shot)
    await page.goBack()
    await expectBackWhereLeft(page, row, before, shot)
  })
})
