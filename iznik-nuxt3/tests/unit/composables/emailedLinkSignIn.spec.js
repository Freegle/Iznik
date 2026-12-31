import { describe, it, expect, vi } from 'vitest'
import {
  signInFromEmailedLink,
  switchAccountQuestion,
  askToSwitchAccount,
  emailedLink,
} from '~/composables/emailedLinkSignIn'

// An emailed link carries ?u=&k= and signs that member in. If somebody else is signed in, they are
// asked first. Nobody signed in, or the same member: signed in at once, as always.

function store({ user = null, auth = {}, fetched = null } = {}) {
  const s = {
    user,
    auth: { jwt: null, persistent: null, ...auth },
    calls: [],
    clearRelated: vi.fn(() => s.calls.push('clearRelated')),
    login: vi.fn(() => s.calls.push('login')),
    fetchUser: vi.fn(() => {
      s.calls.push('fetchUser')
      s.user = fetched
      return Promise.resolve(fetched)
    }),
  }
  return s
}

const link = { u: '42', k: 'made-up-key' }

describe('signInFromEmailedLink', () => {
  it('is pending while the link is used, and not after, even when signing in fails', async () => {
    const s = store()
    let during = null
    s.login = vi.fn(() => {
      during = emailedLink.pending
      return Promise.reject(new Error('refused'))
    })

    await expect(signInFromEmailedLink(s, link, {})).rejects.toThrow('refused')
    expect(during).toBe(true)
    expect(emailedLink.pending).toBe(false)
  })

  it('signs in at once when nobody is signed in, without asking or fetching', async () => {
    const s = store()
    const ask = vi.fn()

    expect(await signInFromEmailedLink(s, link, { ask })).toBe('signedin')
    expect(ask).not.toHaveBeenCalled()
    expect(s.calls).toEqual(['clearRelated', 'login'])
    expect(s.login).toHaveBeenCalledWith({ u: '42', k: 'made-up-key' })
  })

  it('signs in at once when the same member is signed in', async () => {
    const s = store({ user: { id: 42, displayname: 'Sam Sample' } })
    const ask = vi.fn()

    expect(await signInFromEmailedLink(s, link, { ask })).toBe('signedin')
    expect(ask).not.toHaveBeenCalled()
    expect(s.calls).toEqual(['clearRelated', 'login'])
  })

  it('signs in at once when the saved session is the same member, before it has loaded', async () => {
    const s = store({ auth: { jwt: 'j', persistent: { userid: 42 } } })
    const ask = vi.fn()

    expect(await signInFromEmailedLink(s, link, { ask })).toBe('signedin')
    expect(ask).not.toHaveBeenCalled()
    expect(s.calls).toEqual(['clearRelated', 'login'])
  })

  it('does not ask when the saved session for somebody else no longer works', async () => {
    const s = store({
      auth: { jwt: 'j', persistent: { userid: 7 } },
      fetched: null,
    })
    const ask = vi.fn()

    expect(await signInFromEmailedLink(s, link, { ask })).toBe('signedin')
    expect(ask).not.toHaveBeenCalled()
    expect(s.calls).toEqual(['fetchUser', 'clearRelated', 'login'])
  })

  it('asks when a different member is signed in, and stays when they choose to', async () => {
    const s = store({ user: { id: 7, displayname: 'Alex Example' } })
    const ask = vi.fn().mockResolvedValue('stay')

    expect(await signInFromEmailedLink(s, link, { ask })).toBe('stayed')
    expect(ask).toHaveBeenCalledWith('Alex Example')
    // Nothing about the other account is loaded, stored or cleared.
    expect(s.calls).toEqual([])
  })

  it('asks after finding a working session for a different member', async () => {
    const s = store({
      auth: { jwt: 'j', persistent: { userid: 7 } },
      fetched: { id: 7, displayname: 'Alex Example' },
    })
    const ask = vi.fn().mockResolvedValue('stay')

    expect(await signInFromEmailedLink(s, link, { ask })).toBe('stayed')
    expect(ask).toHaveBeenCalledWith('Alex Example')
    expect(s.calls).toEqual(['fetchUser'])
  })

  it('switches when they choose to, running the caller’s step before signing in', async () => {
    const s = store({ user: { id: 7, displayname: 'Alex Example' } })
    const ask = vi.fn().mockResolvedValue('switch')
    const beforeLogin = vi.fn(() => s.calls.push('logout'))

    expect(await signInFromEmailedLink(s, link, { ask, beforeLogin })).toBe(
      'switched'
    )
    expect(s.calls).toEqual(['clearRelated', 'logout', 'login'])
  })
})

describe('askToSwitchAccount', () => {
  it('holds the question until it is answered, and any answer but switch stays', async () => {
    const answer = askToSwitchAccount('Alex Example')
    expect(switchAccountQuestion.name).toBe('Alex Example')

    switchAccountQuestion.answer('closed')
    expect(await answer).toBe('stay')
    expect(switchAccountQuestion.name).toBe(null)

    const second = askToSwitchAccount('Alex Example')
    switchAccountQuestion.answer('switch')
    expect(await second).toBe('switch')
  })
})
