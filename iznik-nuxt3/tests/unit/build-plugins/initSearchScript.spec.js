import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { initSearchScript } from '~/build-plugins/initSearchScript'

// The inline head script runs before any other script on the page. It keeps the address's
// query for app.vue and the pages that sign in from a link, then takes the login key out of
// the address so that nothing loaded later can read it there.
describe('initSearchScript', () => {
  let start

  beforeEach(() => {
    start = window.location.href
    delete window.__initSearch
    delete window.__initPath
  })

  afterEach(() => {
    window.history.replaceState(null, '', start)
    delete window.__initSearch
    delete window.__initPath
  })

  function openAt(path) {
    window.history.replaceState(null, '', path)

    new Function(initSearchScript(true))()
  }

  it('keeps the whole query for the sign-in and takes the key out of the address', () => {
    openAt('/chats/5?u=42&k=made-up-key&src=digest&utm_source=mail#latest')

    expect(window.__initSearch).toBe(
      '?u=42&k=made-up-key&src=digest&utm_source=mail'
    )
    expect(window.location.search).toBe('?u=42&src=digest&utm_source=mail')
    expect(window.location.pathname).toBe('/chats/5')
    expect(window.location.hash).toBe('#latest')
    expect(window.__initPath).toBe('/chats/5')
    expect(new URLSearchParams(window.__initSearch).get('k')).toBe(
      'made-up-key'
    )
  })

  it('leaves the other values exactly as they were written', () => {
    openAt('/give?k=made-up-key&utm_campaign=a%20b+c&q=x%2Fy')

    expect(window.location.search).toBe('?utm_campaign=a%20b+c&q=x%2Fy')
  })

  it('leaves an address with no key alone', () => {
    openAt('/browse?src=x&kind=1')

    expect(window.location.search).toBe('?src=x&kind=1')
    expect(window.__initSearch).toBe('?src=x&kind=1')
  })

  it('leaves an address that is only the key as the bare page', () => {
    openAt('/settings?k=made-up-key')

    expect(window.location.search).toBe('')
    expect(window.location.pathname).toBe('/settings')
  })

  it("does not list the saved query among the window's own names", () => {
    openAt('/?u=1&k=made-up-key')

    expect(Object.keys(window)).not.toContain('__initSearch')
    expect(window.__initSearch).toContain('k=made-up-key')
  })

  it('leaves the address alone where the key is still read from it', () => {
    window.history.replaceState(null, '', '/login?u=42&k=made-up-key')

    new Function(initSearchScript(false))()

    expect(window.location.search).toBe('?u=42&k=made-up-key')
    expect(window.__initSearch).toBe('?u=42&k=made-up-key')
  })
})
