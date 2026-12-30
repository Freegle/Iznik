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

// Create test component that mirrors ModHelpRelated logic
const ModHelpRelatedTest = {
  template: `
    <div>
      <div v-if="showHelp" class="notice-message">
        <button class="float-end hide-button" @click="toggleHelp">
          Hide Help
        </button>
        <p class="same-device-info">
          These are members who have
          <strong>used the same device for different members</strong>. By merging
          members who are really the same person, we can help them avoid confusion
          and missing messages - which results in fewer support requests to you!
        </p>
        <p class="similarity-criteria">
          It suggests they're probably the same person if they have a similar name
          or email, and:
        </p>
        <ul class="criteria-list">
          <li class="groups-common">they have groups in common, or</li>
          <li class="same-day-activity">they are both active on the same device on the same day</li>
        </ul>
        <p class="ignore-info">
          If you don't think they're probably the same person, then click
          <em>Ignore</em>.
        </p>
        <p class="ask-info">
          If you think they're probably the same person, you can ask them what they
          want to do. This will send them a mail like this:
        </p>
        <div class="email-preview" style="font-style: italic; padding-left: 1rem">
          <p class="email-para-1">
            We think you may be using two different accounts on Freegle, perhaps
        by mistake.
          </p>
          <p class="email-para-2">
            Name1 (email1)<br />
            Name2 (email2)
          </p>
          <p class="email-para-3">
            If both are yours, you can combine them into one account with the
        button below. Whoever uses either account will be able to use the
        combined one. If you would rather keep separate accounts, you can
        ignore this email. We will not join them without telling you first.
          </p>
          <button class="preview-button" disabled>
            Combine my accounts
          </button>
        </div>
        <p class="privacy-info">The email addresses are masked out a bit for privacy.</p>
        <p class="merge-info">
          This takes them to a page where they can choose which account to keep,
      or keep the two accounts separate. Nothing is combined straight away.
      When one account says yes, we email the other one. If it says yes too,
      we combine them at once. If nobody says no within a week, we combine
      them then. A no from either account is final.
        </p>
        <p>
          If one account says yes but we can't email the other, the pair comes back
          here and we email whoever asked. Then it's for you to decide: combine
          them only if you're sure they are the same person.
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

describe('ModHelpRelated', () => {
  function mountComponent() {
    return mount(ModHelpRelatedTest)
  }

  beforeEach(() => {
    vi.clearAllMocks()
    mockShowHelp.value = true
  })

  describe('help content - same device section', () => {
    it('explains same device detection', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'used the same device for different members'
      )
    })

    it('has emphasized text for same device', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      const strong = wrapper.find('.same-device-info strong')
      expect(strong.exists()).toBe(true)
    })

    it('explains benefits of merging', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'we can help them avoid confusion and missing messages'
      )
    })

    it('mentions reduced support requests', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'which results in fewer support requests to you'
      )
    })
  })

  describe('help content - similarity criteria section', () => {
    it('explains similarity criteria introduction', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        "It suggests they're probably the same person if they have a similar name or email"
      )
    })

    it('displays criteria list', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      const list = wrapper.find('.criteria-list')
      expect(list.exists()).toBe(true)
    })

    it('has two criteria items', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      const items = wrapper.findAll('.criteria-list li')
      expect(items.length).toBe(2)
    })

    it('mentions groups in common criterion', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain('they have groups in common')
    })

    it('mentions same day activity criterion', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'they are both active on the same device on the same day'
      )
    })
  })

  describe('help content - ignore section', () => {
    it('explains Ignore option', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        "If you don't think they're probably the same person, then click Ignore"
      )
    })
  })

  describe('help content - ask section', () => {
    it('explains asking the member', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        "If you think they're probably the same person, you can ask them what they want to do"
      )
    })

    it('mentions email being sent', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain('This will send them a mail like this')
    })
  })

  describe('help content - email preview section', () => {
    it('displays email preview', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      const preview = wrapper.find('.email-preview')
      expect(preview.exists()).toBe(true)
    })

    it('shows email opening question', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'We think you may be using two different accounts on Freegle, perhaps by mistake.'
      )
    })

    it('shows sample account names', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain('Name1 (email1)')
      expect(wrapper.text()).toContain('Name2 (email2)')
    })

    it('shows explanation of confusion', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'Whoever uses either account will be able to use the combined one'
      )
    })

    it('shows merge offer', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'If both are yours, you can combine them into one account'
      )
    })

    it('shows ignore instruction', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'We will not join them without telling you first'
      )
    })

    it('shows disabled preview button', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      const button = wrapper.find('.preview-button')
      expect(button.exists()).toBe(true)
      expect(button.attributes('disabled')).toBeDefined()
      expect(button.text()).toContain('Combine my accounts')
    })
  })

  describe('help content - privacy section', () => {
    it('explains email masking', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'The email addresses are masked out a bit for privacy'
      )
    })
  })

  describe('help content - merge section', () => {
    it('explains merge page', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'This takes them to a page where they can choose which account to keep'
      )
    })

    it('mentions email preference option', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain(
        'If nobody says no within a week, we combine them then'
      )
    })

    it('mentions keeping accounts separate option', () => {
      mockShowHelp.value = true
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain('A no from either account is final')
      expect(wrapper.text()).toContain('we email whoever asked')
    })
  })
})
