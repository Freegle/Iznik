import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent, Suspense, h, reactive } from 'vue'

const mockRoute = reactive({
  params: {},
  query: { id: '99', uid: 'abc' },
  path: '/merge',
  name: 'merge',
  fullPath: '/merge',
})

vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  return {
    ...actual,
    useRoute: () => mockRoute,
  }
})
globalThis.__testUseRoute = () => mockRoute

const mockFetch = vi.fn()
const mockReject = vi.fn()
const mockAccept = vi.fn().mockResolvedValue({})

vi.mock('~/api', () => ({
  default: () => ({
    merge: {
      fetch: mockFetch,
      reject: mockReject,
      accept: mockAccept,
    },
  }),
}))

const twoAccountsMerge = {
  id: 99,
  uid: 'abc',
  you: 1,
  agreed: null,
  mergeon: null,
  agreedby: null,
  accepted: null,
  rejected: null,
  user1: {
    id: 1,
    name: 'Alice A',
    email: 'a***e@example.com',
    logins: [{ type: 'Native' }],
  },
  user2: {
    id: 2,
    name: 'Alice B',
    email: 'a****b@example.com',
    logins: [{ type: 'Google' }, { type: 'Google' }],
  },
}

async function mountMergePage() {
  const MergePage = (await import('~/pages/merge.vue')).default
  const Wrapper = defineComponent({
    setup() {
      return () => h(Suspense, null, { default: () => h(MergePage) })
    },
  })
  return mount(Wrapper, {
    global: {
      stubs: {
        NoticeMessage: { template: '<div class="notice"><slot /></div>' },
        SupportLink: { template: '<span>support</span>' },
        // The page loads ExternalLink lazily. Left real, that import can still be in
        // flight when the test ends, and its rejection then surfaces as an unhandled
        // "async component loader" error that fails the whole run (seen on CI), so stub
        // it as the other page specs do.
        ExternalLink: { template: '<a><slot /></a>', props: ['href'] },
        // The shared global b-form-select stub reads the native <select>'s
        // string value, losing the numeric type of the bound user ids. This
        // page's ids are always numeric, so override with a stub that
        // preserves that, matching how bootstrap-vue-next's real component
        // behaves via Vue's typed v-model binding.
        'b-form-select': {
          template:
            '<select :value="modelValue" @change="$emit(\'update:modelValue\', Number($event.target.value))"><slot /></select>',
          props: ['modelValue'],
          emits: ['update:modelValue'],
        },
        SpinButton: {
          template: '<button class="spin-button" @click="onClick" />',
          emits: ['handle'],
          methods: {
            onClick() {
              this.$emit('handle', () => {})
            },
          },
        },
      },
    },
  })
}

describe('pages/merge.vue', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockFetch.mockResolvedValue(JSON.parse(JSON.stringify(twoAccountsMerge)))
  })

  it('fetches the merge and shows both accounts with de-duplicated login types', async () => {
    const wrapper = await mountMergePage()
    await flushPromises()

    expect(mockFetch).toHaveBeenCalledWith({ id: '99', uid: 'abc' })
    expect(wrapper.text()).toContain('Alice A')
    expect(wrapper.text()).toContain('Alice B')
    // user2 has TWO Google logins - logins() must de-dupe via [...new Set(...)]
    expect(wrapper.text()).toContain('Google')
    expect(wrapper.text()).not.toMatch(/Google.*Google/)
  })

  it('shows the invalid-request message when the merge cannot be found', async () => {
    mockFetch.mockResolvedValue(null)

    const wrapper = await mountMergePage()
    await flushPromises()

    expect(wrapper.text()).toContain("That request isn't valid")
  })

  it('rejects the merge and calls the API with both user ids', async () => {
    const wrapper = await mountMergePage()
    await flushPromises()

    const buttons = wrapper.findAll('button')
    const rejectButton = buttons.find((b) => b.text() === 'No thanks')
    await rejectButton.trigger('click')
    await flushPromises()

    expect(mockReject).toHaveBeenCalledWith({
      id: '99',
      uid: 'abc',
      user1: 1,
      user2: 2,
    })
    expect(wrapper.text()).toContain("we'll keep them separate")
  })

  it('combines the accounts, keeping the non-preferred user2 id', async () => {
    const wrapper = await mountMergePage()
    await flushPromises()

    const buttons = wrapper.findAll('button')
    await buttons.find((b) => b.text() === 'Yes please').trigger('click')

    const select = wrapper.find('select')
    await select.setValue('1')

    await wrapper.find('.spin-button').trigger('click')
    await flushPromises()

    expect(mockAccept).toHaveBeenCalledWith({
      id: '99',
      uid: 'abc',
      user1: 1,
      user2: 2,
    })
    expect(wrapper.text()).toContain("We've merged your accounts")
  })

  it('says so, and does not claim success, when the answer is refused', async () => {
    mockReject.mockRejectedValueOnce(new Error('refused'))
    const wrapper = await mountMergePage()
    await flushPromises()

    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'No thanks')
      .trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain("that didn't work")
    expect(wrapper.text()).not.toContain("we'll keep them separate")
  })

  it('says so, and does not claim the merge happened, when combining is refused', async () => {
    mockAccept.mockRejectedValueOnce(new Error('refused'))
    const wrapper = await mountMergePage()
    await flushPromises()

    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Yes please')
      .trigger('click')
    await wrapper.find('select').setValue('1')
    await wrapper.find('.spin-button').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain("that didn't work")
    expect(wrapper.text()).not.toContain("We've merged your accounts")
  })

  function refusal(status, message) {
    const e = new Error('API Error')
    e.response = { status, data: { message } }
    return e
  }

  async function pressCombine(wrapper) {
    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Yes please')
      .trigger('click')
    await wrapper.find('select').setValue('1')
    await wrapper.find('.spin-button').trigger('click')
    await flushPromises()
  }

  it('says why when combining is refused, instead of asking them to try again', async () => {
    mockAccept.mockRejectedValueOnce(
      refusal(400, 'One of these accounts has asked not to be merged.')
    )
    const wrapper = await mountMergePage()
    await flushPromises()
    await pressCombine(wrapper)

    expect(wrapper.text()).toContain(
      'One of these accounts has asked not to be merged.'
    )
    expect(wrapper.text()).not.toContain('Please try again')
  })

  it('says the accounts are already combined when the offer was accepted before', async () => {
    mockAccept.mockRejectedValueOnce(
      refusal(409, 'This merge has already been accepted')
    )
    const wrapper = await mountMergePage()
    await flushPromises()
    await pressCombine(wrapper)

    expect(wrapper.text()).toContain('already combined')
    expect(wrapper.text()).not.toContain("that didn't work")
  })

  it('says the accounts are already combined when No thanks comes after they were', async () => {
    mockReject.mockRejectedValueOnce(
      refusal(409, 'This merge has already been accepted')
    )
    const wrapper = await mountMergePage()
    await flushPromises()

    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'No thanks')
      .trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('already combined')
    expect(wrapper.text()).not.toContain("that didn't work")
  })

  it('does not show the server wording when it is meant for developers', async () => {
    mockAccept.mockRejectedValueOnce(refusal(400, 'Missing parameters'))
    const wrapper = await mountMergePage()
    await flushPromises()
    await pressCombine(wrapper)

    expect(wrapper.text()).not.toContain('Missing parameters')
    expect(wrapper.text()).toContain("that didn't work")
  })

  function withOffer(fields) {
    mockFetch.mockResolvedValue({
      ...JSON.parse(JSON.stringify(twoAccountsMerge)),
      ...fields,
    })
  }

  const AGREED = '2026-12-30T10:00:00Z'
  const MERGEON = '2027-01-06T10:00:00Z'

  it('warns, before a yes, that whoever uses either account can use the combined one', async () => {
    const wrapper = await mountMergePage()
    await flushPromises()

    expect(wrapper.text()).toContain('only say yes if both accounts are yours')
    expect(wrapper.text()).toContain('Yes please')
  })

  it('after a first yes, says that we check with the other account, and when it will happen', async () => {
    mockAccept.mockResolvedValueOnce({
      ret: 0,
      status: 'Success',
      waiting: true,
      mergeon: MERGEON,
    })
    const wrapper = await mountMergePage()
    await flushPromises()
    await pressCombine(wrapper)

    expect(wrapper.text()).toContain('check with your other account')
    expect(wrapper.text()).toContain('a****b@example.com')
    expect(wrapper.text()).toContain('Wednesday 6 January')
    expect(wrapper.text()).not.toContain("We've merged your accounts")
    expect(wrapper.text()).toContain('No, keep them separate')
  })

  it('says beforehand what happens if the other account cannot be emailed', async () => {
    withOffer({ agreed: AGREED, mergeon: MERGEON, agreedby: 'you' })
    const wrapper = await mountMergePage()
    await flushPromises()

    expect(wrapper.text()).toContain(
      "If we can't email that account, one of our volunteers will decide."
    )
  })

  describe('when a volunteer will decide, because the other account cannot be emailed', () => {
    it.each(['you', 'other', 'unknown'])(
      'gives no day, and a way to say no (%s)',
      async (agreedby) => {
        withOffer({
          agreed: AGREED,
          mergeon: null,
          referred: true,
          agreedby,
          you: agreedby === 'unknown' ? 0 : 1,
        })
        const wrapper = await mountMergePage()
        await flushPromises()

        expect(wrapper.text()).toContain('one of our volunteers will decide')
        expect(wrapper.text()).not.toContain('in a week')
        expect(wrapper.text()).not.toContain('Invalid Date')
        expect(wrapper.text()).not.toContain('you need do nothing')
        // We may be able to email one of them, but we did not.
        expect(wrapper.text()).not.toContain("can't email both")
        expect(wrapper.text()).toContain('No, keep them separate')
        expect(wrapper.text().includes('Combine them now')).toBe(
          agreedby === 'other'
        )
      }
    )

    it('says so at once when the answer to a yes says it', async () => {
      mockAccept.mockResolvedValueOnce({
        ret: 0,
        waiting: true,
        mergeon: null,
        referred: true,
      })
      const wrapper = await mountMergePage()
      await flushPromises()
      await pressCombine(wrapper)

      expect(wrapper.text()).toContain('You have said yes')
      expect(wrapper.text()).toContain('one of our volunteers will decide')
      expect(wrapper.text()).not.toContain('in a week')
    })
  })

  it('treats an answer with no waiting field as merged, as the older server sends', async () => {
    mockAccept.mockResolvedValueOnce({ ret: 0, status: 'Success' })
    const wrapper = await mountMergePage()
    await flushPromises()
    await pressCombine(wrapper)

    expect(wrapper.text()).toContain("We've merged your accounts")
    expect(wrapper.text()).not.toContain('check with your other account')
  })

  it('shows, on a return visit after saying yes, the date and a way to say no', async () => {
    withOffer({ agreed: AGREED, mergeon: MERGEON, agreedby: 'you' })
    const wrapper = await mountMergePage()
    await flushPromises()

    expect(wrapper.text()).toContain('You have said yes')
    expect(wrapper.text()).toContain('Wednesday 6 January')
    expect(wrapper.text()).not.toContain('Yes please')

    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'No, keep them separate')
      .trigger('click')
    await flushPromises()

    expect(mockReject).toHaveBeenCalled()
    expect(wrapper.text()).toContain("we'll keep them separate")
  })

  it('when the other account said yes, names it and offers to combine them now', async () => {
    withOffer({ agreed: AGREED, mergeon: MERGEON, agreedby: 'other' })
    const wrapper = await mountMergePage()
    await flushPromises()

    expect(wrapper.text()).toContain(
      'Somebody using Alice B (a****b@example.com) has asked us'
    )
    expect(wrapper.text()).toContain('Wednesday 6 January')
    expect(wrapper.text()).toContain('No, keep them separate')

    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Combine them now')
      .trigger('click')
    await wrapper.find('select').setValue('2')
    await wrapper.find('.spin-button').trigger('click')
    await flushPromises()

    expect(mockAccept).toHaveBeenCalledWith({
      id: '99',
      uid: 'abc',
      user1: 2,
      user2: 1,
    })
    expect(wrapper.text()).toContain("We've merged your accounts")
  })

  it('when we do not know which account said yes, does not claim to', async () => {
    withOffer({ you: 0, agreed: AGREED, mergeon: MERGEON, agreedby: 'unknown' })
    const wrapper = await mountMergePage()
    await flushPromises()

    expect(wrapper.text()).toContain('One of these accounts has said yes')
    expect(wrapper.text()).toContain('Wednesday 6 January')
    expect(wrapper.text()).toContain('No, keep them separate')
    expect(wrapper.text()).not.toContain('Somebody using')
  })

  it('shows an offer that was turned down, with nothing to press', async () => {
    withOffer({ rejected: AGREED })
    const wrapper = await mountMergePage()
    await flushPromises()

    expect(wrapper.text()).toContain('stay separate')
    expect(wrapper.text()).not.toContain('Yes please')
    expect(wrapper.text()).not.toContain('Combine them now')
  })

  it('shows an offer that has already been combined, with nothing to press', async () => {
    withOffer({ agreed: AGREED, accepted: AGREED, agreedby: 'other' })
    const wrapper = await mountMergePage()
    await flushPromises()

    expect(wrapper.text()).toContain('already combined')
    expect(wrapper.text()).not.toContain('Yes please')
    expect(wrapper.text()).not.toContain('Combine them now')
  })

  it('says the offer is closed when the API marks it closed, whatever the wording', async () => {
    const e = refusal(400, 'Any wording at all')
    e.response.data.closed = true
    mockAccept.mockRejectedValueOnce(e)
    const wrapper = await mountMergePage()
    await flushPromises()
    await pressCombine(wrapper)

    expect(wrapper.text()).toContain('stay separate')
    expect(wrapper.text()).not.toContain('Somebody has said no')
    expect(wrapper.text()).not.toContain('Any wording at all')
    expect(wrapper.text()).not.toContain('already combined')
    expect(wrapper.text()).not.toContain("We've merged your accounts")
  })

  it('can go back from choosing an address, to say no instead', async () => {
    withOffer({ agreed: AGREED, mergeon: MERGEON, agreedby: 'other' })
    const wrapper = await mountMergePage()
    await flushPromises()
    const button = (text) =>
      wrapper.findAll('button').find((b) => b.text() === text)

    await button('Combine them now').trigger('click')
    expect(button('No, keep them separate')).toBeUndefined()

    await button('Go back').trigger('click')
    await button('No, keep them separate').trigger('click')
    await flushPromises()

    expect(mockReject).toHaveBeenCalled()
    expect(mockAccept).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain("we'll keep them separate")
  })

  it('cannot go back once the accounts are being combined', async () => {
    let answer
    mockAccept.mockReturnValueOnce(
      new Promise((resolve) => {
        answer = resolve
      })
    )
    const wrapper = await mountMergePage()
    await flushPromises()
    await pressCombine(wrapper)

    expect(wrapper.text()).not.toContain('Go back')

    answer({ ret: 0 })
    await flushPromises()
    expect(wrapper.text()).toContain("We've merged your accounts")
  })

  it('says so when the request fails with no answer at all', async () => {
    mockAccept.mockRejectedValueOnce(new Error('Network Error'))
    const wrapper = await mountMergePage()
    await flushPromises()
    await pressCombine(wrapper)

    expect(wrapper.text()).toContain("that didn't work")
    expect(wrapper.text()).not.toContain('check with your other account')
  })
})
