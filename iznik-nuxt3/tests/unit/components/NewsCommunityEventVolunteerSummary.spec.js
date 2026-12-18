import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent, h, Suspense } from 'vue'
import NewsCommunityEventVolunteerSummary from '~/components/NewsCommunityEventVolunteerSummary.vue'

const { mockForUser, mockVolForUser } = vi.hoisted(() => {
  const { ref } = require('vue')
  return {
    mockForUser: ref([1, 2, 3]),
    mockVolForUser: ref([4, 5]),
  }
})

const mockCommunityEventStore = {
  fetchList: vi.fn().mockResolvedValue(undefined),
  fetch: vi.fn().mockResolvedValue({ title: 'Test Event' }),
  get forUser() {
    return mockForUser.value
  },
}

const mockVolunteeringStore = {
  fetchList: vi.fn().mockResolvedValue(undefined),
  fetch: vi.fn().mockResolvedValue({ title: 'Test Volunteering' }),
  get forUser() {
    return mockVolForUser.value
  },
}

vi.mock('~/stores/communityevent', () => ({
  useCommunityEventStore: () => mockCommunityEventStore,
}))

vi.mock('~/stores/volunteering', () => ({
  useVolunteeringStore: () => mockVolunteeringStore,
}))

describe('NewsCommunityEventVolunteerSummary', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockForUser.value = [1, 2, 3]
    mockVolForUser.value = [4, 5]
    mockCommunityEventStore.fetch.mockResolvedValue({ title: 'Test Event' })
    mockVolunteeringStore.fetch.mockResolvedValue({
      title: 'Test Volunteering',
    })
  })

  async function createWrapper() {
    const TestWrapper = defineComponent({
      setup() {
        return () =>
          h(Suspense, null, {
            default: () => h(NewsCommunityEventVolunteerSummary),
            fallback: () => h('div', 'Loading...'),
          })
      },
    })

    const wrapper = mount(TestWrapper, {
      global: {
        stubs: {
          'v-icon': {
            template: '<span class="v-icon" :data-icon="icon" />',
            props: ['icon'],
          },
          NuxtLink: {
            template:
              '<a class="nuxt-link" :href="to" :data-to="to"><slot /></a>',
            props: ['to'],
          },
        },
      },
    })

    await flushPromises()
    return wrapper
  }

  // One line on the ChitChat page: how many of each, each count a link to its
  // list. It used to be a card with the first title of each, which took a third
  // of a phone screen before any post.
  describe('rendering', () => {
    it('shows the counts on one line', async () => {
      const wrapper = await createWrapper()
      const row = wrapper.find('.summary-line')

      expect(row.exists()).toBe(true)
      expect(row.text()).toContain('3 events')
      expect(row.text()).toContain('2 volunteer roles')
    })

    it('links each count to its list', async () => {
      const wrapper = await createWrapper()

      expect(wrapper.find('[data-to="/communityevents"]').text()).toBe(
        '3 events'
      )
      expect(wrapper.find('[data-to="/volunteerings"]').text()).toBe(
        '2 volunteer roles'
      )
    })

    it('says 1 event and 1 volunteer role for one of each', async () => {
      mockForUser.value = [1]
      mockVolForUser.value = [4]
      const wrapper = await createWrapper()

      expect(wrapper.find('[data-to="/communityevents"]').text()).toBe(
        '1 event'
      )
      expect(wrapper.find('[data-to="/volunteerings"]').text()).toBe(
        '1 volunteer role'
      )
    })

    it('leaves out a kind there is none of', async () => {
      mockVolForUser.value = []
      const wrapper = await createWrapper()

      expect(wrapper.text()).toContain('3 events')
      expect(wrapper.find('[data-to="/volunteerings"]').exists()).toBe(false)
      expect(wrapper.find('.summary-sep').exists()).toBe(false)
    })

    it('does not render when there are no events or opportunities', async () => {
      mockForUser.value = []
      mockVolForUser.value = []
      const wrapper = await createWrapper()

      expect(wrapper.find('.summary-line').exists()).toBe(false)
    })

    it('shows the calendar icon', async () => {
      const wrapper = await createWrapper()

      expect(wrapper.find('.v-icon[data-icon="calendar-alt"]').exists()).toBe(
        true
      )
    })
  })

  describe('data', () => {
    it('fetches both lists', async () => {
      await createWrapper()

      expect(mockCommunityEventStore.fetchList).toHaveBeenCalled()
      expect(mockVolunteeringStore.fetchList).toHaveBeenCalled()
    })

    it('does not fetch the details of any one item', async () => {
      await createWrapper()

      expect(mockCommunityEventStore.fetch).not.toHaveBeenCalled()
      expect(mockVolunteeringStore.fetch).not.toHaveBeenCalled()
    })
  })
})
