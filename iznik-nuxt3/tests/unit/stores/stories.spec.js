import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'

const mockListv2 = vi.fn()
const mockFetchv2 = vi.fn()
const mockFetchStories = vi.fn()
const mockByGroupv2 = vi.fn()
const mockAdd = vi.fn()
const mockLove = vi.fn()
const mockUnlove = vi.fn()
const mockFetchMultiplev2 = vi.fn()
const mockFetchPublicLocation = vi.fn()

vi.mock('~/api', () => ({
  default: () => ({
    stories: {
      listv2: mockListv2,
      fetchv2: mockFetchv2,
      fetch: mockFetchStories,
      byGroupv2: mockByGroupv2,
      add: mockAdd,
      love: mockLove,
      unlove: mockUnlove,
      fetchMultiplev2: mockFetchMultiplev2,
    },
    user: {
      fetchPublicLocation: mockFetchPublicLocation,
    },
  }),
}))

describe('story store', () => {
  let useStoryStore

  beforeEach(async () => {
    vi.clearAllMocks()
    setActivePinia(createPinia())
    const mod = await import('~/stores/stories')
    useStoryStore = mod.useStoryStore
  })

  describe('initial state', () => {
    it('starts with empty list and recent', () => {
      const store = useStoryStore()
      expect(store.list).toEqual({})
      expect(store.recent).toEqual([])
    })
  })

  describe('init', () => {
    it('sets config and initialises fetching tracker', () => {
      const store = useStoryStore()
      store.init({ public: {} })
      expect(store.config).toEqual({ public: {} })
      expect(store.fetching).toEqual({})
    })
  })

  describe('fetch', () => {
    let store

    beforeEach(() => {
      store = useStoryStore()
      store.init({ public: {} })
    })

    it('fetches story and stores in list', async () => {
      mockFetchv2.mockResolvedValue({ id: 42, headline: 'Great trade' })

      const result = await store.fetch(42)
      expect(result).toEqual({ id: 42, headline: 'Great trade' })
      expect(store.list[42]).toEqual({ id: 42, headline: 'Great trade' })
    })

    it('returns cached story without refetching', async () => {
      store.list[42] = { id: 42, headline: 'Cached' }

      const result = await store.fetch(42)
      expect(result).toEqual({ id: 42, headline: 'Cached' })
      expect(mockFetchv2).not.toHaveBeenCalled()
    })

    it('refetches when force=true', async () => {
      store.list[42] = { id: 42, headline: 'Old' }
      mockFetchv2.mockResolvedValue({ id: 42, headline: 'New' })

      const result = await store.fetch(42, true)
      expect(result.headline).toBe('New')
    })

    it('deduplicates concurrent fetches', async () => {
      let resolveFirst
      const firstPromise = new Promise((resolve) => {
        resolveFirst = resolve
      })
      mockFetchv2.mockReturnValueOnce(firstPromise)

      const fetch1 = store.fetch(42, true)
      const fetch2 = store.fetch(42, true)

      resolveFirst({ id: 42, headline: 'Deduped' })
      await fetch1
      await fetch2

      expect(mockFetchv2).toHaveBeenCalledTimes(1)
    })
  })

  describe('fetchReviewing', () => {
    it('fetches reviewing IDs and fetches each story', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockListv2.mockResolvedValue([10, 20])
      mockFetchv2.mockImplementation((id) =>
        Promise.resolve({ id, headline: `Story ${id}` })
      )

      await store.fetchReviewing()

      expect(mockListv2).toHaveBeenCalledWith({
        reviewed: 0,
        dontzapfalsey: true,
      })
      expect(store.list[10]).toBeDefined()
      expect(store.list[20]).toBeDefined()
    })

    it('clears list before fetching', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      store.list[99] = { id: 99 }
      mockListv2.mockResolvedValue([])

      await store.fetchReviewing()

      expect(store.list[99]).toBeUndefined()
    })

    it('handles null response', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockListv2.mockResolvedValue(null)

      await store.fetchReviewing()

      expect(mockFetchv2).not.toHaveBeenCalled()
    })
  })

  describe('fetchNewsletterReviewing', () => {
    it('fetches newsletter reviewing IDs', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockListv2.mockResolvedValue([30])
      mockFetchv2.mockResolvedValue({ id: 30, headline: 'Newsletter' })

      await store.fetchNewsletterReviewing()

      expect(mockListv2).toHaveBeenCalledWith({
        newsletterreviewed: 0,
        dontzapfalsey: true,
      })
      expect(store.list[30]).toBeDefined()
    })

    it('clears list before fetching', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      store.list[99] = { id: 99 }
      mockListv2.mockResolvedValue([])

      await store.fetchNewsletterReviewing()

      expect(store.list[99]).toBeUndefined()
    })
  })

  describe('fetchRecent', () => {
    it('fetches recent stories with limit', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockListv2.mockResolvedValue([{ id: 1 }, { id: 2 }])

      await store.fetchRecent(5)
      expect(store.recent).toEqual([{ id: 1 }, { id: 2 }])
      expect(mockListv2).toHaveBeenCalledWith({ limit: 5 })
    })
  })

  describe('fetchByAuthority', () => {
    it('fetches IDs by authority then fetches each story', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockFetchStories.mockResolvedValue([10, 20])
      mockFetchv2.mockImplementation((id) =>
        Promise.resolve({ id, headline: `Story ${id}` })
      )

      const result = await store.fetchByAuthority(5, 10)

      expect(mockFetchStories).toHaveBeenCalledWith({
        authorityid: 5,
        limit: 10,
      })
      expect(result).toHaveLength(2)
      expect(result[0].id).toBe(10)
    })

    it('filters out missing stories', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockFetchStories.mockResolvedValue([10, 20])
      mockFetchv2
        .mockResolvedValueOnce({ id: 10, headline: 'Found' })
        .mockResolvedValueOnce(null)

      const result = await store.fetchByAuthority(5, 10)

      // ID 20 resolved to null, so list[20] = null, filtered out by Boolean
      expect(result).toHaveLength(1)
      expect(result[0].headline).toBe('Found')
    })

    it('handles null response', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockFetchStories.mockResolvedValue(null)

      const result = await store.fetchByAuthority(5, 10)

      expect(result).toEqual([])
    })
  })

  describe('fetchByGroup', () => {
    it('fetches stories by group and stores in recent', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockByGroupv2.mockResolvedValue([{ id: 1 }])

      await store.fetchByGroup(10, 5)
      expect(store.recent).toEqual([{ id: 1 }])
      expect(mockByGroupv2).toHaveBeenCalledWith(10, 5)
    })
  })

  describe('add', () => {
    it('calls API with story data', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockAdd.mockResolvedValue(99)

      const result = await store.add('Headline', 'Story body', 123, true)
      expect(result).toBe(99)
      expect(mockAdd).toHaveBeenCalledWith({
        headline: 'Headline',
        story: 'Story body',
        photo: 123,
        public: true,
      })
    })
  })

  describe('love', () => {
    it('calls API', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockLove.mockResolvedValue({})

      await store.love(42)
      expect(mockLove).toHaveBeenCalledWith(42)
    })
  })

  describe('unlove', () => {
    it('calls API', async () => {
      const store = useStoryStore()
      store.init({ public: {} })
      mockUnlove.mockResolvedValue({})

      await store.unlove(42)
      expect(mockUnlove).toHaveBeenCalledWith(42)
    })
  })

  describe('byId getter', () => {
    it('returns story from list', () => {
      const store = useStoryStore()
      store.list[42] = { id: 42, headline: 'Test' }

      expect(store.byId(42)).toEqual({ id: 42, headline: 'Test' })
    })

    it('returns undefined for unknown id', () => {
      const store = useStoryStore()
      expect(store.byId(999)).toBeUndefined()
    })
  })

  describe('fetchMultiple', () => {
    let store
    let userStore

    function storiesFor(ids) {
      return ids.map((id) => ({
        id,
        userid: 1000 + (id % 3),
        headline: `Story ${id}`,
        publiclocation: { display: `Place ${1000 + (id % 3)}` },
      }))
    }

    beforeEach(async () => {
      store = useStoryStore()
      store.init({ public: {} })
      const { useUserStore } = await import('~/stores/user')
      userStore = useUserStore()
      userStore.init({ public: {} })
      mockFetchMultiplev2.mockImplementation((ids) =>
        Promise.resolve(storiesFor(ids))
      )
      mockFetchv2.mockImplementation((id) =>
        Promise.resolve({ id, headline: `Story ${id}` })
      )
      mockFetchPublicLocation.mockResolvedValue({ display: 'Elsewhere' })
    })

    it('fetches 10 stories in one call, and a concurrent fetch waits for it', async () => {
      const ids = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]
      const batch = store.fetchMultiple(ids)
      const one = store.fetch(4)
      await batch
      const story = await one

      expect(mockFetchMultiplev2).toHaveBeenCalledTimes(1)
      expect(mockFetchMultiplev2).toHaveBeenCalledWith(ids)
      expect(mockFetchv2).not.toHaveBeenCalled()
      expect(story.id).toBe(4)
      expect(story.publiclocation).toBeUndefined()
    })

    it('asks for 45 stories in three calls of at most 20', async () => {
      const ids = Array.from({ length: 45 }, (_, i) => i + 1)
      await store.fetchMultiple(ids)

      expect(mockFetchMultiplev2).toHaveBeenCalledTimes(3)
      for (const call of mockFetchMultiplev2.mock.calls) {
        expect(call[0].length).toBeLessThanOrEqual(20)
      }
      expect(Object.keys(store.list)).toHaveLength(45)
    })

    it('skips cached stories unless forced', async () => {
      store.list[1] = { id: 1, headline: 'Cached' }
      await store.fetchMultiple([1, 2, 3])
      expect(mockFetchMultiplev2).toHaveBeenCalledWith([2, 3])

      await store.fetchMultiple([1, 2], true)
      expect(mockFetchMultiplev2).toHaveBeenLastCalledWith([1, 2])
    })

    it('fills the public place so the author needs no request of their own', async () => {
      await store.fetchMultiple([1, 2, 3])

      expect(userStore.locationList[1001]).toEqual({ display: 'Place 1001' })
      const place = await userStore.fetchPublicLocation(1001)
      expect(place.display).toBe('Place 1001')
      expect(mockFetchPublicLocation).not.toHaveBeenCalled()
    })

    it('fetches each story on its own when the API answers with one object', async () => {
      mockFetchMultiplev2.mockResolvedValue({ id: 1, headline: 'Story 1' })
      const batch = store.fetchMultiple([1, 2])
      const one = store.fetch(2)
      await batch
      const story = await one

      expect(mockFetchv2).toHaveBeenCalledTimes(2)
      expect(store.list[1].id).toBe(1)
      expect(store.list[2].id).toBe(2)
      expect(story.id).toBe(2)
    })

    it('asks for a chunk of one story with a single request', async () => {
      await store.fetchMultiple([5])

      expect(mockFetchMultiplev2).not.toHaveBeenCalled()
      expect(mockFetchv2).toHaveBeenCalledTimes(1)
      expect(store.list[5].id).toBe(5)
    })

    it('fetches each story on its own when the call fails', async () => {
      mockFetchMultiplev2.mockRejectedValue(new Error('Old API'))
      await store.fetchMultiple([1, 2])

      expect(mockFetchv2).toHaveBeenCalledTimes(2)
      expect(store.list[2].id).toBe(2)
    })

    it('fetchByAuthority asks for 20 stories in one call and keeps their order', async () => {
      const ids = Array.from({ length: 20 }, (_, i) => 40 - i)
      mockFetchStories.mockResolvedValue(ids)

      const result = await store.fetchByAuthority(5, 20)

      expect(mockFetchMultiplev2).toHaveBeenCalledTimes(1)
      expect(mockFetchv2).not.toHaveBeenCalled()
      expect(result.map((s) => s.id)).toEqual(ids)
    })

    it('the stories page makes 2 story calls and no place calls for its first 20', async () => {
      const ids = Array.from({ length: 100 }, (_, i) => i + 1)

      // What pages/stories/[[groupid]].vue does on load and on the first loadMore, then what
      // each StoryOne asks for as it renders.
      await store.fetchMultiple(ids.slice(0, 10))
      await store.fetchMultiple(ids.slice(10, 20))
      for (const id of ids.slice(0, 20)) {
        const story = await store.fetch(id)
        await userStore.fetchPublicLocation(story.userid)
      }

      expect(mockFetchMultiplev2).toHaveBeenCalledTimes(2)
      expect(mockFetchv2).not.toHaveBeenCalled()
      expect(mockFetchPublicLocation).not.toHaveBeenCalled()
    })
  })
})
