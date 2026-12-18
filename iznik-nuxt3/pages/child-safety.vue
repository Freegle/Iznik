<template>
  <div class="child-safety__wrapper">
    <article class="child-safety">
      <h1 class="child-safety__title">Freegle child safety standards</h1>

      <p class="child-safety__lead">
        These standards apply to the Freegle app, the Freegle website and the
        ModTools app that our volunteers use. Freegle publishes its apps on
        Google Play under the name Freegle UK. We do not allow child sexual
        abuse and exploitation (CSAE) on any of them.
      </p>

      <p class="child-safety__urgent">
        <strong>
          If a child is in immediate danger, call the police on 999 now.
        </strong>
        If it is not an emergency, call 101.
      </p>

      <h2 id="report">How to report a concern</h2>
      <p>You can report from inside the Freegle app or on the website.</p>
      <ul>
        <li>
          In a chat, use <strong>Report</strong>. On a phone, tap the other
          person's picture at the top of the chat to find it. This reports the
          whole chat to our volunteers.
        </li>
        <li>
          On a post, use the flag button. It opens a form called
          <strong>Report this post</strong>.
        </li>
        <li>
          On ChitChat, open the menu on a thread and choose
          <strong>Report this thread or one of its replies</strong>.
        </li>
        <li>
          On the <NuxtLink no-prefetch to="/help">Help page</NuxtLink>, open
          <strong>Contact volunteers</strong>, choose
          <strong>Help using Freegle</strong>, pick your community and start a
          chat with its volunteers. You need to be signed in.
        </li>
        <li>
          For anything else, or if you do not have an account, email
          <ExternalLink href="mailto:safeguarding@ilovefreegle.org"
            >safeguarding@ilovefreegle.org</ExternalLink
          >.
        </li>
      </ul>
      <p>
        If you are not sure, please report it anyway. Telling us is the right
        thing to do.
      </p>
      <p>
        Do not copy, screenshot or forward sexual images of a child, even to
        report them. Tell us where you saw them: the post, the chat or the
        ChitChat thread. You can also report them to the Internet Watch
        Foundation, listed below.
      </p>

      <h2 id="rules">What is not allowed</h2>
      <p>
        A child is anyone under 18. You must not use Freegle for any of these.
      </p>
      <ul>
        <li>
          Sexual pictures or videos of a child, including drawings and
          computer-made images. This is child sexual abuse material (CSAM).
        </li>
        <li>
          Grooming, which means gaining a child's trust in order to abuse them.
        </li>
        <li>
          Sextortion, which means threatening or blackmailing a child over
          sexual images.
        </li>
        <li>Trafficking a child for sex.</li>
        <li>
          Anything else that sexually exploits, abuses or endangers a child.
        </li>
      </ul>
      <p>
        This applies to posts, photos, chats, ChitChat, profiles and everything
        else on Freegle. Our
        <NuxtLink no-prefetch to="/terms">Terms of Use</NuxtLink> also say that
        you must be aged 13 or over to use Freegle.
      </p>

      <h2 id="action">What we do</h2>
      <ul>
        <li>
          Reports go to Freegle volunteers, who pass child safety concerns to
          our safeguarding contact.
        </li>
        <li>
          When we become aware of child sexual abuse material (CSAM), or any
          other child sexual abuse and exploitation on Freegle, we remove it and
          ban the people responsible.
        </li>
        <li>
          We report child sexual abuse and exploitation to the police or the
          National Crime Agency.
        </li>
      </ul>

      <h2 id="help">Other places to get help</h2>
      <p>
        If this has happened to you, it is not your fault. These services can
        help.
      </p>
      <ul>
        <li>
          <ExternalLink href="https://www.ceop.police.uk/safety-centre/"
            >CEOP Safety Centre</ExternalLink
          >, part of the National Crime Agency. Use it if you are worried about
          online sexual abuse, or about the way someone has been talking to a
          child online.
        </li>
        <li>
          <ExternalLink href="https://report.iwf.org.uk/"
            >Internet Watch Foundation</ExternalLink
          >. Use it to report sexual images or videos of children online. You do
          not have to give your name.
        </li>
        <li>
          NSPCC Helpline, for adults worried about a child:
          <strong class="child-safety__number">0808 800 5000</strong>.
        </li>
        <li>
          Childline, for children and young people:
          <strong class="child-safety__number">0800 1111</strong>.
        </li>
      </ul>

      <h2 id="contact">Contact</h2>
      <p>
        Our child safety point of contact is
        <ExternalLink href="mailto:safeguarding@ilovefreegle.org"
          >safeguarding@ilovefreegle.org</ExternalLink
        >. Use it for any concern about a child on Freegle.
      </p>
    </article>
  </div>
</template>

<script setup>
// Freegle's published child safety standards. Google Play reads this address when it
// reviews the Freegle and ModTools apps (Child Safety Standards policy), and rejects
// app updates if it cannot find what it needs here.
//
// Keep this page rendered on the server: no client-only wrapper and no Bootstrap
// components, so that the words are in the HTML a reviewer's crawler fetches. Keep
// the names "Freegle" and "Freegle UK" as they appear on the Google Play listing,
// and the button names as they appear in the app (the unit spec checks both). Do
// not rename or remove the address without changing the declaration in the Play
// Console first: see README-APP.md.
import { buildHead } from '~/composables/useBuildHead'
import { useRoute, useRuntimeConfig, useHead } from '#imports'
import ExternalLink from '~/components/ExternalLink'

const route = useRoute()
const runtimeConfig = useRuntimeConfig()

useHead(
  buildHead(
    route,
    runtimeConfig,
    'Freegle child safety standards',
    'Freegle does not allow child sexual abuse and exploitation (CSAE). ' +
      'How to report a concern, what we do about it and who to contact.'
  )
)
</script>

<style scoped lang="scss">
@import 'bootstrap/scss/functions';
@import 'bootstrap/scss/variables';
@import 'bootstrap/scss/mixins/_breakpoints';
@import 'assets/css/_color-vars.scss';

.child-safety__wrapper {
  background: $color-gray--lighter;
  min-height: 100vh;
  padding: 1rem;

  @include media-breakpoint-up(md) {
    padding: 1.5rem;
  }
}

.child-safety {
  max-width: 800px;
  margin: 0 auto;
  background: white;
  padding: 1.5rem;
  box-shadow: var(--shadow-sm);

  h2 {
    font-size: 1.25rem;
    font-weight: 600;
    color: $color-green--darker;
    margin-top: 1.5rem;
    margin-bottom: 0.75rem;
  }

  p {
    font-size: 0.95rem;
    line-height: 1.6;
    color: $gray-700;
    margin-bottom: 0.75rem;
  }

  ul {
    padding-left: 1.25rem;
    margin-bottom: 1rem;

    li {
      font-size: 0.95rem;
      line-height: 1.6;
      color: $gray-700;
      margin-bottom: 0.5rem;
    }
  }
}

.child-safety__title {
  font-size: 1.5rem;
  font-weight: 600;
  color: $color-green--darker;
  margin-bottom: 1rem;
}

// A phone number broken across two lines is easy to misread.
.child-safety__number {
  white-space: nowrap;
}

.child-safety .child-safety__lead {
  font-size: 1.05rem;
  line-height: 1.7;
}

.child-safety .child-safety__urgent {
  font-size: 1.05rem;
  line-height: 1.6;
  color: $gray-900;
  background: $color-gray--lighter;
  border-left: 4px solid $color-red;
  padding: 0.75rem 1rem;
  margin: 1.25rem 0;
}
</style>
