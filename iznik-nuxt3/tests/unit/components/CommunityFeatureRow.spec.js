import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import CommunityFeatureRow from '~/components/CommunityFeatureRow.vue'

function mountRow(props = {}) {
  return mount(CommunityFeatureRow, {
    props: { title: 'Repair Cafe', icon: 'calendar-alt', ...props },
    global: {
      stubs: {
        OurUploadedImage: {
          props: ['src'],
          emits: ['error'],
          template: '<img class="uploaded" :data-src="src" />',
        },
        'v-icon': {
          props: ['icon'],
          template: '<i class="v-icon" :data-icon="icon" />',
        },
      },
    },
  })
}

describe('CommunityFeatureRow', () => {
  it('leaves out when and where if it has neither', () => {
    const wrapper = mountRow()
    expect(wrapper.findAll('.feature-row__meta').length).toBe(0)
  })

  it('shows a replacement picture after the first one failed to load', async () => {
    const wrapper = mountRow({
      image: { path: '/cimg_1.jpg', paththumb: '/tcimg_1.jpg' },
    })
    await wrapper.find('img').trigger('error')
    expect(wrapper.find('img').exists()).toBe(false)

    // The owner uploads another from the details, and the store gives the row the new one.
    await wrapper.setProps({ image: { ouruid: 'freegletusd-abc' } })

    expect(wrapper.find('img.uploaded').attributes('data-src')).toBe(
      'freegletusd-abc'
    )
  })
})
