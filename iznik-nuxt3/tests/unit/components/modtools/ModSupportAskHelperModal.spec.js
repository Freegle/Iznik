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
    template:
      '<div class="assistant">{{ question.text }}</div><slot name="answer" text="No reply is needed." /><slot name="answer" :text="answer" />',
    data: () => ({ answer: '**Suggested reply**\n> It is fixed.' }),
  },
}))

vi.mock('~/modtools/components/ModSupportFaultReply.vue', () => ({
  default: {
    name: 'ModSupportFaultReply',
    props: ['suggestion', 'reply'],
    emits: ['decided'],
    template: '<div class="faultreply">{{ reply }}</div>',
  },
}))

const suggestion = { id: 15, topictitle: 'Expired posts', author: 'Pat' }

function make(props = {}) {
  return mount(ModSupportAskHelperModal, {
    props: {
      suggestion,
      question: { text: 'Why?' },
      cansend: true,
      ...props,
    },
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

  it('offers to post only an answer with a suggested reply in it, and only when sending is set up', () => {
    const replies = make().findAll('.faultreply')
    expect(replies.map((r) => r.text())).toEqual(['It is fixed.'])
    expect(make({ cansend: false }).find('.faultreply').exists()).toBe(false)
  })

  it('closes when the reply is posted, and only then says so', async () => {
    const w = make()
    const what = { sent: true, queued: false, replyurl: 'https://d/p/9' }
    await w.findComponent('.faultreply').vm.$emit('decided', what)
    expect(mockHide).toHaveBeenCalledTimes(1)
    expect(w.emitted('decided')).toBeUndefined()
    await w.find('.modal').trigger('keyup.esc')
    expect(w.emitted('decided')).toEqual([[what]])
  })

  it('stays open when somebody else got there first, and says so once it is closed', async () => {
    const w = make()
    const what = { message: 'Already dealt with by Jo' }
    await w.findComponent('.faultreply').vm.$emit('decided', what)
    expect(mockHide).not.toHaveBeenCalled()
    await w.find('.modal').trigger('keyup.esc')
    await w.find('.modal').trigger('keyup.esc')
    expect(w.emitted('decided')).toEqual([[what]])
  })
})
