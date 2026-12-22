import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { ref } from 'vue'
import ModHelpCheck from '~/modtools/components/ModHelpCheck.vue'

const mockShowHelp = ref(true)
const mockToggleHelp = vi.fn()
vi.mock('~/composables/useHelpBox', () => ({
  useHelpBox: () => ({
    hide: vi.fn(),
    show: vi.fn(),
    showHelp: mockShowHelp,
    toggleHelp: mockToggleHelp,
  }),
}))

const stubs = {
  NoticeMessage: {
    template: '<div class="notice-message"><slot /></div>',
    props: ['variant'],
  },
  'b-button': {
    template: '<button @click="$emit(\'click\')"><slot /></button>',
  },
}

describe('ModHelpCheck', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockShowHelp.value = true
  })

  it('explains the Check oversight queue with accurate wording', () => {
    const wrapper = mount(ModHelpCheck, { global: { stubs } })
    expect(wrapper.text()).toContain(
      'went live by themselves from auto-moderated members'
    )
    expect(wrapper.text()).toContain('two microvolunteers have approved')
    expect(wrapper.text()).toContain('drop off this queue')
    // Must NOT use the inaccurate "treated as checked" phrasing (review finding D2).
    expect(wrapper.text()).not.toContain('treated as checked')
  })

  // The help names the buttons that are on the page and the cards, not ones that are not.
  it('names the real buttons', () => {
    const text = mount(ModHelpCheck, { global: { stubs } }).text()
    expect(text).toContain('Checked')
    expect(text).toContain('Mark these as checked')
    expect(text).toContain('Pull back')
    expect(text).toContain('Should not have published')
    expect(text).not.toContain('"Mark as checked"')
  })

  // The server marks the other copy checked only on an Approve (stampOwnSelfPublishedCopies).
  it('says only an approval on another community counts as a look', () => {
    const text = mount(ModHelpCheck, { global: { stubs } })
      .text()
      .replace(/\s+/g, ' ')
    expect(text).toContain(
      'Approving the post on another of your communities counts as a look too; rejecting or deleting it there does not.'
    )
  })

  it('does not use a dash as punctuation', () => {
    const wrapper = mount(ModHelpCheck, { global: { stubs } })
    expect(wrapper.text()).not.toMatch(/[\u2013\u2014]/)
  })

  it('collapses to a Help button when hidden', () => {
    mockShowHelp.value = false
    const wrapper = mount(ModHelpCheck, { global: { stubs } })
    expect(wrapper.find('.notice-message').exists()).toBe(false)
    expect(wrapper.text()).toContain('Help')
  })

  it('toggles help when the button is clicked', async () => {
    const wrapper = mount(ModHelpCheck, { global: { stubs } })
    await wrapper.find('button').trigger('click')
    expect(mockToggleHelp).toHaveBeenCalled()
  })
})
