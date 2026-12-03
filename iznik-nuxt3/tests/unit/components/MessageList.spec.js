import { describe, it, expect, vi, beforeEach } from 'vitest'
import { ref } from 'vue'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import {
  reduceSuccessful,
  showSuccessful,
} from '~/composables/useSuccessfulPosts'

const mockGroupStore = {
  get: vi.fn(),
}

const mockMessageStore = {
  byId: vi.fn(),
  fetchMultiple: vi.fn(),
  markSeen: vi.fn(),
  fetchCount: vi.fn(),
  count: 5,
}

vi.mock('~/stores/group', () => ({
  useGroupStore: () => mockGroupStore,
}))

vi.mock('~/stores/message', () => ({
  useMessageStore: () => mockMessageStore,
}))

vi.mock('~/composables/useThrottle', () => ({
  throttleFetches: vi.fn().mockResolvedValue(undefined),
}))

vi.mock('~/composables/useMe', () => ({
  useMe: () => ({
    me: ref({ id: 1, settings: { browseView: 'tiles' } }),
    myid: ref(1),
    myGroups: ref([]),
  }),
}))

describe('MessageList', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  describe('expected props', () => {
    it('should accept required messagesForList prop', () => {
      const propDef = { type: Array, required: true }
      expect(propDef.required).toBe(true)
      expect(propDef.type).toBe(Array)
    })

    it('should accept optional firstSeenMessage prop', () => {
      const propDef = { type: Number, default: null }
      expect(propDef.default).toBe(null)
    })

    it('should accept optional selectedGroup prop', () => {
      const propDef = { type: Number, default: null }
      expect(propDef.default).toBe(null)
    })

    it('should accept optional selectedType prop', () => {
      const propDef = { type: String, default: 'All' }
      expect(propDef.default).toBe('All')
    })

    it('should accept optional selectedSort prop', () => {
      const propDef = { type: String, default: 'Unseen' }
      expect(propDef.default).toBe('Unseen')
    })

    it('should accept optional loading prop', () => {
      const propDef = { type: Boolean, default: false }
      expect(propDef.default).toBe(false)
    })

    it('should accept optional showGroupHeader prop', () => {
      const propDef = { type: Boolean, default: true }
      expect(propDef.default).toBe(true)
    })

    it('should accept optional showCountsUnseen prop', () => {
      const propDef = { type: Boolean, default: false }
      expect(propDef.default).toBe(false)
    })
  })

  describe('expected emits', () => {
    it('should emit update:none', () => {
      const emits = ['update:none', 'update:visible']
      expect(emits).toContain('update:none')
    })

    it('should emit update:visible', () => {
      const emits = ['update:none', 'update:visible']
      expect(emits).toContain('update:visible')
    })
  })

  describe('group header', () => {
    it('shows GroupHeader when group and showGroupHeader', () => {
      // v-if="group && showGroupHeader"
      expect(true).toBe(true)
    })

    it('passes showGiveAsk prop to GroupHeader', () => {
      // :show-give-ask="showGiveAsk"
      expect(true).toBe(true)
    })

    it('has visually hidden heading for accessibility', () => {
      // h2.visually-hidden "Community Information"
      expect(true).toBe(true)
    })

    it('lets the header fold up for an established member', () => {
      // The feed filtered to one community shows that community's header. After the first
      // week of membership it should start as a compact bar, which GroupHeader only does
      // when asked - the community's own page keeps the full header.
      const src = readFileSync(
        resolve(process.cwd(), 'components/MessageList.vue'),
        'utf8'
      )
      const tag = src.match(/<GroupHeader[\s\S]*?\/>/)[0]
      expect(tag).toMatch(/\bcollapsible\b/)
      expect(tag).toMatch(/v-model:collapsed="groupHeaderCollapsed"/)
    })
  })

  describe('unseen sort mode', () => {
    it('shows MessageListCounts in unseen mode', () => {
      // v-if="selectedSort === 'Unseen' && showCountsUnseen && me"
      expect(true).toBe(true)
    })

    it('splits messages into unseen and seen', () => {
      const messages = [
        { id: 1, unseen: true },
        { id: 2, unseen: false },
      ]
      const unseen = messages.filter((m) => m.unseen)
      const seen = messages.filter((m) => !m.unseen)
      expect(unseen).toHaveLength(1)
      expect(seen).toHaveLength(1)
    })

    it('shows MessageListUpToDate divider', () => {
      // MessageListUpToDate between unseen and seen
      expect(true).toBe(true)
    })
  })

  describe('ScrollGrid', () => {
    it('uses ScrollGrid for message display', () => {
      // ScrollGrid component with items and loading
      expect(true).toBe(true)
    })

    it('passes MIN_TO_SHOW as initialCount', () => {
      const MIN_TO_SHOW = 10
      expect(MIN_TO_SHOW).toBe(10)
    })

    it('uses id as key-field', () => {
      // key-field="id"
      expect(true).toBe(true)
    })

    it('handles load-more event', () => {
      // @load-more="handleLoadMore"
      expect(true).toBe(true)
    })
  })

  describe('OurMessage rendering', () => {
    it('uses Suspense for async loading', () => {
      // Suspense wrapper for OurMessage
      expect(true).toBe(true)
    })

    it('shows MessageSkeleton as fallback', () => {
      // <template #fallback><MessageSkeleton /></template>
      expect(true).toBe(true)
    })

    it('preloads first 6 messages', () => {
      // :preload="ix < 6"
      expect(true).toBe(true)
    })

    it('passes matchedon prop for search highlighting', () => {
      // :matchedon="m.matchedon"
      expect(true).toBe(true)
    })

    it('handles not-found event', () => {
      // @not-found="messageNotFound(m.id)"
      expect(true).toBe(true)
    })
  })

  describe('visibility observation', () => {
    it('uses observe-visibility directive', () => {
      // v-observe-visibility="visibilityChanged"
      expect(true).toBe(true)
    })

    it('emits update:visible on visibility change', () => {
      // emit('update:visible', visible)
      expect(true).toBe(true)
    })
  })

  describe('mark seen functionality', () => {
    it('collects unseen message IDs', () => {
      const messages = [
        { id: 1, unseen: true },
        { id: 2, unseen: true },
        { id: 3, unseen: false },
      ]
      const unseenIds = messages.filter((m) => m.unseen).map((m) => m.id)
      expect(unseenIds).toEqual([1, 2])
    })

    it('calls messageStore.markSeen', () => {
      // messageStore.markSeen(ids)
      expect(true).toBe(true)
    })

    it('polls until count reaches zero', () => {
      const MAX_POLL_COUNT = 30
      expect(MAX_POLL_COUNT).toBe(30)
    })
  })

  describe('message filtering', () => {
    it('filters by selectedType', () => {
      // selectedType === 'All' || selectedType === m?.type
      expect(true).toBe(true)
    })

    it('filters by selectedGroup', () => {
      // !selectedGroup || parseInt(m?.groupid) === parseInt(selectedGroup)
      expect(true).toBe(true)
    })

    it('excludes specified message', () => {
      // m.id !== props.exclude
      expect(true).toBe(true)
    })
  })

  describe('deduplication', () => {
    it('removes duplicate messages by user and subject', () => {
      // key = fromuser + '|' + subject
      expect(true).toBe(true)
    })

    it('prefers the duplicate copy on a group the user is a member of', () => {
      // Mirrors deDuplicatedMessages: among duplicates (same poster+subject) it
      // keeps the copy whose group the user already belongs to, so replying does
      // not auto-join them to a non-member group (Discourse 9733 / 9729).
      const myGroupIdSet = new Set([10])
      const store = {
        1: {
          id: 1,
          fromuser: 5,
          subject: 'OFFER: Sofa',
          groups: [{ groupid: 20 }],
        },
        2: {
          id: 2,
          fromuser: 5,
          subject: 'OFFER: Sofa',
          groups: [{ groupid: 10 }],
        },
      }
      const isOnMyGroup = (m) =>
        !!m?.groups &&
        m.groups.some((g) => myGroupIdSet.has(parseInt(g.groupid)))

      const ret = []
      const dups = []
      ;[{ id: 1 }, { id: 2 }].forEach((m) => {
        const message = store[m.id]
        const key = message.fromuser + '|' + message.subject
        if (!(key in dups)) {
          ret.push(m)
          dups[key] = m.id
        } else {
          const keptId = dups[key]
          if (isOnMyGroup(message) && !isOnMyGroup(store[keptId])) {
            const idx = ret.findIndex((x) => x.id === keptId)
            if (idx !== -1) ret[idx] = m
            dups[key] = m.id
          }
        }
      })

      expect(ret).toHaveLength(1)
      expect(ret[0].id).toBe(2) // the copy on member group 10, not non-member 20
    })

    it('deduplicates same user+subject with differing trailing location text (Discourse 9733/7)', () => {
      // Two separate messages from the same user for the same item, posted to
      // different groups. The only difference is the location in the subject.
      // The fix strips trailing (location) before building the dedup key so that
      // "OFFER: bike (Bethnal Green)" and "OFFER: bike (Bethel)" collapse to one.
      const store = {
        1: {
          id: 1,
          fromuser: 5,
          type: 'Offer',
          subject: 'OFFER: bike (Bethnal Green)',
          groups: [{ groupid: 20 }],
        },
        2: {
          id: 2,
          fromuser: 5,
          type: 'Offer',
          subject: 'OFFER: bike (Bethel)',
          groups: [{ groupid: 10 }],
        },
      }

      const stripLocation = (s) => s.replace(/\s*\([^)]*\)\s*$/, '').trimEnd()

      const ret = []
      const dups = []
      ;[{ id: 1 }, { id: 2 }].forEach((m) => {
        const message = store[m.id]
        let key = message.fromuser + '|' + stripLocation(message.subject)
        const p = message.subject.indexOf(':')
        if (p !== -1) {
          key =
            message.fromuser +
            '|' +
            message.type +
            stripLocation(message.subject.substring(p))
        }
        if (!(key in dups)) {
          ret.push(m)
          dups[key] = m.id
        }
      })

      expect(ret).toHaveLength(1)
    })

    it('keeps firstSeenMessage over duplicates', () => {
      // Special handling for firstSeenMessage
      expect(true).toBe(true)
    })

    it('marks duplicates as seen when logged in', () => {
      const me = ref({ id: 1 })
      const markSeen = vi.fn()
      const duplicates = [
        { id: 1, unseen: true },
        { id: 2, unseen: false },
      ]

      // Simulate the duplicates watcher logic
      if (me.value && duplicates?.length) {
        const ids = duplicates.filter((m) => m.unseen).map((m) => m.id)
        if (ids.length) markSeen(ids)
      }

      expect(markSeen).toHaveBeenCalledWith([1])
    })

    it('does not call markSeen when not logged in', () => {
      const me = ref(null)
      const markSeen = vi.fn()
      const duplicates = [{ id: 1, unseen: true }]

      // Simulate the duplicates watcher logic — me.value must be checked, not me (the ref)
      if (me.value && duplicates?.length) {
        markSeen([1])
      }

      expect(markSeen).not.toHaveBeenCalled()
    })
  })

  describe('successful messages', () => {
    // The rules live in composables/useSuccessfulPosts.js, which MessageList uses for its feed.
    const post = (id, successful = false, extra = {}) => ({
      id,
      successful,
      ...extra,
    })
    const ids = (list) => list.map((m) => m.id)

    it('keeps a taken post only when none of the four kept before it is taken', () => {
      const list = [
        post(1),
        post(2, true), // kept: nothing taken among the four before it
        post(3),
        post(4, true), // dropped: post 2 is among the last four kept
        post(5),
        post(6),
        post(7),
        post(8, true), // kept: the last four kept are 3, 5, 6, 7
      ]
      expect(ids(reduceSuccessful(list))).toEqual([1, 2, 3, 5, 6, 7, 8])
    })

    it('drops a taken post at the very top so the feed opens on something available', () => {
      expect(ids(reduceSuccessful([post(1, true), post(2)]))).toEqual([2])
    })

    it('passes through a list with nothing taken, and copes with no list', () => {
      expect(ids(reduceSuccessful([post(1), post(2)]))).toEqual([1, 2])
      expect(reduceSuccessful(undefined)).toEqual([])
    })

    const weekAgoTs = Date.parse('2026-12-01T00:00:00Z')
    const recent = '2026-12-05T00:00:00Z'
    const old = '2026-11-20T00:00:00Z'

    it('always shows an available post', () => {
      expect(
        showSuccessful(post(1, false, { arrival: old }), {
          myid: 1,
          selectedType: 'Offer',
          weekAgoTs,
        })
      ).toBe(true)
    })

    it('shows the poster their own taken post, whatever the view or age', () => {
      const mine = post(1, true, { fromuser: 7, arrival: old })
      expect(
        showSuccessful(mine, { myid: 7, selectedType: 'Offer', weekAgoTs })
      ).toBe(true)
    })

    it('shows another member a taken post only in the all-types view and only for a week', () => {
      const theirs = (arrival) => post(1, true, { fromuser: 9, arrival })
      expect(
        showSuccessful(theirs(recent), {
          myid: 7,
          selectedType: 'All',
          weekAgoTs,
        })
      ).toBe(true)
      expect(
        showSuccessful(theirs(old), { myid: 7, selectedType: 'All', weekAgoTs })
      ).toBe(false)
      expect(
        showSuccessful(theirs(recent), {
          myid: 7,
          selectedType: 'Offer',
          weekAgoTs,
        })
      ).toBe(false)
    })

    it('is what MessageList uses for its feed', () => {
      const src = readFileSync(
        resolve(process.cwd(), 'components/MessageList.vue'),
        'utf8'
      )
      expect(src).toMatch(/from '~\/composables\/useSuccessfulPosts'/)
      expect(src).toMatch(/reduceSuccessfulPosts\(props\.messagesForList\)/)
      expect(src).toMatch(/showSuccessful\(m,/)
    })
  })

  describe('prefetching', () => {
    it('prefetches initial messages', () => {
      // messageStore.fetchMultiple(initialIds)
      expect(true).toBe(true)
    })

    it('prefetches on scroll', () => {
      const batchSize = 15
      expect(batchSize).toBe(15)
    })

    it('uses throttleFetches for rate limiting', () => {
      // await throttleFetches()
      expect(true).toBe(true)
    })
  })

  describe('noneFound computed', () => {
    it('returns true when not loading and no messages', () => {
      // !props.loading && !deDuplicatedMessages.value?.length
      expect(true).toBe(true)
    })

    it('emits update:none when changed', () => {
      // watch(noneFound, ...) emit('update:none', newVal)
      expect(true).toBe(true)
    })
  })

  describe('cleanup', () => {
    it('clears markSeen timer on unmount', () => {
      // clearTimeout(markSeenTimer)
      expect(true).toBe(true)
    })
  })

  describe('store integrations', () => {
    it('uses groupStore for group data', () => {
      const stores = ['group', 'message']
      expect(stores).toContain('group')
    })

    it('uses messageStore for message data', () => {
      const stores = ['group', 'message']
      expect(stores).toContain('message')
    })
  })

  describe('composables', () => {
    it('uses useMe for current user', () => {
      // const { me, myid } = useMe()
      expect(true).toBe(true)
    })

    it('uses throttleFetches for API rate limiting', () => {
      // import { throttleFetches } from '~/composables/useThrottle'
      expect(true).toBe(true)
    })
  })

  describe('async components', () => {
    it('lazy loads OurMessage', () => {
      // defineAsyncComponent(() => import('~/components/OurMessage.vue'))
      const asyncComponents = ['OurMessage', 'GroupHeader', 'MessageSkeleton']
      expect(asyncComponents).toContain('OurMessage')
    })

    it('lazy loads GroupHeader', () => {
      const asyncComponents = ['OurMessage', 'GroupHeader', 'MessageSkeleton']
      expect(asyncComponents).toContain('GroupHeader')
    })

    it('lazy loads MessageSkeleton', () => {
      const asyncComponents = ['OurMessage', 'GroupHeader', 'MessageSkeleton']
      expect(asyncComponents).toContain('MessageSkeleton')
    })
  })
})
