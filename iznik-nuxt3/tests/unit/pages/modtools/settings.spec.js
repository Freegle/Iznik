import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'
import SettingsPage from '~/modtools/pages/settings/[[id]].vue'

const mockMe = ref(null)
vi.mock('~/composables/useMe', () => ({ useMe: () => ({ me: mockMe }) }))

const mockRoute = { params: {} }
vi.mock('#imports', async () => ({
  ...(await vi.importActual('vue')),
  useRoute: () => mockRoute,
}))

function mountPage() {
  return mount(SettingsPage, {
    global: {
      mocks: { me: mockMe },
      stubs: {
        ModSettingsSearch: true,
        NoticeMessage: true,
        'b-tabs': {
          props: ['modelValue'],
          template: '<div class="tabs" :data-index="modelValue"><slot /></div>',
        },
        'b-tab': { template: '<div><slot name="title" /><slot /></div>' },
        // The real one reads the volunteer's name and email as it renders.
        ModSettingsPersonal: {
          setup: () => ({ email: mockMe.value.email }),
          template: '<div class="personal">{{ email }}</div>',
        },
        ModSettingsGroup: {
          props: ['initialGroup'],
          template: '<div class="group">{{ initialGroup }}</div>',
        },
        ModSettingsModConfig: { template: '<div class="modconfig" />' },
      },
    },
  })
}

describe('ModTools settings page', () => {
  beforeEach(() => {
    mockMe.value = null
    mockRoute.params = {}
  })

  // The layout puts the sign-in box over the page.
  it('waits for a signed-out volunteer to sign in, then shows their settings', async () => {
    const wrapper = mountPage()
    expect(wrapper.find('.tabs').exists()).toBe(false)

    mockMe.value = { id: 1, email: 'val@example.com' }
    await flushPromises()
    expect(wrapper.find('.personal').text()).toBe('val@example.com')
    expect(wrapper.find('.tabs').attributes('data-index')).toBe('0')
  })

  it('opens the community a link names, after they sign in', async () => {
    mockRoute.params = { id: '42' }
    const wrapper = mountPage()

    mockMe.value = { id: 1, email: 'val@example.com' }
    await flushPromises()
    expect(wrapper.find('.tabs').attributes('data-index')).toBe('1')
    expect(wrapper.find('.group').text()).toBe('42')
  })
})
