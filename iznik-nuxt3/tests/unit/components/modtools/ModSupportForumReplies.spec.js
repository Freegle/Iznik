import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ModSupportForumReplies from '~/modtools/components/ModSupportForumReplies.vue'

const mockFetch = vi.fn()

vi.mock('~/api', () => ({
  default: () => ({ forumreply: { fetch: mockFetch } }),
}))

const NoticeMessage = {
  props: ['variant'],
  template: '<div class="notice" :data-variant="variant"><slot /></div>',
}

const stubs = {
  NoticeMessage,
  ModSupportForumReply: {
    props: ['suggestion', 'cansend'],
    emits: ['decided'],
    template:
      '<div class="reply" :data-cansend="cansend">{{ suggestion.topictitle }}</div>',
  },
  ExternalLink: {
    props: ['href'],
    template: '<a class="ext" :href="href"><slot /></a>',
  },
  'b-spinner': true,
  'b-button': {
    template: '<button class="btn" @click="$emit(\'click\')"><slot /></button>',
    emits: ['click'],
  },
  'b-form-radio-group': {
    props: ['modelValue', 'options'],
    emits: ['update:modelValue'],
    template:
      '<div class="filter"><button v-for="o in options" :key="o.value" :data-value="o.value" @click="$emit(\'update:modelValue\', o.value)">{{ o.text }}</button></div>',
  },
}

function suggestion(id) {
  return { id, topictitle: 'Topic ' + id }
}

function words(w) {
  return w.text().replace(/\s+/g, ' ').trim()
}

const NOW = new Date('2026-12-09T12:00:00Z')

async function render(response) {
  mockFetch.mockResolvedValue({
    suggestions: [],
    pending: 0,
    cansend: true,
    forum: 'https://discourse.example',
    helper: { lastlap: '2026-12-09T11:57:00Z' },
    ...response,
  })
  const w = mount(ModSupportForumReplies, { global: { stubs } })
  await flushPromises()
  return w
}

// The card at this place in the list says that it is finished with, and what became of it.
async function decide(w, n, what = {}) {
  const card = w.findAllComponents('.reply')[n]
  card.vm.$emit('decided', card.props('suggestion').id, what)
  await flushPromises()
}

const outcome = (w) => w.find('[data-testid="forumreplies-outcome"]')

describe('ModSupportForumReplies', () => {
  beforeEach(() => {
    mockFetch.mockReset()
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(NOW)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('explains what it is', async () => {
    const w = await render()
    expect(words(w)).toContain(
      'The Discourse helper reads new posts on Discourse. It suggests replies, and points out faults that somebody should look into. Nothing is posted until you send it. Suggestions are kept for a month.'
    )
  })

  it('takes a discarded card off the waiting list at once', async () => {
    const w = await render({
      suggestions: [suggestion(2), suggestion(1)],
      pending: 2,
    })
    await decide(w, 0)
    expect(w.findAll('.reply').map((r) => r.text())).toEqual(['Topic 1'])
    expect(w.emitted('count').at(-1)).toEqual([1])
    await decide(w, 0)
    expect(words(w)).toContain('Nothing is waiting.')
    expect(outcome(w).exists()).toBe(false)
  })

  it('takes a sent card off the waiting list, and says so with a link to the reply', async () => {
    const w = await render({
      suggestions: [suggestion(2), suggestion(1)],
      pending: 2,
    })
    await decide(w, 1, { sent: true, replyurl: 'https://x.test/p/9' })
    expect(w.findAll('.reply').map((r) => r.text())).toEqual(['Topic 2'])
    expect(w.emitted('count').at(-1)).toEqual([1])
    expect(words(outcome(w))).toBe('Topic 1: reply sent. See the reply')
    expect(outcome(w).find('a').attributes('href')).toBe('https://x.test/p/9')
    // It is about the last card dealt with, and goes when there is nothing to say about the next.
    await decide(w, 0)
    expect(outcome(w).exists()).toBe(false)
  })

  it('says when Discourse is holding a sent reply for a moderator', async () => {
    const w = await render({ suggestions: [suggestion(1)], pending: 1 })
    await decide(w, 0, { sent: true, queued: true, replyurl: null })
    expect(words(outcome(w))).toBe(
      'Topic 1: reply sent. Discourse is holding it for a moderator to approve.'
    )
    expect(outcome(w).find('a').exists()).toBe(false)
  })

  it('takes away a card somebody else has dealt with, and says who', async () => {
    const w = await render({ suggestions: [suggestion(1)], pending: 1 })
    await decide(w, 0, { message: 'Already sent by Sam' })
    expect(w.findAll('.reply')).toHaveLength(0)
    expect(words(outcome(w))).toBe('Topic 1: Already sent by Sam')
    expect(outcome(w).attributes('data-variant')).toBe('warning')
    await w.find('[data-value="All"]').trigger('click')
    expect(outcome(w).exists()).toBe(false)
  })

  it('keeps a finished card in the Last month view, which shows what became of it', async () => {
    const w = await render({ suggestions: [suggestion(1)], pending: 1 })
    await w.find('[data-value="All"]').trigger('click')
    await flushPromises()
    await decide(w, 0, { sent: true, replyurl: 'https://x.test/p/9' })
    expect(w.findAll('.reply')).toHaveLength(1)
    expect(outcome(w).exists()).toBe(false)
  })

  it('fetches the next page when the last card on this one has gone', async () => {
    const full = Array.from({ length: 50 }, (_, i) => suggestion(100 - i))
    const w = await render({ suggestions: full, pending: 51 })
    mockFetch.mockResolvedValue({ suggestions: [suggestion(7)], pending: 1 })
    for (let i = 0; i < 50; i++) await decide(w, 0)
    expect(w.findAll('.reply').map((r) => r.text())).toEqual(['Topic 7'])
  })

  it('asks for the waiting ones first', async () => {
    await render()
    expect(mockFetch).toHaveBeenCalledWith({ status: 'Pending', limit: 50 })
  })

  it('shows the empty state', async () => {
    const w = await render()
    expect(w.find('[data-testid="forumreplies-empty"]').text()).toBe(
      'Nothing is waiting.'
    )
  })

  it('shows a card per suggestion and passes cansend down', async () => {
    const w = await render({
      suggestions: [suggestion(2), suggestion(1)],
      pending: 2,
    })
    const cards = w.findAll('.reply')
    expect(cards).toHaveLength(2)
    expect(cards[0].attributes('data-cansend')).toBe('true')
  })

  it('says when the helper last looked', async () => {
    const w = await render()
    expect(w.find('[data-testid="forumreplies-lastlap"]').text()).toMatch(
      /^It last looked at the forum 3 minutes ago\.$/
    )
    expect(w.find('[data-testid="forumreplies-stale"]').exists()).toBe(false)
  })

  it('warns when the helper has not run for over 30 minutes', async () => {
    const w = await render({ helper: { lastlap: '2026-12-09T10:00:00Z' } })
    const warn = w.find('[data-testid="forumreplies-stale"]')
    expect(warn.attributes('data-variant')).toBe('warning')
    expect(warn.text()).toContain('The Discourse helper has not run since')
  })

  it("goes by when the API heard from the helper, not by the helper's own clock", async () => {
    // The helper\'s clock is an hour slow here; the API stamped the record three minutes ago.
    const w = await render({
      helper: {
        lastlap: '2026-12-09T10:57:00Z',
        received: '2026-12-09T11:57:00Z',
      },
    })
    expect(w.find('[data-testid="forumreplies-stale"]').exists()).toBe(false)
    expect(w.find('[data-testid="forumreplies-lastlap"]').text()).toMatch(
      /^It last looked at the forum 3 minutes ago\.$/
    )
  })

  it('warns when there is no heartbeat at all', async () => {
    const w = await render({ helper: null })
    expect(w.find('[data-testid="forumreplies-stale"]').exists()).toBe(true)
  })

  it('emits the waiting count', async () => {
    const w = await render({ pending: 3, suggestions: [suggestion(1)] })
    expect(w.emitted('count')).toEqual([[3]])
  })

  it('lowers the count when a card is sent or discarded', async () => {
    const w = await render({
      pending: 2,
      suggestions: [suggestion(2), suggestion(1)],
    })
    await decide(w, 0, { sent: true })
    expect(w.emitted('count')).toEqual([[2], [1]])
  })

  it('shows a quiet notice, and throws nothing, when the API fails', async () => {
    mockFetch.mockRejectedValue(new Error('404'))
    const w = mount(ModSupportForumReplies, { global: { stubs } })
    await flushPromises()
    expect(w.find('[data-testid="forumreplies-error"]').text()).toBe(
      'Discourse suggestions are not available at the moment.'
    )
    expect(w.find('[data-testid="forumreplies-empty"]').exists()).toBe(false)
    expect(w.find('[data-testid="forumreplies-stale"]').exists()).toBe(false)
    expect(w.find('[data-testid="forumreplies-lastlap"]').exists()).toBe(false)
  })

  it('shows the spinner, not the error, while a filter switch is fetching after a failure', async () => {
    mockFetch.mockRejectedValueOnce(new Error('500'))
    const w = mount(ModSupportForumReplies, { global: { stubs } })
    await flushPromises()
    expect(w.find('[data-testid="forumreplies-error"]').exists()).toBe(true)
    let release
    mockFetch.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          release = () =>
            resolve({ suggestions: [suggestion(1)], pending: 1, cansend: true })
        })
    )
    await w.find('.filter [data-value="All"]').trigger('click')
    await flushPromises()
    expect(w.find('[data-testid="forumreplies-error"]').exists()).toBe(false)
    expect(w.find('b-spinner-stub').exists()).toBe(true)
    release()
    await flushPromises()
    expect(w.findAll('.reply')).toHaveLength(1)
    expect(w.find('[data-testid="forumreplies-error"]').exists()).toBe(false)
  })

  it('drops a slow response for a filter that has been switched away from', async () => {
    let releaseSlow
    mockFetch.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          releaseSlow = () =>
            resolve({ suggestions: [suggestion(7)], pending: 1, cansend: true })
        })
    )
    const w = mount(ModSupportForumReplies, { global: { stubs } })
    await flushPromises()
    mockFetch.mockResolvedValueOnce({
      suggestions: [suggestion(1), suggestion(2)],
      pending: 0,
      cansend: true,
    })
    await w.find('.filter [data-value="All"]').trigger('click')
    await flushPromises()
    releaseSlow()
    await flushPromises()
    const titles = w.findAll('.reply').map((r) => r.text())
    expect(titles).toEqual(['Topic 1', 'Topic 2'])
  })

  it('switches to the last month and starts again', async () => {
    const w = await render({ suggestions: [suggestion(1)] })
    mockFetch.mockClear()
    await w.find('.filter [data-value="All"]').trigger('click')
    await flushPromises()
    expect(mockFetch).toHaveBeenCalledWith({ status: 'All', limit: 50 })
    expect(w.findAll('.reply')).toHaveLength(1)
  })

  it('has no Load more for a short page', async () => {
    const w = await render({ suggestions: [suggestion(1)] })
    expect(w.find('[data-testid="forumreplies-more"]').exists()).toBe(false)
  })

  it('loads more from the last id when a page is full', async () => {
    const full = Array.from({ length: 50 }, (_, i) => suggestion(100 - i))
    const w = await render({ suggestions: full })
    mockFetch.mockClear()
    mockFetch.mockResolvedValue({ suggestions: [suggestion(40)], pending: 0 })
    await w.find('[data-testid="forumreplies-more"]').trigger('click')
    await flushPromises()
    expect(mockFetch).toHaveBeenCalledWith({
      status: 'Pending',
      limit: 50,
      before: 51,
    })
    expect(w.findAll('.reply')).toHaveLength(51)
    expect(w.find('[data-testid="forumreplies-more"]').exists()).toBe(false)
  })
})
