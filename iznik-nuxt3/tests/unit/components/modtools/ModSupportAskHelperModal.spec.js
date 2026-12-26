import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import ModSupportAskHelperModal from '~/modtools/components/ModSupportAskHelperModal.vue'

const mockShow = vi.fn()
const mockHide = vi.fn()

vi.mock('~/composables/useOurModal', async () => {
  const { ref } = await import('vue')
  return {
    useOurModal: () => ({ modal: ref(null), show: mockShow, hide: mockHide }),
  }
})

vi.mock('~/modtools/components/ModSupportAIAssistant.vue', () => ({
  default: {
    name: 'ModSupportAIAssistant',
    props: ['question'],
    template: '<div class="assistant">{{ question.text }}</div>',
  },
}))

function make() {
  return mount(ModSupportAskHelperModal, {
    props: { title: 'Expired posts', question: { text: 'Why?' } },
    global: {
      stubs: {
        'b-modal': {
          props: ['title'],
          emits: ['hidden'],
          template:
            '<div class="modal" :data-title="title" @keyup.esc="$emit(\'hidden\')"><slot /><slot name="footer" /></div>',
        },
        'b-button': {
          template: '<button @click="$emit(\'click\')"><slot /></button>',
          emits: ['click'],
        },
      },
    },
  })
}

describe('ModSupportAskHelperModal', () => {
  beforeEach(() => {
    mockShow.mockReset()
    mockHide.mockReset()
  })

  it('puts the question to the AI Support Helper under the name of the topic', () => {
    const w = make()
    expect(w.find('.modal').attributes('data-title')).toBe('Expired posts')
    expect(w.find('.assistant').text()).toBe('Why?')
  })

  it('is closed by its button and can be opened again', async () => {
    const w = make()
    await w.find('button').trigger('click')
    expect(mockHide).toHaveBeenCalledTimes(1)
    w.vm.show()
    expect(mockShow).toHaveBeenCalledTimes(1)
  })

  it('says it is closed however it was closed, so that the next change of page is not stopped', async () => {
    const w = make()
    await w.find('.modal').trigger('keyup.esc')
    expect(mockHide).toHaveBeenCalledTimes(1)
  })
})
