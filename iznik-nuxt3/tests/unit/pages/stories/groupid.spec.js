import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, Suspense, h } from 'vue'

import StoriesPage from '~/pages/stories/[[groupid]].vue'

vi.mock('~/components/StoryOne', () => ({
  default: { template: '<div class="story-one" />', props: ['id', 'groupId'] },
}))
vi.mock('~/components/GroupSelect', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/ScrollGrid', () => ({
  default: {
    props: ['items'],
    emits: ['loadMore'],
    template:
      '<div><slot name="header" /><button class="more" @click="$emit(\'loadMore\', 10)" /></div>',
  },
}))
vi.mock('~/composables/useBuildHead', () => ({
  buildHead: vi.fn().mockReturnValue({}),
}))
vi.mock('~/composables/useStoryAdd', () => ({
  useStoryAdd: () => ({
    showStoryAddModal: false,
    showAddModal: vi.fn(),
    loginRequired: vi.fn(),
  }),
}))

const ids = Array.from({ length: 100 }, (_, i) => i + 1)

const mockStoryStore = {
  recent: [],
  list: {},
  fetchRecent: vi.fn(),
  fetchByGroup: vi.fn(),
  fetchMultiple: vi.fn().mockResolvedValue(undefined),
}

vi.mock('~/stores/stories', () => ({
  useStoryStore: () => mockStoryStore,
}))
vi.mock('~/stores/group', () => ({
  useGroupStore: () => ({ fetch: vi.fn(), get: vi.fn() }),
}))
vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({ user: null }),
}))

const route = {
  params: {},
  query: {},
  path: '/stories',
  name: 'stories',
  fullPath: '/stories',
  matched: [],
  meta: {},
}

vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  return {
    ...actual,
    useRoute: () => route,
    useRouter: () => ({ push: vi.fn() }),
  }
})

globalThis.__testUseRoute = () => route
globalThis.useHead = vi.fn()
globalThis.useRuntimeConfig = () => ({ public: {} })

describe('pages/stories/[[groupid]].vue', () => {
  function mountPage() {
    const Wrapper = defineComponent({
      setup() {
        return () => h(Suspense, null, { default: () => h(StoriesPage) })
      },
    })
    return mount(Wrapper, {
      global: {
        plugins: [createPinia()],
        stubs: {
          'client-only': { template: '<div><slot /></div>' },
          'b-col': { template: '<div><slot /></div>' },
          'b-row': { template: '<div><slot /></div>' },
          'b-button': { template: '<button><slot /></button>' },
          'v-icon': { template: '<i />' },
        },
      },
    })
  }

  beforeEach(() => {
    vi.clearAllMocks()
    setActivePinia(createPinia())
    mockStoryStore.fetchRecent.mockImplementation(() => {
      mockStoryStore.recent = ids
    })
  })

  it('asks for the first 10 stories together, then the next 10 when more are shown', async () => {
    const wrapper = mountPage()
    await flushPromises()

    expect(mockStoryStore.fetchMultiple).toHaveBeenCalledTimes(1)
    expect(mockStoryStore.fetchMultiple).toHaveBeenCalledWith(ids.slice(0, 10))

    await wrapper.find('button.more').trigger('click')
    await flushPromises()

    expect(mockStoryStore.fetchMultiple).toHaveBeenCalledTimes(2)
    expect(mockStoryStore.fetchMultiple).toHaveBeenLastCalledWith(
      ids.slice(10, 20)
    )
  })
})
