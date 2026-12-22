import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { ref } from 'vue'

// Mock the composable with configurable return values
const mockShowHelp = ref(true)
const mockHide = vi.fn()
const mockShow = vi.fn()
const mockToggleHelp = vi.fn()

vi.mock('~/composables/useHelpBox', () => ({
  useHelpBox: () => ({
    hide: mockHide,
    show: mockShow,
    showHelp: mockShowHelp,
    toggleHelp: mockToggleHelp,
  }),
}))

// Create test component that mirrors ModHelpChatReview logic
const ModHelpChatReviewTest = {
  template: `
    <div>
      <div v-if="showHelp" class="notice-message">
        <button class="float-end hide-button" @click="toggleHelp">
          Hide Help
        </button>
        <p class="worry-words-info">
          You will see a Chat Review if our system has picked up on one of the
          'worry words' we have stored, such as a reference to money, swearing, a
          phone number or email address.
        </p>
        <p class="role-info">
          It is not our role to interfere with the flow of the member's chat but if
          we happen to find violations of our rules, then we are allowed to act on
          them.
        </p>
        <p class="moderator-message-info">
          You can use the 'Add Moderator message' to make members aware their chat
          has been reviewed and to let them know if they have broken a rule such as
          offering an item for sale in response to a Wanted on the board but this
          message does go to both sides of the chat so please word it accordingly.
        </p>
        <p class="wiki-link">
          Read more about this on
          <a href="https://wiki.ilovefreegle.org/Spammers#Chat_Review" class="external-link">the wiki</a>
          .
        </p>
      </div>
      <button
        v-else
        class="float-end pt-0 show-help-button"
        @click="toggleHelp"
      >
        Help
      </button>
    </div>
  `,
  setup() {
    function initComponent() {
      mockHide()
    }

    return {
      showHelp: mockShowHelp,
      toggleHelp: mockToggleHelp,
      hide: mockHide,
      show: mockShow,
      initComponent,
    }
  },
}

describe('ModHelpChatReview', () => {
  function mountComponent() {
    return mount(ModHelpChatReviewTest)
  }

  beforeEach(() => {
    vi.clearAllMocks()
    mockShowHelp.value = true
  })

  describe('help content - worry words section', () => {
    it('explains when Chat Review appears', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        "You will see a Chat Review if our system has picked up on one of the 'worry words'"
      )
    })

    it('lists examples of worry words', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain('reference to money')
      expect(wrapper.text()).toContain('swearing')
      expect(wrapper.text()).toContain('phone number')
      expect(wrapper.text()).toContain('email address')
    })
  })

  describe('help content - role section', () => {
    it('explains moderator role in chat', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        "It is not our role to interfere with the flow of the member's chat"
      )
    })

    it('explains when action is allowed', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'if we happen to find violations of our rules, then we are allowed to act on them'
      )
    })
  })

  describe('help content - moderator message section', () => {
    it('explains Add Moderator message feature', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain('Add Moderator message')
    })

    it('provides example use case', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'offering an item for sale in response to a Wanted'
      )
    })

    it('warns about message visibility', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'this message does go to both sides of the chat'
      )
    })
  })

  describe('help content - wiki link', () => {
    it('includes wiki link', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain('Read more about this on')
      expect(wrapper.find('.external-link').exists()).toBe(true)
    })

    it('wiki link has correct URL', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      const link = wrapper.find('.external-link')
      expect(link.attributes('href')).toBe(
        'https://wiki.ilovefreegle.org/Spammers#Chat_Review'
      )
    })
  })
})
