import { describe, it, expect } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import SwitchAccountModal from '~/components/SwitchAccountModal.vue'
import { askToSwitchAccount } from '~/composables/emailedLinkSignIn'

function mountModal() {
  return mount(SwitchAccountModal, {
    global: {
      stubs: {
        'b-modal': {
          template:
            '<div v-if="modelValue" class="modal"><h5>{{ title }}</h5><slot /><slot name="footer" /><button class="close" @click="$emit(\'update:modelValue\', false)" /></div>',
          props: ['modelValue', 'title'],
          emits: ['update:modelValue'],
        },
        'b-button': {
          template:
            '<button class="btn" @click="$emit(\'click\')"><slot /></button>',
          emits: ['click'],
        },
      },
    },
  })
}

describe('SwitchAccountModal', () => {
  it('shows nothing until there is a question', () => {
    expect(mountModal().find('.modal').exists()).toBe(false)
  })

  it('asks, names only the account they are in, and switches on request', async () => {
    const wrapper = mountModal()
    const answer = askToSwitchAccount('Alex Example')
    await flushPromises()

    expect(wrapper.text()).toContain(
      "You're signed in as Alex Example. This link is for a different account."
    )
    const buttons = wrapper.findAll('.btn')
    expect(buttons.map((b) => b.text())).toEqual([
      'Switch account',
      'Stay signed in as Alex Example',
    ])

    await buttons[0].trigger('click')
    expect(await answer).toBe('switch')
    await flushPromises()
    expect(wrapper.find('.modal').exists()).toBe(false)
  })

  it('stays when closed any other way', async () => {
    const wrapper = mountModal()
    const answer = askToSwitchAccount('Alex Example')
    await flushPromises()

    await wrapper.find('.close').trigger('click')
    expect(await answer).toBe('stay')
  })
})
