import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import HelperEscalated from '~/modtools/pages/helper-escalated.vue'

vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({ auth: { jwt: 'j' }, user: { id: 5 } }),
}))

describe('helper-escalated page', () => {
  beforeEach(() => {
    global.fetch = vi.fn().mockResolvedValue({
      ok: true,
      json: () =>
        Promise.resolve([
          {
            id: 1,
            msgid: 9,
            userid: 7,
            subject: 'OFFER: Desks',
            escalation_reason: 'Needs photos',
          },
        ]),
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  async function render() {
    const w = mount(HelperEscalated, {
      global: {
        stubs: {
          'b-container': { template: '<div><slot /></div>' },
          'b-card': { template: '<div><slot /></div>' },
          'b-card-body': { template: '<div><slot /></div>' },
          'b-button': {
            template:
              '<button class="btn" @click="$emit(\'click\')"><slot /></button>',
            emits: ['click'],
          },
          'nuxt-link': { props: ['to'], template: '<a><slot /></a>' },
          ModHelperFlowModal: {
            template: '<div class="flow" @click="$emit(\'hidden\')" />',
            emits: ['hidden'],
          },
        },
      },
    })
    await flushPromises()
    return w
  }

  it('lists the conversations that need somebody', async () => {
    const w = await render()
    expect(w.findAll('[data-testid="escalated-row"]')).toHaveLength(1)
    expect(w.text()).toContain('Needs photos')
  })

  it('opens the helper flow as a pop-up, and closes it again', async () => {
    const w = await render()
    expect(w.find('.flow').exists()).toBe(false)
    await w.find('[data-testid="helper-flow-open"]').trigger('click')
    expect(w.find('.flow').exists()).toBe(true)
    await w.find('.flow').trigger('click')
    expect(w.find('.flow').exists()).toBe(false)
  })
})
