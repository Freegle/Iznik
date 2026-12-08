import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'

import { useMessageStore } from '~/stores/message'
import { useAuthStore } from '~/stores/auth'
import { APIError } from '~/api/APIErrors'
import { ROLE_MEMBER, ROLE_MODERATOR, ROLE_OWNER } from '~/constants'

const mockFetchByUser = vi.fn()
const mockSave = vi.fn()
const mockFetch = vi.fn()
const mockSearch = vi.fn()
const mockFetchMessages = vi.fn()
const mockView = vi.fn()
const mockMarkSeen = vi.fn()
const mockCount = vi.fn()
const mockNearbyMarkSeen = vi.fn()
const mockHold = vi.fn()
const mockRelease = vi.fn()
const mockFetchMT = vi.fn()
const mockUpdate = vi.fn()
const mockMarkChecked = vi.fn()
const mockAutomodFeedback = vi.fn()
const mockAutomodFeedbackUndo = vi.fn()
const mockApprove = vi.fn()
const mockReject = vi.fn()
const mockDelete = vi.fn()

vi.mock('~/api', () => ({
  default: () => ({
    message: {
      fetchByUser: mockFetchByUser,
      save: mockSave,
      fetch: mockFetch,
      search: mockSearch,
      fetchMessages: mockFetchMessages,
      view: mockView,
      markSeen: mockMarkSeen,
      count: mockCount,
      hold: mockHold,
      release: mockRelease,
      fetchMT: mockFetchMT,
      update: mockUpdate,
      markChecked: mockMarkChecked,
      automodFeedback: mockAutomodFeedback,
      automodFeedbackUndo: mockAutomodFeedbackUndo,
      approve: mockApprove,
      reject: mockReject,
      delete: mockDelete,
    },
  }),
}))

vi.mock('~/stores/auth', () => ({
  useAuthStore: vi.fn(),
}))

vi.mock('~/stores/group', () => ({
  useGroupStore: () => ({}),
}))

vi.mock('~/stores/user', () => ({
  useUserStore: () => ({}),
}))

const mockNearbyStore = { markSeen: mockNearbyMarkSeen, messageList: [] }
vi.mock('~/stores/nearby', () => ({
  useNearbyStore: () => mockNearbyStore,
}))

const mockMiscStore = { modtools: false }
vi.mock('~/stores/misc', () => ({
  useMiscStore: () => mockMiscStore,
}))

describe('message store - view()', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('forwards a browse source to the API', async () => {
    const store = useMessageStore()
    await store.view(1234, 'browse')
    expect(mockView).toHaveBeenCalledWith(1234, 'browse')
  })

  it('forwards a message_page source to the API', async () => {
    const store = useMessageStore()
    await store.view(99, 'message_page')
    expect(mockView).toHaveBeenCalledWith(99, 'message_page')
  })
})

describe('message store - patch()', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    mockMiscStore.modtools = false
  })

  it('syncs updated message into byUserList after patching', async () => {
    useAuthStore.mockReturnValue({ user: { id: 99 } })

    const store = useMessageStore()

    // Pre-populate byUserList with an expired message
    store.byUserList[99] = [
      { id: 1001, subject: 'Sofa', hasoutcome: true },
      { id: 1002, subject: 'Chair', hasoutcome: false },
    ]

    // PATCH returns success; subsequent fetch returns hasoutcome=false (server cleared it)
    mockSave.mockResolvedValue({ id: 1001 })
    mockFetch.mockResolvedValue({
      id: 1001,
      subject: 'Sofa',
      hasoutcome: false,
    })

    // Simulate what fetch() does: it puts the fetched message into this.list
    store.list[1001] = { id: 1001, subject: 'Sofa', hasoutcome: false }

    // Spy on the store's fetch method to avoid real API calls
    const fetchSpy = vi.spyOn(store, 'fetch').mockImplementation((id) => {
      store.list[id] = { id, subject: 'Sofa', hasoutcome: false }
    })

    await store.patch({ id: 1001, deadline: '2026-05-01' })

    // The fixed patch() must sync the updated state into byUserList
    expect(store.byUserList[99][0].hasoutcome).toBe(false)
    // Other entries should be unaffected
    expect(store.byUserList[99][1].hasoutcome).toBe(false)

    fetchSpy.mockRestore()
  })

  it('does not touch byUserList when message is not present', async () => {
    useAuthStore.mockReturnValue({ user: { id: 99 } })

    const store = useMessageStore()
    store.byUserList[99] = [{ id: 2001, subject: 'Other', hasoutcome: false }]
    store.list[1001] = { id: 1001, subject: 'Sofa', hasoutcome: false }

    const fetchSpy = vi.spyOn(store, 'fetch').mockImplementation((id) => {
      store.list[id] = { id, subject: 'Sofa', hasoutcome: false }
    })

    mockSave.mockResolvedValue({ id: 1001 })

    await store.patch({ id: 1001, deadline: '2026-05-01' })

    // Unrelated entries unchanged
    expect(store.byUserList[99][0].hasoutcome).toBe(false)
    expect(store.byUserList[99].length).toBe(1)

    fetchSpy.mockRestore()
  })
})

describe('message store - fetchActivePostCount', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('sets counter to 0 when user is not logged in', async () => {
    useAuthStore.mockReturnValue({ user: null })

    const store = useMessageStore()
    store.activePostsCounter = 5

    await store.fetchActivePostCount()

    expect(store.activePostsCounter).toBe(0)
    expect(mockFetchByUser).not.toHaveBeenCalled()
  })

  it('counts active messages when user is logged in', async () => {
    useAuthStore.mockReturnValue({ user: { id: 42 } })
    mockFetchByUser.mockResolvedValue([
      { id: 1, subject: 'Sofa' },
      { id: 2, subject: 'Chair' },
    ])

    const store = useMessageStore()
    await store.fetchActivePostCount()

    expect(mockFetchByUser).toHaveBeenCalledWith(42, true)
    expect(store.activePostsCounter).toBe(2)
  })

  it('sets counter to 0 when API returns non-array', async () => {
    useAuthStore.mockReturnValue({ user: { id: 42 } })
    mockFetchByUser.mockResolvedValue(null)

    const store = useMessageStore()
    await store.fetchActivePostCount()

    expect(store.activePostsCounter).toBe(0)
  })
})

describe('message store - searchMT()', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    mockMiscStore.modtools = true
  })

  it('calls the V2 search API for a ModTools search', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockSearch.mockResolvedValue([
      { id: 101, msgid: 101, matchedon: { type: 'Vector', word: 'sofa' } },
      { id: 102, msgid: 102, matchedon: { type: 'Vector', word: 'sofa' } },
    ])

    const store = useMessageStore()
    // Mock fetchMT to avoid real API calls
    store.fetchMT = vi.fn().mockImplementation(({ id }) => {
      const msg = { id, subject: 'Test' }
      return msg
    })

    const ids = await store.searchMT({
      term: 'sofa',
      groupid: 123,
    })

    expect(mockSearch).toHaveBeenCalledWith({
      search: 'sofa',
      messagetype: 'All',
      groupids: '123',
    })
    expect(store.fetchMT).toHaveBeenCalledTimes(2)
    expect(store.list[101]).toBeDefined()
    expect(store.list[102]).toBeDefined()
    expect(store.list[101].matchedon).toEqual({ type: 'Vector', word: 'sofa' })
    expect(store.list[102].matchedon).toEqual({ type: 'Vector', word: 'sofa' })
    expect(ids).toEqual(expect.arrayContaining([101, 102]))
  })

  // 9808/798: the Approved Messages own-posts filter rides the search request as
  // originonly=true; off, the parameter is not sent at all.
  it('passes the own-posts filter to the search API', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockSearch.mockClear()
    mockSearch.mockResolvedValue([])

    const store = useMessageStore()
    await store.searchMT({ term: 'sofa', groupid: 123, originonly: true })

    expect(mockSearch).toHaveBeenCalledWith(
      expect.objectContaining({
        search: 'sofa',
        groupids: '123',
        originonly: 'true',
      })
    )
  })

  it('omits the own-posts filter when it is off', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockSearch.mockClear()
    mockSearch.mockResolvedValue([])

    const store = useMessageStore()
    await store.searchMT({ term: 'sofa', groupid: 123 })

    expect(mockSearch).toHaveBeenCalledWith({
      search: 'sofa',
      messagetype: 'All',
      groupids: '123',
    })
  })

  it('preserves score order from API response', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockSearch.mockResolvedValue([
      { id: 301, matchedon: { type: 'Vector', word: 'sofa' } },
      { id: 302, matchedon: { type: 'Vector', word: 'sofa' } },
      { id: 303, matchedon: { type: 'Vector', word: 'sofa' } },
    ])

    const store = useMessageStore()
    store.fetchMT = vi.fn().mockImplementation(({ id }) => {
      return { id, subject: 'Test' }
    })

    const ids = await store.searchMT({
      term: 'sofa',
    })

    // Order should match API response order (score-ranked)
    expect(ids).toEqual([301, 302, 303])
  })

  it('handles empty vector search results', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockSearch.mockResolvedValue([])

    const store = useMessageStore()
    store.fetchMT = vi.fn()

    const ids = await store.searchMT({
      term: 'nonexistent',
    })

    expect(mockSearch).toHaveBeenCalled()
    expect(store.fetchMT).not.toHaveBeenCalled()
    expect(ids).toEqual([])
  })

  it('handles null vector search results', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockSearch.mockResolvedValue(null)

    const store = useMessageStore()
    store.fetchMT = vi.fn()

    const ids = await store.searchMT({
      term: 'nonexistent',
    })

    expect(store.fetchMT).not.toHaveBeenCalled()
    expect(ids).toEqual([])
  })

  it('omits groupids when no groupid provided', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockSearch.mockResolvedValue([])

    const store = useMessageStore()
    await store.searchMT({
      term: 'chair',
    })

    expect(mockSearch).toHaveBeenCalledWith({
      search: 'chair',
      messagetype: 'All',
      groupids: undefined,
    })
  })

  it('handles fetchMT failure for individual results gracefully', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockSearch.mockResolvedValue([{ id: 201 }, { id: 202 }])

    const store = useMessageStore()
    store.fetchMT = vi.fn().mockImplementation(({ id }) => {
      if (id === 201) throw new Error('Not found')
      const msg = { id, subject: 'Chair' }
      store.list[id] = msg
      return msg
    })

    const ids = await store.searchMT({
      term: 'chair',
      groupid: 100,
    })

    // First result failed but second should still be in list
    expect(store.list[201]).toBeUndefined()
    expect(store.list[202]).toBeDefined()
    expect(ids).toEqual([202])
  })

  it('always uses vector search (the keyword path is retired)', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockSearch.mockResolvedValue([
      { id: 301, msgid: 301 },
      { id: 302, msgid: 302 },
    ])

    const store = useMessageStore()
    store.fetchMT = vi.fn().mockImplementation(({ id }) => {
      const msg = { id, subject: 'Bike' }
      store.list[id] = msg
      return msg
    })

    await store.searchMT({
      term: 'bike',
      groupid: 50,
    })

    // The V2 vector endpoint is the only search path; the old keyword
    // fetchMessages(subaction:'searchall') path has been removed.
    expect(mockSearch).toHaveBeenCalledWith({
      search: 'bike',
      messagetype: 'All',
      groupids: '50',
    })
    expect(mockFetchMessages).not.toHaveBeenCalled()
    expect(store.fetchMT).toHaveBeenCalledTimes(2)
  })
})

describe('getByGroup', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('returns messages matching any group in the groups array', () => {
    const store = useMessageStore()

    // Manually populate the store's list with test data.
    store.list = {
      1: { id: 1, subject: 'Sofa', groups: [{ groupid: 10 }, { groupid: 20 }] },
      2: { id: 2, subject: 'Chair', groups: [{ groupid: 20 }] },
      3: { id: 3, subject: 'Table', groups: [{ groupid: 30 }] },
    }

    // Group 20 should match messages 1 and 2.
    const result = store.getByGroup(20)
    expect(result).toHaveLength(2)
    expect(result.map((m) => m.id).sort()).toEqual([1, 2])
  })

  it('returns empty array when no messages match the group', () => {
    const store = useMessageStore()
    store.list = {
      1: { id: 1, subject: 'Sofa', groups: [{ groupid: 10 }] },
    }

    expect(store.getByGroup(99)).toHaveLength(0)
  })

  it('skips a message that has no groups at all (Sentry 7713738164)', () => {
    const store = useMessageStore()
    store.list = {
      1: { id: 1, subject: 'No groups', groups: null },
      2: { id: 2, subject: 'Missing groups' },
      3: { id: 3, subject: 'Chair', groups: [{ groupid: 20 }] },
    }

    expect(store.getByGroup(20).map((m) => m.id)).toEqual([3])
  })

  it('handles messages with empty groups array', () => {
    const store = useMessageStore()
    store.list = {
      1: { id: 1, subject: 'Sofa', groups: [] },
    }

    expect(store.getByGroup(10)).toHaveLength(0)
  })
})

describe('message store - fetchMessagesMT() pagination context', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    mockMiscStore.modtools = false
  })

  // The Go server expects `context` as a JSON-encoded string
  // (it calls json.Unmarshal on the query value). If we pass the object
  // directly URLSearchParams coerces it to "[object Object]" which fails
  // to parse, so the server silently falls back to page 1 and the infinite
  // scroll caps at one page (~100 messages) regardless of how far the user
  // scrolls.
  it('serialises the pagination context as a JSON string before sending', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockFetchMessages.mockResolvedValue({
      messages: [1001, 1002],
      context: { Date: 1700000000, ID: 1001 },
    })

    const store = useMessageStore()
    store.fetchMT = vi.fn().mockResolvedValue({ id: 1, subject: 'x' })

    await store.fetchMessagesMT({
      groupid: 1,
      collection: 'Approved',
      context: { Date: 1700001234, ID: 2002 },
      limit: 30,
    })

    const sent = mockFetchMessages.mock.calls[0][0]
    expect(typeof sent.context).toBe('string')
    expect(JSON.parse(sent.context)).toEqual({ Date: 1700001234, ID: 2002 })
  })

  it('leaves a null context alone', async () => {
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockFetchMessages.mockResolvedValue({ messages: [] })

    const store = useMessageStore()
    store.fetchMT = vi.fn()

    await store.fetchMessagesMT({
      groupid: 1,
      collection: 'Approved',
      context: null,
    })

    expect(mockFetchMessages.mock.calls[0][0].context).toBeNull()
  })
})

describe('message store - markSeen()', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockCount.mockResolvedValue({ count: 0 })
  })

  it('marks only the given ids as seen in the local cache', async () => {
    const store = useMessageStore()
    store.init({})
    store.list = {
      1: { id: 1, unseen: true },
      2: { id: 2, unseen: true },
      3: { id: 3, unseen: true },
    }

    await store.markSeen([1, 3])

    expect(mockMarkSeen).toHaveBeenCalledWith([1, 3], undefined)
    expect(mockNearbyMarkSeen).toHaveBeenCalledWith([1, 3])
    expect(store.list[1].unseen).toBe(false)
    expect(store.list[2].unseen).toBe(true) // untouched
    expect(store.list[3].unseen).toBe(false)
  })

  it('ignores ids that are not in the cache', async () => {
    const store = useMessageStore()
    store.init({})
    store.list = { 1: { id: 1, unseen: true } }

    await store.markSeen([1, 999])

    expect(store.list[1].unseen).toBe(false)
    expect(store.list[999]).toBeUndefined()
  })

  it('refreshes the count for the member browse view and distance, not the default', async () => {
    useAuthStore.mockReturnValue({
      user: {
        id: 1,
        settings: {
          browseView: 'mygroups',
          browseMaxDistance: 10,
          browseType: 'Wanted',
          browseGroup: 7,
        },
      },
    })
    const store = useMessageStore()
    store.init({})
    store.list = { 1: { id: 1, unseen: true } }

    await store.markSeen([1])

    // fetchCount -> api.message.count(browseView, maxDistance, log, browseType): the badge
    // must be recomputed for the member's actual view, else a mygroups/slider member sees a
    // different view's number and it never drops to zero. Likewise the Offer/Wanted filter:
    // the feed shows one type, so the badge must count that type.
    expect(mockCount).toHaveBeenCalledWith('mygroups', 10, true, 'Wanted', 7)
  })
})

describe('message store - markSeenSiblings()', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    useAuthStore.mockReturnValue({ user: { id: 1 } })
    mockNearbyStore.messageList = []
  })

  it('marks only the still-unseen sibling copies and does not refetch the count', async () => {
    mockNearbyStore.messageList = [
      { id: 10, unseen: true },
      { id: 11, unseen: true },
      { id: 12, unseen: false }, // already seen - must be skipped
    ]
    const store = useMessageStore()
    store.init({})
    store.list = {
      10: { id: 10, unseen: true },
      11: { id: 11, unseen: true },
      12: { id: 12, unseen: false },
    }

    await store.markSeenSiblings([11, 12])

    expect(mockMarkSeen).toHaveBeenCalledWith([11])
    expect(mockNearbyMarkSeen).toHaveBeenCalledWith([11])
    expect(store.list[11].unseen).toBe(false)
    expect(store.list[12].unseen).toBe(false) // unchanged
    // Unlike markSeen(), the light sibling path leaves the count refresh to scroll/poll.
    expect(mockCount).not.toHaveBeenCalled()
  })

  it('does nothing when no sibling is still unseen', async () => {
    mockNearbyStore.messageList = [{ id: 20, unseen: false }]
    const store = useMessageStore()
    store.init({})

    await store.markSeenSiblings([20])

    expect(mockMarkSeen).not.toHaveBeenCalled()
    expect(mockNearbyMarkSeen).not.toHaveBeenCalled()
  })

  it('ignores an empty id list', async () => {
    const store = useMessageStore()
    store.init({})

    await store.markSeenSiblings([])

    expect(mockMarkSeen).not.toHaveBeenCalled()
  })
})

// hold()/release() re-fetch the whole message after the API call and replace
// this.list[id] with the fresh copy - which naturally carries the correct,
// per-group messages_groups.heldby row. Since every component reads the
// message via the reactive byId getter, this refetch is what keeps the
// Hold/Release toggle and the held-by banner in sync with the server
// (Discourse 9904/9481/642) - no separate optimistic patch of groups[] is
// needed or attempted, and the store never adds a message-level heldby of
// its own.
describe('message store - hold()/release() update the matching per-group row', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('replaces the message with a refetch whose groups[] row reflects the new hold', async () => {
    const store = useMessageStore()
    store.init({})
    mockFetchMT.mockResolvedValue({
      id: 42,
      groups: [
        { groupid: 10, collection: 'Pending', heldby: 999 },
        { groupid: 20, collection: 'Approved', heldby: null },
      ],
    })

    await store.hold({ id: 42, groupid: 10 })

    expect(mockHold).toHaveBeenCalledWith(42, 10)
    expect(mockFetchMT).toHaveBeenCalledWith({ id: 42 })
    const row = store.byId(42).groups.find((g) => g.groupid === 10)
    expect(row.heldby).toBe(999)
    // The other group's row is unaffected - it was never held.
    expect(
      store.byId(42).groups.find((g) => g.groupid === 20).heldby
    ).toBeNull()
    // The store replaces list[id] wholesale with the server's payload; it
    // never invents a message-level heldby of its own.
    expect(store.byId(42).heldby).toBeUndefined()
  })

  it('replaces the message with a refetch whose groups[] row reflects the release', async () => {
    const store = useMessageStore()
    store.init({})
    mockFetchMT.mockResolvedValue({
      id: 42,
      groups: [{ groupid: 10, collection: 'Pending', heldby: null }],
    })

    await store.release({ id: 42, groupid: 10 })

    expect(mockRelease).toHaveBeenCalledWith(42, 10)
    expect(mockFetchMT).toHaveBeenCalledWith({ id: 42 })
    const row = store.byId(42).groups.find((g) => g.groupid === 10)
    expect(row.heldby).toBeNull()
    expect(store.byId(42).heldby).toBeUndefined()
  })
})

// After a per-group approve/reject, a reported post that's pending on several of a mod's groups
// must stay in the pending list so the next group's copy can be actioned without reloading
// (Discourse 9862). refreshOrRemoveFromMTList re-fetches and keeps-or-drops it accordingly.
describe('message store - refreshOrRemoveFromMTList()', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    // The moderator moderates groups 1 and 2, and is only a member of group 3.
    useAuthStore.mockReturnValue({
      user: { id: 99 },
      member: (gid) =>
        ({ 1: ROLE_MODERATOR, 2: ROLE_OWNER, 3: ROLE_MEMBER })[parseInt(gid)] ||
        null,
    })
  })

  // After an approve, the copies a rippled post still has pending are mostly on communities
  // the moderator does not moderate (133 of 138 in a day of production approvals). Counting
  // them kept the post in "All my communities" with its card showing the copy just approved.
  it('removes the message when the only pending copies are on groups I do not moderate', async () => {
    const store = useMessageStore()
    store.list[500] = { id: 500 }
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 500,
      groups: [
        { groupid: 1, collection: 'Approved' },
        { groupid: 3, collection: 'Pending' },
        { groupid: 77, collection: 'Pending' },
      ],
    })

    await store.refreshOrRemoveFromMTList(500)

    expect(store.list[500]).toBeUndefined()
  })

  it('keeps the (refreshed) message when a group copy is still pending', async () => {
    const store = useMessageStore()
    store.list[500] = { id: 500, subject: 'stale' }
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 500,
      subject: 'fresh',
      groups: [
        { groupid: 1, collection: 'Approved' },
        { groupid: 2, collection: 'Pending' },
      ],
    })

    await store.refreshOrRemoveFromMTList(500)

    expect(store.list[500]).toBeDefined()
    expect(store.list[500].subject).toBe('fresh')
  })

  it('removes the message once no group copy is still in the review queue', async () => {
    const store = useMessageStore()
    store.list[500] = { id: 500, subject: 'stale' }
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 500,
      groups: [
        { groupid: 1, collection: 'Approved' },
        { groupid: 2, collection: 'Rejected' },
      ],
    })

    await store.refreshOrRemoveFromMTList(500)

    expect(store.list[500]).toBeUndefined()
  })

  it('treats Spam and PendingOther as still in the review queue', async () => {
    const store = useMessageStore()
    store.list[500] = { id: 500 }
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 500,
      groups: [{ groupid: 1, collection: 'Spam' }],
    })

    await store.refreshOrRemoveFromMTList(500)

    expect(store.list[500]).toBeDefined()
  })

  // After acting on several communities at once, the copies the action left alone - held by
  // another moderator, or locked by the home community - were named on the card and are
  // not this moderator's to act on, so they must not bring the card straight back.
  it('after an action on several communities, drops the card when only copies left alone remain', async () => {
    const store = useMessageStore()
    store.list[500] = { id: 500 }
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 500,
      groups: [
        { groupid: 1, collection: 'Approved' },
        { groupid: 2, collection: 'Pending', heldby: 12 },
        { groupid: 1, collection: 'Pending', locked_by_home: 1 },
      ],
    })

    await store.refreshOrRemoveFromMTList(500, { severalCommunities: true })

    expect(store.list[500]).toBeUndefined()
  })

  it('after an action on several communities, keeps the card for a copy I hold myself', async () => {
    const store = useMessageStore()
    store.list[500] = { id: 500 }
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 500,
      groups: [{ groupid: 2, collection: 'Pending', heldby: 99 }],
    })

    await store.refreshOrRemoveFromMTList(500, { severalCommunities: true })

    expect(store.list[500]).toBeDefined()
  })

  it('after a single-community action, still keeps the card for a copy held by somebody else', async () => {
    const store = useMessageStore()
    store.list[500] = { id: 500 }
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 500,
      groups: [{ groupid: 2, collection: 'Pending', heldby: 12 }],
    })

    await store.refreshOrRemoveFromMTList(500)

    expect(store.list[500]).toBeDefined()
  })

  it('removes the message if the re-fetch fails', async () => {
    const store = useMessageStore()
    store.list[500] = { id: 500 }
    store.fetchMT = vi.fn().mockRejectedValue(new Error('gone'))

    await store.refreshOrRemoveFromMTList(500)

    expect(store.list[500]).toBeUndefined()
  })
})

describe('message store - update() when the outcome is already recorded', () => {
  const alreadyRecorded = () =>
    new APIError(
      {
        request: { path: '/message' },
        response: {
          status: 409,
          data: { error: 409, message: 'Outcome already recorded' },
        },
      },
      'API Error POST /message -> status: 409'
    )

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    mockMiscStore.modtools = false
    useAuthStore.mockReturnValue({ user: { id: 99 } })
  })

  it('treats it as done: refetches and moves the post to old posts', async () => {
    const store = useMessageStore()
    store.byUserList[99] = [{ id: 1001, subject: 'Sofa', hasoutcome: false }]
    mockUpdate.mockRejectedValue(alreadyRecorded())
    const fetchSpy = vi
      .spyOn(store, 'fetch')
      .mockResolvedValue({ id: 1001, subject: 'Sofa' })

    await expect(
      store.update({ action: 'Outcome', id: 1001, outcome: 'Taken' })
    ).resolves.toEqual({})

    expect(fetchSpy).toHaveBeenCalledWith(1001, true)
    expect(store.byUserList[99][0].hasoutcome).toBe(true)
  })

  it('still throws a 409 that is not about the outcome', async () => {
    const store = useMessageStore()
    const held = new APIError(
      {
        request: { path: '/message' },
        response: { status: 409, data: { heldby: 5 } },
      },
      'held'
    )
    mockUpdate.mockRejectedValue(held)

    await expect(
      store.update({ action: 'Outcome', id: 1001, outcome: 'Taken' })
    ).rejects.toBe(held)
  })

  it('still throws "already recorded" for an action that is not an outcome', async () => {
    const store = useMessageStore()
    const err = alreadyRecorded()
    mockUpdate.mockRejectedValue(err)

    await expect(store.update({ action: 'Promise', id: 1001 })).rejects.toBe(
      err
    )
  })
})

// Reject from the Check queue pulls the post back to Pending and keeps it in the list,
// now as a Pending card the moderator acts on in place.
describe('message store - rejectFromOversight()', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    // The refresh keeps only copies on groups this moderator moderates, so say so
    // explicitly rather than relying on whatever an earlier test left on the mock.
    useAuthStore.mockReturnValue({
      user: { id: 99 },
      member: () => 'Moderator',
    })
  })

  it('marks the post pulled back and keeps it, refreshed, as Pending', async () => {
    const store = useMessageStore()
    store.config = {}
    store.list[700] = {
      id: 700,
      groups: [{ groupid: 3, collection: 'Approved' }],
    }
    mockMarkChecked.mockResolvedValue({ success: true, rejected: 1 })
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 700,
      groups: [{ groupid: 3, collection: 'Pending', heldby: 9 }],
    })

    await store.rejectFromOversight(700, 3)

    expect(mockMarkChecked).toHaveBeenCalledWith({
      groupid: 3,
      ids: [700],
      reject: true,
    })
    expect(store.pulledBack[700]).toBe(true)
    expect(store.list[700].groups[0].collection).toBe('Pending')
  })

  it('hands back how many copies the server pulled back', async () => {
    const store = useMessageStore()
    store.config = {}
    store.list[701] = {
      id: 701,
      groups: [{ groupid: 3, collection: 'Approved' }],
    }
    mockMarkChecked.mockResolvedValue({ success: true, rejected: 2 })
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 701,
      groups: [{ groupid: 3, collection: 'Pending', heldby: 9 }],
    })

    expect(await store.rejectFromOversight(701, 3)).toBe(2)
  })

  // The server did nothing because the post had changed since the page loaded. The card
  // stays, refreshed to how the post is now, so the screen can say what happened on it.
  it('reports nothing pulled back, and keeps the card showing the post as it is now', async () => {
    const store = useMessageStore()
    store.config = {}
    store.list[702] = {
      id: 702,
      groups: [{ groupid: 3, collection: 'Approved' }],
    }
    mockMarkChecked.mockResolvedValue({ success: true, rejected: 0 })
    const now = {
      id: 702,
      groups: [{ groupid: 3, collection: 'Approved', approvedby: 55 }],
    }
    store.fetchMT = vi.fn().mockResolvedValue(now)

    expect(await store.rejectFromOversight(702, 3)).toBe(0)
    expect(store.list[702]).toEqual(now)
    expect(store.pulledBack[702]).toBeUndefined()
  })

  it('treats a response with no count as nothing pulled back', async () => {
    const store = useMessageStore()
    store.config = {}
    store.list[703] = {
      id: 703,
      groups: [{ groupid: 3, collection: 'Approved' }],
    }
    mockMarkChecked.mockResolvedValue({ success: true })
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 703,
      groups: [{ groupid: 3, collection: 'Approved' }],
    })

    expect(await store.rejectFromOversight(703, 3)).toBe(0)
    expect(store.list[703]).toBeDefined()
    expect(store.pulledBack[703]).toBeUndefined()
  })

  it('drops a card whose post can no longer be fetched, even when nothing was pulled back', async () => {
    const store = useMessageStore()
    store.config = {}
    store.list[704] = {
      id: 704,
      groups: [{ groupid: 3, collection: 'Approved' }],
    }
    mockMarkChecked.mockResolvedValue({ success: true, rejected: 0 })
    store.fetchMT = vi.fn().mockRejectedValue(new Error('404'))

    expect(await store.rejectFromOversight(704, 3)).toBe(0)
    expect(store.list[704]).toBeUndefined()
  })
})

// The server refuses more than 1000 ids in one request.
describe('message store - markChecked()', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('sends a short list in one request', async () => {
    const store = useMessageStore()
    store.config = {}
    mockMarkChecked.mockResolvedValue({ success: true, checked: 2 })

    expect(await store.markChecked({ groupid: 3, ids: [1, 2] })).toBe(2)
    expect(mockMarkChecked).toHaveBeenCalledTimes(1)
    expect(mockMarkChecked).toHaveBeenCalledWith({ groupid: 3, ids: [1, 2] })
  })

  it('sends a long list in batches of 1000 and adds up the counts', async () => {
    const store = useMessageStore()
    store.config = {}
    const ids = Array.from({ length: 2300 }, (_, i) => i + 1)
    mockMarkChecked.mockImplementation((params) =>
      Promise.resolve({ success: true, checked: params.ids.length })
    )

    expect(await store.markChecked({ groupid: 3, ids })).toBe(2300)
    expect(mockMarkChecked).toHaveBeenCalledTimes(3)
    expect(mockMarkChecked.mock.calls.map((c) => c[0].ids.length)).toEqual([
      1000, 1000, 300,
    ])
    expect(mockMarkChecked.mock.calls[2][0]).toEqual({
      groupid: 3,
      ids: ids.slice(2000),
    })
  })
})

// One card's "Checked": the post leaves the Check queue, and so does the card.
describe('message store - markCheckedPost()', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('marks just that post and takes the card out of the list', async () => {
    const store = useMessageStore()
    store.config = {}
    store.list[800] = {
      id: 800,
      groups: [{ groupid: 3, collection: 'Approved' }],
    }
    mockMarkChecked.mockResolvedValue({ success: true, checked: 1 })

    expect(await store.markCheckedPost(800, 3)).toBe(1)
    expect(mockMarkChecked).toHaveBeenCalledWith({ groupid: 3, ids: [800] })
    expect(store.list[800]).toBeUndefined()
  })

  it('asks for all of my communities when none is named', async () => {
    const store = useMessageStore()
    store.config = {}
    mockMarkChecked.mockResolvedValue({ success: true, checked: 2 })

    await store.markCheckedPost(801)
    expect(mockMarkChecked).toHaveBeenCalledWith({ groupid: 0, ids: [801] })
  })

  it('still clears the card when somebody else had already checked it', async () => {
    const store = useMessageStore()
    store.config = {}
    store.list[802] = { id: 802 }
    mockMarkChecked.mockResolvedValue({ success: true, checked: 0 })

    expect(await store.markCheckedPost(802, 3)).toBe(0)
    expect(store.list[802]).toBeUndefined()
  })

  it('keeps the card when the server refuses', async () => {
    const store = useMessageStore()
    store.config = {}
    store.list[803] = { id: 803 }
    mockMarkChecked.mockRejectedValue(new Error('403'))

    await expect(store.markCheckedPost(803, 3)).rejects.toThrow('403')
    expect(store.list[803]).toBeDefined()
  })
})

// A moderator's own mark on one step of an automated review decision can be put and taken back.
describe('message store - automod feedback', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('records a mark', async () => {
    const store = useMessageStore()
    store.config = {}
    mockAutomodFeedback.mockResolvedValue({ success: true })

    await store.postAutomodFeedback({ msgid: 5, groupid: 3, node: 'APPROVE' })
    expect(mockAutomodFeedback).toHaveBeenCalledWith({
      msgid: 5,
      groupid: 3,
      node: 'APPROVE',
    })
  })

  it('takes the mark back with the same body', async () => {
    const store = useMessageStore()
    store.config = {}
    mockAutomodFeedbackUndo.mockResolvedValue({ success: true })

    await store.deleteAutomodFeedback({ msgid: 5, groupid: 3, node: 'APPROVE' })
    expect(mockAutomodFeedbackUndo).toHaveBeenCalledWith({
      msgid: 5,
      groupid: 3,
      node: 'APPROVE',
    })
  })

  it('counts a 404 on taking the mark back as done', async () => {
    // The server answers 404 when there is no mark on that step to take back: another tab got
    // there first, or the screen was stale. The moderator wanted it gone and it is, so asking
    // them to try again would only send them round the same dead end.
    const store = useMessageStore()
    store.config = {}
    mockAutomodFeedbackUndo.mockRejectedValue({ response: { status: 404 } })

    await expect(
      store.deleteAutomodFeedback({ msgid: 5, groupid: 3, node: 'APPROVE' })
    ).resolves.toMatchObject({ success: true })
  })

  it('passes any other failure of taking a mark back on', async () => {
    const store = useMessageStore()
    store.config = {}
    mockAutomodFeedbackUndo.mockRejectedValue({ response: { status: 500 } })

    await expect(
      store.deleteAutomodFeedback({ msgid: 5, groupid: 3, node: 'APPROVE' })
    ).rejects.toMatchObject({ response: { status: 500 } })
  })

  it('does not hide a failed mark behind the same rule', async () => {
    // Only taking a mark back may treat a 404 as done. A mark that was refused is not recorded.
    const store = useMessageStore()
    store.config = {}
    mockAutomodFeedback.mockRejectedValue({ response: { status: 404 } })

    await expect(
      store.postAutomodFeedback({ msgid: 5, groupid: 3, node: 'APPROVE' })
    ).rejects.toMatchObject({ response: { status: 404 } })
  })
})

// Approve, Reject and Delete on a post pending on several of a moderator's communities name
// them all; on one community the API is called exactly as it always was.
describe('message store - acting on several communities', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    useAuthStore.mockReturnValue({
      user: { id: 99 },
      member: () => ROLE_MODERATOR,
    })
    mockApprove.mockResolvedValue({})
    mockReject.mockResolvedValue({})
    mockDelete.mockResolvedValue({})
  })

  function storeWithMessage() {
    const store = useMessageStore()
    store.list[600] = { id: 600 }
    store.fetchMT = vi.fn().mockResolvedValue({
      id: 600,
      groups: [
        { groupid: 1, collection: 'Approved' },
        { groupid: 2, collection: 'Approved' },
      ],
    })
    return store
  }

  it('approves on every community given', async () => {
    const store = storeWithMessage()
    await store.approve(600, 1, null, null, null, [1, 2])

    expect(mockApprove).toHaveBeenCalledWith(600, 1, null, null, null, [1, 2])
    expect(store.list[600]).toBeUndefined()
  })

  it('approves on one community with the same arguments as before', async () => {
    const store = storeWithMessage()
    await store.approve(600, 1)

    expect(mockApprove.mock.calls[0]).toHaveLength(5)
  })

  it('rejects on every community given', async () => {
    const store = storeWithMessage()
    await store.reject(600, 1, 'Sorry', 3, 'Body', [1, 2])

    expect(mockReject).toHaveBeenCalledWith(600, 1, 'Sorry', 3, 'Body', [1, 2])
  })

  it('deletes from every community given, then refreshes rather than assuming it is gone', async () => {
    const store = storeWithMessage()
    await store.delete({ id: 600, groupid: 1, groupids: [1, 2] })

    expect(mockDelete.mock.calls[0][5]).toEqual([1, 2])
    expect(store.fetchMT).toHaveBeenCalled()
    expect(store.list[600]).toBeUndefined()
  })

  it('deletes from one community with the same arguments as before', async () => {
    const store = storeWithMessage()
    await store.delete({ id: 600, groupid: 1 })

    expect(mockDelete.mock.calls[0]).toHaveLength(5)
    expect(store.fetchMT).not.toHaveBeenCalled()
  })
})

describe('message store - fetchFailed tells an API failure from a missing post', () => {
  const apiError = (status) =>
    new APIError(
      {
        request: { path: '/message/5' },
        response: { status, data: { error: status } },
      },
      `API Error GET /message/5 -> status: ${status}`
    )

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    mockMiscStore.modtools = false
    useAuthStore.mockReturnValue({ user: null })
  })

  it('marks the ids of a batch that failed with a server error', async () => {
    const store = useMessageStore()
    store.init({})
    mockFetch.mockRejectedValueOnce(apiError(502))

    await expect(store.fetchMultiple([5, 6])).rejects.toThrow()

    expect(store.fetchFailed[5]).toBe(true)
    expect(store.fetchFailed[6]).toBe(true)
  })

  it('does not mark a post that is not found', async () => {
    const store = useMessageStore()
    store.init({})
    mockFetch.mockRejectedValueOnce(apiError(404))

    await store.fetchMultiple([5])

    expect(store.fetchFailed[5]).toBeUndefined()
  })

  it('clears the mark once a fetch works', async () => {
    const store = useMessageStore()
    store.init({})
    store.fetchFailed[5] = true
    mockFetch.mockResolvedValueOnce([{ id: 5, subject: 'Chair' }])

    await store.fetchMultiple([5], true)

    expect(store.fetchFailed[5]).toBeUndefined()
    expect(store.list[5].subject).toBe('Chair')
  })
})
