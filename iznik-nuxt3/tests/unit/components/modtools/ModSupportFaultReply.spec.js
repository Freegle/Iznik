import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ModSupportFaultReply from '~/modtools/components/ModSupportFaultReply.vue'

const mockReply = vi.fn()

vi.mock('~/api', () => ({
  default: () => ({ forumreply: { reply: mockReply } }),
}))

let finish

const stubs = {
  NoticeMessage: { template: '<div class="notice"><slot /></div>' },
  ExternalLink: {
    props: ['href'],
    template: '<a :href="href"><slot /></a>',
  },
  SpinButton: {
    props: ['label', 'disabled'],
    emits: ['handle'],
    template:
      '<button :disabled="disabled" @click="$emit(\'handle\', finish)">{{ label }}</button>',
    setup: () => ({ finish: (...args) => finish(...args) }),
  },
  'v-icon': true,
  'b-button': {
    template: '<button @click="$emit(\'click\')"><slot /></button>',
    emits: ['click'],
  },
  'b-form-textarea': {
    props: ['modelValue'],
    emits: ['update:modelValue'],
    template:
      '<textarea :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />',
  },
}

const suggestion = {
  id: 15,
  author: 'Pat_B',
  url: 'https://discourse.example/t/10324/28',
}

async function open() {
  const w = mount(ModSupportFaultReply, {
    props: { suggestion, reply: 'Hi\n\nIt is fixed.\n\nBest wishes' },
    global: { stubs },
  })
  await w.find('[data-testid="faultreply-edit"]').trigger('click')
  return w
}

const words = (w) => w.text().replace(/\s+/g, ' ').trim()

async function press(w, id) {
  await w.find(`[data-testid="${id}"]`).trigger('click')
  await flushPromises()
}

describe('ModSupportFaultReply', () => {
  beforeEach(() => {
    mockReply.mockReset()
    finish = vi.fn()
  })
  afterEach(() => vi.useRealTimers())

  it('is just a button until it is pressed, then the reply tagged for the person who posted', async () => {
    const w = mount(ModSupportFaultReply, {
      props: { suggestion, reply: 'It is fixed.' },
      global: { stubs },
    })
    expect(words(w)).toBe('Edit and post')
    expect(w.find('textarea').exists()).toBe(false)
    await press(w, 'faultreply-edit')
    expect(w.find('textarea').element.value).toBe('@Pat_B It is fixed.')
    expect(words(w)).toContain('Reply to Pat_B on Discourse')
    expect(mockReply).not.toHaveBeenCalled()
  })

  it('posts the text as edited, and says what became of it', async () => {
    mockReply.mockResolvedValue({ sent: true, replyurl: 'https://d/p/9' })
    const w = await open()
    await w.find('textarea').setValue('@Pat_B it is fixed now.')
    await press(w, 'faultreply-post')
    expect(mockReply).toHaveBeenCalledWith(
      15,
      '@Pat_B it is fixed now.',
      false,
      0
    )
    expect(w.emitted('decided')).toEqual([
      [{ sent: true, queued: false, replyurl: 'https://d/p/9' }],
    ])
    expect(finish).toHaveBeenCalledWith(true)
    expect(w.find('[data-testid="faultreply-post"]').exists()).toBe(false)
  })

  it('offers to post anyway in a quiet topic, and then over the new posts it is told of', async () => {
    mockReply.mockResolvedValueOnce({ sent: false, reason: 'quiet' })
    mockReply.mockResolvedValueOnce({
      sent: false,
      reason: 'overtaken',
      newposts: 2,
    })
    mockReply.mockResolvedValueOnce({ sent: true })
    const w = await open()
    await press(w, 'faultreply-post')
    expect(words(w)).toContain(
      'Nobody has posted in this topic for more than two days.'
    )
    expect(words(w)).not.toContain('too late')
    await press(w, 'forumreply-force')
    expect(mockReply.mock.calls[1].slice(2)).toEqual([true, 0])
    expect(words(w)).toContain('2 new posts since this was written.')
    await press(w, 'forumreply-force')
    expect(mockReply.mock.calls[2].slice(2)).toEqual([true, 2])
    expect(w.emitted('decided')).toHaveLength(1)
  })

  it('gives the reason when the text is refused, and can be tried again', async () => {
    mockReply.mockResolvedValue({
      sent: false,
      reason: 'text-refused',
      message: 'The reply contains HTML',
    })
    const w = await open()
    await press(w, 'faultreply-post')
    expect(words(w)).toContain('The reply contains HTML')
    expect(w.find('[data-testid="forumreply-force"]').exists()).toBe(false)
    expect(w.find('[data-testid="faultreply-post"]').exists()).toBe(true)
    expect(w.emitted('decided')).toBeUndefined()
    expect(finish).toHaveBeenCalledWith(false)
  })

  it('keeps the text to copy when somebody else has dealt with the fault', async () => {
    mockReply.mockRejectedValue({
      response: { status: 409, data: { message: 'Already dealt with by Jo' } },
    })
    const w = await open()
    await press(w, 'faultreply-post')
    expect(words(w)).toContain('Already dealt with by Jo')
    expect(w.find('textarea').exists()).toBe(true)
    expect(w.find('[data-testid="faultreply-post"]').exists()).toBe(false)
    expect(w.emitted('decided')).toEqual([
      [{ message: 'Already dealt with by Jo' }],
    ])
  })

  it('waits a minute before another try when Discourse did not confirm the post', async () => {
    vi.useFakeTimers()
    mockReply.mockResolvedValue({ sent: false, reason: 'unconfirmed' })
    const w = await open()
    const button = () => w.find('[data-testid="faultreply-post"]')
    await button().trigger('click')
    await vi.advanceTimersByTimeAsync(1000)
    expect(words(w)).toContain('Discourse did not confirm this reply.')
    expect(button().attributes('disabled')).toBeDefined()
    await vi.advanceTimersByTimeAsync(60000)
    expect(button().attributes('disabled')).toBeUndefined()
  })

  it('cannot post a blank reply, and keeps what was written when cancelled', async () => {
    const w = await open()
    await w.find('textarea').setValue('  ')
    expect(
      w.find('[data-testid="faultreply-post"]').attributes('disabled')
    ).toBeDefined()
    await w.find('textarea').setValue('My words')
    await press(w, 'faultreply-cancel')
    expect(w.find('textarea').exists()).toBe(false)
    await press(w, 'faultreply-edit')
    expect(w.find('textarea').element.value).toBe('My words')
  })
})
