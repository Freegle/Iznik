<template>
  <NoticeMessage v-if="showHelp" variant="info" class="mt-2 mb-2">
    <b-button variant="white" class="float-end" @click="toggleHelp">
      Hide Help
    </b-button>
    <p>
      These are members who have
      <strong>used the same device for different members</strong>. By merging
      members who are really the same person, we can help them avoid confusion
      and missing messages - which results in fewer support requests to you!
    </p>
    <p>
      It suggests they're probably the same person if they have a similar name
      or email, and:
    </p>
    <ul>
      <li>they have groups in common, or</li>
      <li>they are both active on the same device on the same day</li>
    </ul>
    <p>
      If you don't think they're probably the same person, then click
      <em>Ignore</em>.
    </p>
    <p>
      If you think they're probably the same person, you can ask them what they
      want to do. This will send them a mail like this:
    </p>
    <div style="font-style: italic; padding-left: 1rem">
      <p>
        We think you may be using two different accounts on Freegle, perhaps by
        mistake.
      </p>
      <p>
        Name1 (email1)<br />
        Name2 (email2)
      </p>
      <p>
        If both are yours, you can combine them into one account with the button
        below. Whoever uses either account will be able to use the combined one.
        If you would rather keep separate accounts, you can ignore this email.
        We will not join them without telling you first.
      </p>
      <b-button variant="primary" disabled class="mb-2">
        Combine my accounts
      </b-button>
    </div>
    <p>The email addresses are masked out a bit for privacy.</p>
    <p>
      This takes them to a page where they can choose which account to keep, or
      keep the two accounts separate. Nothing is combined straight away. When
      one account says yes, we email the other one. If it says yes too, we
      combine them at once. If nobody says no within a week, we combine them
      then. A no from either account is final.
    </p>
    <p>
      If one account says yes but we can't email the other, the pair comes back
      here and we email whoever asked. Then it's for you to decide: combine them
      only if you're sure they are the same person. If one of the accounts is
      yours or belongs to a volunteer, Support may have to decide instead.
    </p>
  </NoticeMessage>
  <b-button v-else variant="link" class="float-end pt-0" @click="toggleHelp">
    Help
  </b-button>
</template>
<script setup>
import { useHelpBox } from '~/composables/useHelpBox'

const { hide, toggleHelp, showHelp } = useHelpBox()

onMounted(() => {
  hide()
})
</script>
