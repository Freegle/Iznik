import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ProfilePostList from '~/components/ProfilePostList.vue'

const mockById = vi.fn()
const mockFetchMultiple = vi.fn()

vi.mock('~/stores/message', () => ({
  useMessageStore: () => ({
    byId: mockById,
    fetchMultiple: mockFetchMultiple,
  }),
}))

function mountList(posts) {
  return mount(ProfilePostList, {
    props: { posts },
    global: {
      stubs: {
        NuxtLink: {
          template: '<a :href="to"><slot /></a>',
          props: ['to'],
        },
      },
    },
  })
}

const many = Array.from({ length: 25 }, (_, i) => ({
  id: i + 1,
  type: 'Offer',
  date: '2026-12-01T10:00:00Z',
}))

describe('ProfilePostList', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockById.mockReturnValue(null)
    mockFetchMultiple.mockResolvedValue()
  })

  it('links to each post, with its subject once that has loaded', () => {
    mockById.mockImplementation((id) =>
      id === 1 ? { subject: 'OFFER: Lamp (BA1)' } : null
    )
    const wrapper = mountList([
      { id: 1, type: 'Offer', date: '2026-12-01T10:00:00Z' },
      { id: 2, type: 'Wanted', date: '2026-12-01T10:00:00Z', successful: true },
    ])
    const rows = wrapper.findAll('.post-row')

    expect(rows[0].attributes('href')).toBe('/message/1?noguard=true')
    expect(rows[0].text()).toContain('OFFER: Lamp (BA1)')
    expect(rows[0].text()).toContain('Open')
    expect(rows[1].attributes('href')).toBe(
      '/message/2?noguard=true&showtaken=1'
    )
    expect(rows[1].text()).toContain('A WANTED')
    expect(rows[1].text()).toContain('Received')
    expect(wrapper.find('.show-more').exists()).toBe(false)
  })

  it('still links to the posts when their subjects do not load', async () => {
    const unhandled = vi.fn()
    process.on('unhandledRejection', unhandled)
    mockFetchMultiple.mockRejectedValue(new Error('offline'))

    const wrapper = mountList(many.slice(0, 1))
    await flushPromises()
    process.off('unhandledRejection', unhandled)

    expect(unhandled).not.toHaveBeenCalled()
    expect(wrapper.find('.post-row').text()).toContain('An OFFER')
  })

  it('shows twenty, and the rest when asked', async () => {
    const wrapper = mountList(many)
    expect(wrapper.findAll('.post-row')).toHaveLength(20)
    expect(mockFetchMultiple.mock.calls[0][0]).toHaveLength(20)

    await wrapper.find('.show-more').trigger('click')

    expect(wrapper.findAll('.post-row')).toHaveLength(25)
    expect(mockFetchMultiple.mock.calls[1][0]).toHaveLength(25)
    expect(wrapper.find('.show-more').exists()).toBe(false)
  })
})
