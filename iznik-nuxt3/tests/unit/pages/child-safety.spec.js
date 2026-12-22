/**
 * /child-safety is Freegle's published child safety standards. Google Play reads
 * the page when it reviews the Freegle and ModTools apps (Child Safety Standards
 * policy) and rejects app updates when it cannot find what it needs there, which
 * is how this page came to exist. These tests pin what a reviewer checks for, and
 * the two ways the page could go wrong without anybody noticing: being drawn only
 * in the browser, and naming buttons that the app no longer has.
 */
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'

import ChildSafetyPage from '~/pages/child-safety.vue'

const root = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  '..',
  '..',
  '..'
)

function source(file) {
  return fs.readFileSync(path.join(root, file), 'utf8')
}

// A render function, not a template string, so that the same stub works when
// the page is rendered to a string as the server would.
const NuxtLinkStub = {
  props: ['to', 'noPrefetch'],
  setup(props, { slots }) {
    return () => h('a', { href: props.to }, slots.default?.())
  },
}

function createWrapper() {
  return mount(ChildSafetyPage, {
    global: { stubs: { NuxtLink: NuxtLinkStub } },
  })
}

// Collapses the line breaks the template is wrapped at, so a sentence can be
// matched whole.
function words(text) {
  return text.replace(/\s+/g, ' ')
}

describe('pages/child-safety.vue', () => {
  describe('what Google Play checks for', () => {
    it('prohibits child sexual abuse and exploitation in those words', () => {
      const text = words(createWrapper().text())
      expect(text).toContain(
        'We do not allow child sexual abuse and exploitation (CSAE)'
      )
    })

    it('names both apps and the developer as the store listing shows them', () => {
      const wrapper = createWrapper()
      const text = words(wrapper.text())
      expect(wrapper.find('h1').text()).toBe('Freegle child safety standards')
      expect(text).toContain('the Freegle app')
      expect(text).toContain('the ModTools app')
      expect(text).toContain('under the name Freegle UK')
    })

    it('gives the child safety point of contact as a mail link', () => {
      const wrapper = createWrapper()
      expect(words(wrapper.text())).toContain(
        'Our child safety point of contact is safeguarding@ilovefreegle.org.'
      )
      const links = wrapper.findAll(
        'a[href="mailto:safeguarding@ilovefreegle.org"]'
      )
      expect(links.length).toBeGreaterThan(0)
      expect(links[0].text()).toBe('safeguarding@ilovefreegle.org')
    })

    it('says what happens to this content and who it is reported to', () => {
      const text = words(createWrapper().text())
      expect(text).toContain(
        'When we become aware of child sexual abuse material (CSAM), or any other child sexual abuse and exploitation on Freegle, we remove it and ban the people responsible.'
      )
      expect(text).toContain(
        'We report child sexual abuse and exploitation to the police or the National Crime Agency.'
      )
    })

    // A flat statement that the law requires something of Freegle is a legal
    // conclusion, and the page is quoted in a declaration to Google. It says
    // what we do, not what the law says.
    it('does not state what the law requires', () => {
      const text = words(createWrapper().text())
      expect(text).not.toMatch(/law requires|required by law|legally required/i)
    })
  })

  describe('what a worried reader needs', () => {
    it('gives the emergency number before any section of the page', () => {
      const html = createWrapper().html()
      const urgent = html.indexOf('call the police on 999 now')
      expect(urgent).toBeGreaterThan(-1)
      expect(urgent).toBeLessThan(html.indexOf('<h2'))
      expect(html).toContain('call 101')
    })

    it('links to the two national reporting services', () => {
      const wrapper = createWrapper()
      expect(
        wrapper
          .find('a[href="https://www.ceop.police.uk/safety-centre/"]')
          .text()
      ).toBe('CEOP Safety Centre')
      expect(wrapper.find('a[href="https://report.iwf.org.uk/"]').text()).toBe(
        'Internet Watch Foundation'
      )
    })

    it('gives the two helpline numbers', () => {
      const text = words(createWrapper().text())
      expect(text).toContain(
        'NSPCC Helpline, for adults worried about a child: 0808 800 5000.'
      )
      expect(text).toContain(
        'Childline, for children and young people: 0800 1111.'
      )
    })

    it('links to the help page and the terms of use', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('a[href="/help"]').exists()).toBe(true)
      expect(wrapper.find('a[href="/terms"]').exists()).toBe(true)
    })
  })

  describe('the ways to report that it names', () => {
    // Each of these is something a member is told to press. The page is only
    // true while the app still shows it under that name, so read the name from
    // the component that draws it, and check that component is still on a
    // page. Two components that look like the obvious place to read from
    // (ChatHeader.vue, MessageActions.vue) are not used anywhere.
    it.each([
      [
        'Report this thread or one of its replies',
        'components/NewsThread.vue',
        'pages/chitchat/[[id]].vue',
      ],
      ['Contact volunteers', 'components/HelpChatFlow.vue', 'pages/help.vue'],
      ['Help using Freegle', 'components/HelpChatFlow.vue', 'pages/help.vue'],
      [
        'Report this post',
        'components/MessageReportModal.vue',
        'components/MessageExpanded.vue',
      ],
    ])('"%s" is what %s shows, and %s uses it', (label, file, usedBy) => {
      expect(words(createWrapper().text())).toContain(label)
      expect(words(source(file))).toContain(label)
      expect(source(usedBy)).toContain('<' + path.basename(file, '.vue'))
    })

    it('a post has a flag button that opens the report form', () => {
      expect(words(createWrapper().text())).toContain(
        'On a post, use the flag button. It opens a form called Report this post.'
      )
      const post = words(source('components/MessageExpanded.vue'))
      // The button that carries that title is the one with the flag on it,
      // whatever order its attributes are written in.
      expect(post).toMatch(
        /<button[^>]*title="Report this post"[^>]*>(?:(?!<\/button>).)*icon="flag"/
      )
      expect(source('components/OurMessage.vue')).toContain('<MessageExpanded')
    })

    it('a chat has Report on a wide screen and behind the picture on a phone', () => {
      const text = words(createWrapper().text())
      expect(text).toContain('In a chat, use Report.')
      expect(text).toContain(
        "On a phone, tap the other person's picture at the top of the chat to find it."
      )

      // Wide screens: a button in the chat pane.
      expect(words(source('components/ChatPane.vue'))).toMatch(
        /@click="showreport\(\)" > Report </
      )
      // Phones: the picture opens a card, and Report is on the card.
      const phone = words(source('components/ChatMobileNavbar.vue'))
      expect(phone).toMatch(/id="other-user-group"[^>]*> <ProfileImage/)
      expect(phone).toContain('target="other-user-group"')
      expect(phone).toContain('<span>Report</span>')

      const chats = source('pages/chats/[[id]].vue')
      expect(chats).toContain('<ChatPane')
      expect(chats).toContain('<ChatMobileNavbar')
    })
  })

  describe('rendering on the server', () => {
    it('has nothing in it that is only drawn in the browser', () => {
      const page = source('pages/child-safety.vue')
      expect(page).not.toMatch(/<client-only|<ClientOnly/)
      // Bootstrap components are not safe to render on the server here, which
      // is why the other policy pages hide their whole body from it.
      expect(page).not.toMatch(/<b-[a-z]/)
    })

    it('produces the standards as HTML without a browser', async () => {
      const app = createSSRApp(ChildSafetyPage)
      app.component('NuxtLink', NuxtLinkStub)
      const html = words(await renderToString(app))

      expect(html).toContain(
        'We do not allow child sexual abuse and exploitation (CSAE)'
      )
      expect(html).toContain('under the name Freegle UK')
      expect(html).toContain('mailto:safeguarding@ilovefreegle.org')
    })
  })
})
