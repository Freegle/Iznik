import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ModSupportForumReply from '~/modtools/components/ModSupportForumReply.vue'

const mockSend = vi.fn()
const mockDiscard = vi.fn()
const mockDone = vi.fn()
const mockShow = vi.fn()

vi.mock('~/api', () => ({
  default: () => ({
    forumreply: { send: mockSend, discard: mockDiscard, done: mockDone },
  }),
}))

const NoticeMessage = {
  props: ['variant'],
  template: '<div class="notice" :data-variant="variant"><slot /></div>',
}

// The spinner button is stubbed so a test can press it and see that the
// component always finishes it.
globalThis.__spinFinish = {}

const SpinButton = {
  props: ['label', 'handleParam', 'disabled'],
  emits: ['handle'],
  template:
    '<button class="spin" :data-label="label" :disabled="disabled" @click="$emit(\'handle\', finish, handleParam)">{{ label }}</button>',
  setup(props) {
    const finish = vi.fn()
    globalThis.__spinFinish[props.label] = finish
    return { finish }
  },
}

const stubs = {
  NoticeMessage,
  SpinButton,
  ExternalLink: {
    props: ['href'],
    template: '<a class="ext" :href="href"><slot /></a>',
  },
  ModSupportAskHelperModal: {
    props: ['suggestion', 'question', 'cansend'],
    emits: ['decided'],
    template:
      '<div class="ask" :data-title="suggestion.topictitle">{{ question.text }}</div>',
    setup(_, { expose }) {
      expose({ show: mockShow })
    },
  },
  'v-icon': true,
  'b-card': { template: '<div class="card"><slot /></div>' },
  'b-card-header': { template: '<div class="card-header"><slot /></div>' },
  'b-card-body': { template: '<div class="card-body"><slot /></div>' },
  'b-card-footer': { template: '<div class="card-footer"><slot /></div>' },
  'b-badge': { template: '<span class="badge"><slot /></span>' },
  'b-button': {
    template: '<button class="btn" @click="$emit(\'click\')"><slot /></button>',
    emits: ['click'],
  },
  'b-form-textarea': {
    props: ['modelValue', 'readonly'],
    emits: ['update:modelValue'],
    template:
      '<textarea :value="modelValue" :readonly="readonly" @input="$emit(\'update:modelValue\', $event.target.value)" />',
  },
}

const row = {
  id: 1,
  topicid: 10324,
  postnumber: 28,
  topictitle: 'Chat will not load',
  category: 'Tech & ModTools',
  author: 'Pat',
  authorteam: false,
  excerpt: 'It says <b>error</b>\nsecond line',
  kind: 'Answer',
  suggestion: 'Thanks for telling us. Could you say which phone you use?',
  notes: 'They did not say which device.',
  sources: [{ title: 'Wiki page', url: 'https://wiki.ilovefreegle.org/x' }],
  warnings: [],
  status: 'Pending',
  decidedname: null,
  decided_at: null,
  created_at: '2026-12-09T10:00:00Z',
  url: 'https://discourse.example/t/10324/28',
  replyurl: null,
  unconfirmed: false,
}

function make(over = {}, props = {}) {
  return mount(ModSupportForumReply, {
    props: { suggestion: { ...row, ...over }, cansend: true, ...props },
    global: { stubs },
  })
}

function words(w) {
  return w.text().replace(/\s+/g, ' ').trim()
}

function finished(label) {
  return expect(globalThis.__spinFinish[label])
}

async function press(wrapper, label) {
  await wrapper.find(`.spin[data-label="${label}"]`).trigger('click')
  await flushPromises()
}

describe('ModSupportForumReply', () => {
  beforeEach(() => {
    mockSend.mockReset()
    mockDiscard.mockReset()
    mockDone.mockReset()
    mockShow.mockReset()
  })

  describe('a fault', () => {
    const fault = {
      kind: 'Fault',
      quote: '',
      suggestion: 'Why was the merge refused with a 403?',
    }

    it('is a question for the AI Support Helper, with no way to post it', () => {
      const w = make(fault)
      expect(w.find('[data-testid="forumreply-kind"]').text()).toBe(
        'Fault to look into'
      )
      expect(words(w)).toContain('Question for the AI Support Helper')
      expect(words(w)).toContain('This is never posted.')
      expect(words(w)).not.toContain('Suggested reply')
      expect(words(w)).not.toContain('Will be quoted')
      expect(w.find('.spin[data-label="Send"]').exists()).toBe(false)
      expect(w.find('.spin[data-label="Done"]').exists()).toBe(true)
      expect(w.find('.spin[data-label="Discard"]').exists()).toBe(true)
    })

    it('asks the question on the card itself, as the volunteer has edited it', async () => {
      const w = make(fault)
      expect(w.find('.ask').exists()).toBe(false)
      await w.find('textarea').setValue('Who may merge these two?')
      await w.find('[data-testid="forumreply-ask"]').trigger('click')
      const pop = w.find('.ask')
      expect(pop.attributes('data-title')).toBe('Chat will not load')
      expect(pop.text()).toBe(
        'Who may merge these two?\n\nReported on Discourse by Pat: https://discourse.example/t/10324/28\n\nPlease include a suggested reply to Pat, to post in that topic. It is for them, not for a member.'
      )
      expect(w.findComponent('.ask').props('cansend')).toBe(true)
      // The pop-up opens itself when it is made.
      expect(mockShow).not.toHaveBeenCalled()
      expect(w.emitted('decided')).toBeUndefined()
    })

    it('goes back to the answer, and asks again only when the question has changed', async () => {
      const w = make(fault)
      const button = () => w.find('[data-testid="forumreply-ask"]')
      expect(words(button())).toBe('Ask the AI Support Helper')
      await button().trigger('click')
      expect(words(button())).toBe('Back to the AI Support Helper')
      const before = w.findComponent('.ask').props('question')
      await button().trigger('click')
      expect(mockShow).toHaveBeenCalledTimes(1)
      expect(w.findComponent('.ask').props('question')).toBe(before)

      await w.find('textarea').setValue('And the day before?')
      expect(words(button())).toBe('Ask the AI Support Helper')
      await button().trigger('click')
      expect(mockShow).toHaveBeenCalledTimes(2)
      expect(w.findComponent('.ask').props('question').text).toContain(
        'And the day before?'
      )
    })

    it('is done once the suggested reply has been posted from the pop-up', async () => {
      const w = make(fault)
      await w.find('[data-testid="forumreply-ask"]').trigger('click')
      const what = { sent: true, queued: false, replyurl: 'https://d/p/9' }
      await w.findComponent('.ask').vm.$emit('decided', what)
      expect(w.emitted('decided')).toEqual([[1, what]])
      expect(w.find('[data-testid="forumreply-readonly"]').text()).toContain(
        'Done'
      )
      expect(
        w.find('[data-testid="forumreply-result"] a').attributes('href')
      ).toBe('https://d/p/9')
      expect(w.find('.spin').exists()).toBe(false)
    })

    it('says who got there first when that is found out in the pop-up', async () => {
      const w = make(fault)
      await w.find('[data-testid="forumreply-ask"]').trigger('click')
      const what = { message: 'Already dealt with by Jo' }
      await w.findComponent('.ask').vm.$emit('decided', what)
      expect(words(w)).toContain('Already dealt with by Jo')
      expect(w.emitted('decided')).toEqual([[1, what]])
    })

    it('is marked as done', async () => {
      mockDone.mockResolvedValue({ ret: 0, done: true })
      const w = make(fault)
      await press(w, 'Done')
      expect(mockDone).toHaveBeenCalledWith(1)
      expect(w.emitted('decided')).toEqual([[1, {}]])
      finished('Done').toHaveBeenCalled()
      expect(w.find('[data-testid="forumreply-readonly"]').text()).toContain(
        'Done'
      )
    })

    it('says who got there first, and stops offering buttons', async () => {
      mockDone.mockRejectedValue({
        response: {
          status: 409,
          data: { message: 'Already dealt with by Jo' },
        },
      })
      const w = make(fault)
      await press(w, 'Done')
      expect(words(w)).toContain('Already dealt with by Jo')
      expect(w.find('.spin').exists()).toBe(false)
      expect(w.emitted('decided')).toEqual([
        [1, { message: 'Already dealt with by Jo' }],
      ])
    })
  })

  it('says a thread has gone quiet, and does not offer to send anyway', async () => {
    mockSend.mockResolvedValue({ sent: false, reason: 'quiet' })
    const w = make()
    await press(w, 'Send')
    expect(words(w)).toContain(
      'Nobody has posted in this topic for more than two days'
    )
    expect(w.find('[data-testid="forumreply-force"]').exists()).toBe(false)
  })

  describe('a reply to your own post', () => {
    it('says so and leaves sending to somebody else', () => {
      const w = make({ mine: true })
      expect(w.find('[data-testid="forumreply-mine"]').text()).toContain(
        'This is a reply to your own post.'
      )
      expect(w.find('.spin[data-label="Send"]').exists()).toBe(false)
      expect(w.find('.spin[data-label="Discard"]').exists()).toBe(true)
      expect(w.find('[data-testid="forumreply-copy"]').exists()).toBe(true)
    })

    it('is not said of anybody else’s, of a fault, or once it is finished', () => {
      for (const over of [
        { mine: false },
        { mine: true, kind: 'Fault' },
        { mine: true, status: 'Sent' },
      ]) {
        expect(
          make(over).find('[data-testid="forumreply-mine"]').exists()
        ).toBe(false)
      }
    })
  })

  it('shows the topic, kind, author, excerpt as text, reason and sources', () => {
    const w = make()
    expect(w.find('[data-testid="forumreply-title"]').attributes('href')).toBe(
      row.url
    )
    expect(w.find('[data-testid="forumreply-kind"]').text()).toBe('Answer')
    expect(words(w)).toContain('Pat wrote:')
    // Markup in forum text is shown, never interpreted.
    expect(w.find('[data-testid="forumreply-excerpt"]').text()).toContain(
      '<b>error</b>'
    )
    expect(w.find('[data-testid="forumreply-excerpt"] b').exists()).toBe(false)
    expect(w.find('[data-testid="forumreply-notes"]').text()).toContain(
      'They did not say which device.'
    )
    expect(
      w.find('[data-testid="forumreply-sources"] a').attributes('href')
    ).toBe('https://wiki.ilovefreegle.org/x')
    expect(w.find('[data-testid="forumreply-team"]').exists()).toBe(false)
  })

  it('labels each kind', () => {
    expect(
      make({ kind: 'Question' }).find('[data-testid="forumreply-kind"]').text()
    ).toBe('Question')
    expect(
      make({ kind: 'Escalate' }).find('[data-testid="forumreply-kind"]').text()
    ).toBe('Suggests support mailbox')
  })

  it('flags an author on the support team or Geeks', () => {
    const w = make({ authorteam: true })
    expect(w.find('[data-testid="forumreply-team"]').text()).toBe(
      'On the support team or Geeks'
    )
  })

  it('shows warnings', () => {
    const w = make({ warnings: ['Mentions a member'] })
    expect(w.find('[data-testid="forumreply-warnings"]').text()).toContain(
      'Mentions a member'
    )
  })

  it('hides Send when sending is not set up', () => {
    const w = make({}, { cansend: false })
    expect(w.find('.spin[data-label="Send"]').exists()).toBe(false)
    expect(w.find('.spin[data-label="Discard"]').exists()).toBe(true)
    expect(w.find('[data-testid="forumreply-copy"]').exists()).toBe(true)
  })

  it('sends the edited text and shows Sent with the reply link', async () => {
    mockSend.mockResolvedValue({
      sent: true,
      forumpostid: 5,
      replyurl: 'https://discourse.example/t/10324/29',
    })
    const w = make()
    await w.find('textarea').setValue('My edited reply')
    await press(w, 'Send')

    expect(mockSend).toHaveBeenCalledWith(1, 'My edited reply', false, 0)
    const res = w.find('[data-testid="forumreply-result"]')
    expect(res.text()).toContain('Sent')
    expect(res.find('a').attributes('href')).toBe(
      'https://discourse.example/t/10324/29'
    )
    finished('Send').toHaveBeenCalledWith(true)
    expect(w.emitted('decided')).toEqual([
      [
        1,
        {
          sent: true,
          queued: false,
          replyurl: 'https://discourse.example/t/10324/29',
        },
      ],
    ])
    // No longer editable or sendable.
    expect(w.find('.spin[data-label="Send"]').exists()).toBe(false)
    const foot = w.find('[data-testid="forumreply-readonly"]')
    expect(foot.exists()).toBe(true)
    // The link to the reply is in the notice, so the footer does not show it a second time.
    expect(foot.find('a').exists()).toBe(false)
  })

  it('offers View topic and Send anyway when new posts arrived, and sends with force', async () => {
    mockSend.mockResolvedValueOnce({
      sent: false,
      reason: 'overtaken',
      newposts: 2,
    })
    const w = make()
    await press(w, 'Send')

    const res = w.find('[data-testid="forumreply-result"]')
    expect(res.text()).toContain('2 new posts since this was written.')
    expect(res.text()).toContain('View topic')
    finished('Send').toHaveBeenCalledWith(false)

    // Another post arrived while the volunteer was reading, so the API asks again.
    mockSend.mockResolvedValueOnce({
      sent: false,
      reason: 'overtaken',
      newposts: 3,
    })
    await press(w, 'Send anyway')
    expect(mockSend).toHaveBeenLastCalledWith(1, row.suggestion, true, 2)
    expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
      '3 new posts since this was written.'
    )

    mockSend.mockResolvedValueOnce({ sent: true, replyurl: 'https://x.test/1' })
    await press(w, 'Send anyway')
    expect(mockSend).toHaveBeenLastCalledWith(1, row.suggestion, true, 3)
    expect(w.find('[data-testid="forumreply-force"]').exists()).toBe(false)
  })

  it('says so when the forum holds the reply for approval, and stops offering Send', async () => {
    mockSend.mockResolvedValue({ sent: true, queued: true })
    const w = make()
    await press(w, 'Send')
    const res = w.find('[data-testid="forumreply-result"]')
    expect(words(res)).toBe(
      'Sent. Discourse is holding it for a moderator to approve.'
    )
    expect(res.find('a').exists()).toBe(false)
    expect(w.find('.spin[data-label="Send"]').exists()).toBe(false)
    expect(w.emitted('decided')).toEqual([
      [1, { sent: true, queued: true, replyurl: null }],
    ])
  })

  it('says 1 new post in the singular', async () => {
    mockSend.mockResolvedValue({
      sent: false,
      reason: 'overtaken',
      newposts: 1,
    })
    const w = make()
    await press(w, 'Send')
    expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
      '1 new post since'
    )
  })

  it('offers Send anyway when the check could not be made', async () => {
    mockSend.mockResolvedValue({ sent: false, reason: 'unchecked' })
    const w = make()
    await press(w, 'Send')
    const res = w.find('[data-testid="forumreply-result"]')
    expect(res.text()).toContain('Could not check for new posts.')
    expect(res.find('[data-testid="forumreply-force"]').exists()).toBe(true)
    await press(w, 'Send anyway')
    expect(mockSend).toHaveBeenLastCalledWith(1, row.suggestion, true, 0)
  })

  it.each([
    ['closed', 'The topic is closed.'],
    [
      'unconfirmed',
      'Discourse did not confirm this reply. Look at the topic before trying again.',
    ],
    [
      'not-set-up',
      'Sending from here is not set up. Copy the reply and post it yourself.',
    ],
  ])('shows the text for %s, with no Send anyway', async (reason, expected) => {
    mockSend.mockResolvedValue({ sent: false, reason })
    const w = make()
    await press(w, 'Send')
    const res = w.find('[data-testid="forumreply-result"]')
    expect(words(res)).toContain(expected)
    expect(res.find('[data-testid="forumreply-force"]').exists()).toBe(false)
    finished('Send').toHaveBeenCalledWith(false)
  })

  it.each(['text-refused', 'forum-refused'])(
    'shows the message for %s',
    async (reason) => {
      mockSend.mockResolvedValue({
        sent: false,
        reason,
        message: 'That text is not allowed.',
      })
      const w = make()
      await press(w, 'Send')
      expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
        'That text is not allowed.'
      )
    }
  )

  it('handles a rejected send (409) and still finishes the spinner', async () => {
    mockSend.mockRejectedValue(new Error('409'))
    const w = make()
    await press(w, 'Send')
    expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
      'Could not send this reply'
    )
    finished('Send').toHaveBeenCalledWith(false)
    expect(w.emitted('decided')).toBeUndefined()
  })

  it('discards, becomes read-only and finishes the spinner', async () => {
    mockDiscard.mockResolvedValue({})
    const w = make()
    await press(w, 'Discard')
    expect(mockDiscard).toHaveBeenCalledWith(1)
    finished('Discard').toHaveBeenCalled()
    expect(w.emitted('decided')).toEqual([[1, {}]])
    expect(w.find('[data-testid="forumreply-readonly"]').text()).toContain(
      'Discarded'
    )
  })

  it('shows the API message when a send is refused', async () => {
    mockSend.mockRejectedValue({
      response: {
        status: 409,
        data: { error: 409, message: 'Being sent now by Sam' },
      },
    })
    const w = make()
    await press(w, 'Send')
    expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
      'Being sent now by Sam'
    )
    finished('Send').toHaveBeenCalledWith(false)
    // Someone is sending it right now and the forum may yet refuse, so the card stays as it is.
    expect(w.emitted('decided')).toBeUndefined()
    expect(w.find('.spin[data-label="Send"]').exists()).toBe(true)
    expect(w.find('.spin[data-label="Discard"]').exists()).toBe(true)
  })

  it.each([
    [409, 'This suggestion has just been dealt with'],
    [404, 'Cannot PATCH /forumreply'],
    [409, ''],
  ])(
    'keeps the card open for a %i that does not say the suggestion is finished (%s)',
    async (status, message) => {
      mockSend.mockRejectedValue({ response: { status, data: { message } } })
      mockDiscard.mockRejectedValue({ response: { status, data: { message } } })
      const w = make()
      await press(w, 'Send')
      await press(w, 'Discard')
      expect(w.emitted('decided')).toBeUndefined()
      expect(w.find('.spin[data-label="Send"]').exists()).toBe(true)
      expect(w.find('.spin[data-label="Discard"]').exists()).toBe(true)
    }
  )

  it.each([
    'Already discarded by Sam',
    'This suggestion was replaced by a newer one',
    'Suggestion not found',
  ])('closes the card when the API says "%s"', async (message) => {
    mockDiscard.mockRejectedValue({
      response: {
        status: message.startsWith('Suggestion') ? 404 : 409,
        data: { message },
      },
    })
    const w = make()
    await press(w, 'Discard')
    expect(w.emitted('decided')).toEqual([[1, { message }]])
    expect(w.find('.spin[data-label="Discard"]').exists()).toBe(false)
    expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
      message
    )
  })

  describe.each([409, 404])('when the API answers %i', (code) => {
    const refusal = () => ({
      response: { status: code, data: { message: 'Already sent by Sam' } },
    })

    it('closes the card after a refused send and lowers the count', async () => {
      mockSend.mockRejectedValue(refusal())
      const w = make()
      await press(w, 'Send')
      expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
        'Already sent by Sam'
      )
      expect(w.emitted('decided')).toEqual([
        [1, { message: 'Already sent by Sam' }],
      ])
      expect(w.find('.spin[data-label="Send"]').exists()).toBe(false)
      expect(w.find('.spin[data-label="Discard"]').exists()).toBe(false)
      expect(w.find('.spin[data-label="Send anyway"]').exists()).toBe(false)
      expect(w.find('[data-testid="forumreply-readonly"]').exists()).toBe(true)
      finished('Send').toHaveBeenCalledWith(false)
    })

    it('closes the card after a refused discard and lowers the count', async () => {
      mockDiscard.mockRejectedValue(refusal())
      const w = make()
      await press(w, 'Discard')
      expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
        'Already sent by Sam'
      )
      expect(w.emitted('decided')).toEqual([
        [1, { message: 'Already sent by Sam' }],
      ])
      expect(w.find('.spin[data-label="Send"]').exists()).toBe(false)
      expect(w.find('.spin[data-label="Discard"]').exists()).toBe(false)
      finished('Discard').toHaveBeenCalledWith(false)
    })
  })

  it('keeps the card open for a refusal that is not a 409 or 404', async () => {
    mockSend.mockRejectedValue({ response: { status: 500, data: {} } })
    const w = make()
    await press(w, 'Send')
    expect(w.emitted('decided')).toBeUndefined()
    expect(w.find('.spin[data-label="Send"]').exists()).toBe(true)
  })

  it('falls back to the plain text when the refusal has no message', async () => {
    mockSend.mockRejectedValue({ response: { status: 500, data: {} } })
    const w = make()
    await press(w, 'Send')
    expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
      'Could not send this reply'
    )
  })

  it('does not send a blank text and disables Send', async () => {
    const w = make()
    await w.find('textarea').setValue('   ')
    expect(
      w.find('.spin[data-label="Send"]').attributes('disabled')
    ).toBeDefined()
    // A disabled button cannot be pressed, so call the handler the way the button would.
    const finish = vi.fn()
    w.findComponent('.spin[data-label="Send"]').vm.$emit('handle', finish)
    await flushPromises()
    expect(mockSend).not.toHaveBeenCalled()
    expect(finish).toHaveBeenCalledWith(false)
    expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
      'Write a reply before sending.'
    )
    await w.find('textarea').setValue('Something')
    expect(
      w.find('.spin[data-label="Send"]').attributes('disabled')
    ).toBeUndefined()
  })

  it('disables Send anyway while the text is blank', async () => {
    mockSend.mockResolvedValue({
      sent: false,
      reason: 'overtaken',
      newposts: 1,
    })
    const w = make()
    await press(w, 'Send')
    expect(
      w.find('[data-testid="forumreply-force"]').exists() ||
        w.find('.spin[data-label="Send anyway"]').exists()
    ).toBe(true)
    await w.find('textarea').setValue('')
    expect(
      w.find('.spin[data-label="Send anyway"]').attributes('disabled')
    ).toBeDefined()
    mockSend.mockClear()
    await press(w, 'Send anyway')
    expect(mockSend).not.toHaveBeenCalled()
  })

  it('drops Send anyway and the notice when the card is discarded', async () => {
    mockSend.mockResolvedValue({
      sent: false,
      reason: 'overtaken',
      newposts: 1,
    })
    mockDiscard.mockResolvedValue({})
    const w = make()
    await press(w, 'Send')
    expect(w.find('.spin[data-label="Send anyway"]').exists()).toBe(true)
    await press(w, 'Discard')
    expect(w.find('.spin[data-label="Send anyway"]').exists()).toBe(false)
    expect(w.find('[data-testid="forumreply-result"]').exists()).toBe(false)
  })

  describe('after an unconfirmed send', () => {
    afterEach(() => {
      vi.useRealTimers()
    })

    it('disables Send for a minute', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      mockSend.mockResolvedValue({ sent: false, reason: 'unconfirmed' })
      const w = make()
      await press(w, 'Send')
      expect(
        w.find('.spin[data-label="Send"]').attributes('disabled')
      ).toBeDefined()
      vi.advanceTimersByTime(59000)
      await w.vm.$nextTick()
      expect(
        w.find('.spin[data-label="Send"]').attributes('disabled')
      ).toBeDefined()
      vi.advanceTimersByTime(2000)
      await w.vm.$nextTick()
      expect(
        w.find('.spin[data-label="Send"]').attributes('disabled')
      ).toBeUndefined()
    })
  })

  describe('quote and later posts', () => {
    it('shows what will be quoted', () => {
      const w = make({ quote: 'It says error' })
      expect(w.find('[data-testid="forumreply-quote"]').text()).toBe(
        'Will be quoted: It says error'
      )
      expect(make().find('[data-testid="forumreply-quote"]').exists()).toBe(
        false
      )
    })

    it('shows how many posts came after, in the singular and plural', () => {
      expect(
        make({ postnumber: 28, lastpostnumber: 29 })
          .find('[data-testid="forumreply-later"]')
          .text()
      ).toContain('1 later post when this was written.')
      expect(
        make({ postnumber: 28, lastpostnumber: 34 })
          .find('[data-testid="forumreply-later"]')
          .text()
      ).toContain('6 later posts when this was written.')
    })

    it('shows nothing when there are no later posts', () => {
      expect(
        make({ postnumber: 28, lastpostnumber: 28 })
          .find('[data-testid="forumreply-later"]')
          .exists()
      ).toBe(false)
      expect(make().find('[data-testid="forumreply-later"]').exists()).toBe(
        false
      )
    })
  })

  it('handles a rejected discard and still finishes the spinner', async () => {
    mockDiscard.mockRejectedValue(new Error('409'))
    const w = make()
    await press(w, 'Discard')
    expect(w.find('[data-testid="forumreply-result"]').text()).toContain(
      'Could not discard'
    )
    finished('Discard').toHaveBeenCalledWith(false)
  })

  describe('copy', () => {
    afterEach(() => {
      vi.useRealTimers()
    })

    it('copies the edited text and shows Copied briefly', async () => {
      vi.useFakeTimers()
      const writeText = vi.fn().mockResolvedValue()
      Object.defineProperty(navigator, 'clipboard', {
        value: { writeText },
        configurable: true,
      })
      const w = make()
      await w.find('textarea').setValue('Edited')
      await w.find('[data-testid="forumreply-copy"]').trigger('click')
      await flushPromises()
      expect(writeText).toHaveBeenCalledWith('Edited')
      expect(w.find('[data-testid="forumreply-copy"]').text()).toContain(
        'Copied'
      )
      vi.advanceTimersByTime(2500)
      await w.vm.$nextTick()
      expect(w.find('[data-testid="forumreply-copy"]').text()).not.toContain(
        'Copied'
      )
    })

    it('does not throw when the clipboard is blocked', async () => {
      Object.defineProperty(navigator, 'clipboard', {
        value: { writeText: vi.fn().mockRejectedValue(new Error('no')) },
        configurable: true,
      })
      const w = make()
      await w.find('[data-testid="forumreply-copy"]').trigger('click')
      await flushPromises()
      expect(w.find('[data-testid="forumreply-copy"]').text()).not.toContain(
        'Copied'
      )
    })
  })

  describe('rows that are not pending', () => {
    it('is read-only and shows status, who decided, when, and the reply link', () => {
      const w = make({
        status: 'Sent',
        decidedname: 'Sam',
        decided_at: '2026-12-09T11:00:00Z',
        replyurl: 'https://discourse.example/t/10324/29',
      })
      expect(w.find('textarea').attributes('readonly')).toBeDefined()
      expect(w.find('.spin').exists()).toBe(false)
      const foot = w.find('[data-testid="forumreply-readonly"]')
      expect(foot.text()).toContain('Sent')
      expect(foot.text()).toContain('by Sam')
      expect(foot.find('a').attributes('href')).toBe(
        'https://discourse.example/t/10324/29'
      )
    })

    it('shows the reason a suggestion was replaced', () => {
      const w = make({
        status: 'Superseded',
        statusreason: 'Replaced by a newer suggestion',
      })
      expect(w.find('[data-testid="forumreply-readonly"]').text()).toContain(
        'Replaced by a newer suggestion'
      )
    })

    it('treats an unconfirmed Sending row as still open, with a warning', () => {
      const w = make({ status: 'Sending', unconfirmed: true })
      expect(w.find('.spin[data-label="Send"]').exists()).toBe(true)
      expect(
        w.find('[data-testid="forumreply-unconfirmed-row"]').exists()
      ).toBe(true)
    })

    it('treats a recent Sending row as not open', () => {
      const w = make({ status: 'Sending', unconfirmed: false })
      expect(w.find('.spin').exists()).toBe(false)
    })
  })
})
