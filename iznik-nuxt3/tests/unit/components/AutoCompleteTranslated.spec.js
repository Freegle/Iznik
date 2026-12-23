import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import AutoComplete from '~/components/AutoComplete.vue'

// Google Translate replaces each piece of text with <font><font>text</font></font>. Vue still holds
// the piece that was there, so its next update of the list fails with "insertBefore: the node ... is
// not a child of this node". Translate leaves alone anything marked translate="no", and the names of
// places should not be translated anyway.
function googleTranslate(root) {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  const texts = []
  while (walker.nextNode()) texts.push(walker.currentNode)
  for (const text of texts) {
    if (!text.data.trim() || text.parentElement.closest('[translate="no"]')) {
      continue
    }
    const font = document.createElement('font')
    font.appendChild(document.createElement('font')).textContent = text.data
    text.replaceWith(font)
  }
}

describe('AutoComplete on a page that Google has translated', () => {
  let answer
  let errorHandler

  beforeEach(() => {
    vi.useFakeTimers()
    errorHandler = vi.fn()
    global.XMLHttpRequest = vi.fn(function () {
      this.open = vi.fn()
      this.setRequestHeader = vi.fn()
      this.status = 200
      const listeners = {}
      this.addEventListener = (type, fn) => (listeners[type] = fn)
      this.send = () => {
        this.responseText = JSON.stringify(answer)
        for (const type of ['load', 'loadend']) {
          listeners[type]?.({ target: this })
        }
      }
    })
  })

  afterEach(() => {
    vi.useRealTimers()
    delete global.XMLHttpRequest
  })

  it('keeps suggesting places as they type', async () => {
    const wrapper = mount(AutoComplete, {
      attachTo: document.body,
      props: { anchor: 'name', label: '', url: '/api/location', min: 1 },
      global: {
        config: { errorHandler },
        stubs: {
          'client-only': { template: '<div><slot /></div>' },
          'b-input-group': { template: '<div><slot /></div>' },
          'b-button': { template: '<button><slot /></button>' },
          'v-icon': true,
        },
      },
    })
    const type = async (text, places) => {
      answer = places.map((name, id) => ({ id, name }))
      await wrapper.find('input').setValue(text)
      await vi.advanceTimersByTimeAsync(2000)
    }

    await type('Pre', ['Preston', 'Prestwick'])
    expect(wrapper.findAll('li')).toHaveLength(2)
    googleTranslate(wrapper.element)
    await type('est', ['Preston', 'Prestwick'])
    await type('Prestw', ['Prestwick'])

    expect(errorHandler).not.toHaveBeenCalled()
    expect(wrapper.find('li').text()).toContain('Prestwick')
    wrapper.unmount()
  })
})
