<template>
  <client-only>
    <b-row class="m-0">
      <b-col cols="0" md="3" />
      <b-col cols="12" md="6" class="bg-white pt-2">
        <div v-if="status === 'processing'" class="text-center py-4">
          <b-spinner variant="success" />
          <p class="mt-2">Processing your opt-out...</p>
        </div>
        <div v-else-if="status === 'success'">
          <h1>You've been opted out</h1>
          <p>
            You won't receive newsletter or fundraising emails from us any more.
          </p>
          <p>
            You'll still receive any other emails about your Freegle activity.
            See your <a :href="settingsUrl">email settings</a> for details.
          </p>
        </div>
        <div v-else-if="status === 'manual'">
          <h1>Opting out of Freegle updates</h1>
          <p>
            To stop newsletter and fundraising emails, go to your
            <a :href="settingsUrl">email settings</a> and turn off "Freegle
            updates".
          </p>
        </div>
        <div v-else>
          <h1>Opt-out failed</h1>
          <p>
            Sorry, we couldn't process your opt-out. The link may have expired.
          </p>
          <p>
            You can opt out manually by going to your
            <a :href="settingsUrl">email settings</a> and turning off "Freegle
            updates".
          </p>
        </div>
      </b-col>
      <b-col cols="0" md="3" />
    </b-row>
  </client-only>
</template>
<script setup>
import { useAuthStore } from '~/stores/auth'
import { useRoute } from '#imports'
import { initialSearchParams } from '~/composables/initialSearch'

const authStore = useAuthStore()
const route = useRoute()
const runtimeConfig = useRuntimeConfig()

const settingsUrl =
  (runtimeConfig.public?.USER_SITE || 'https://www.ilovefreegle.org') +
  '/settings'

// The head script takes the key out of the address, so a link opened in the browser is read from
// the query the page was opened with. One opened inside the app still has it in the route.
const link = route.query.k
  ? route.query
  : Object.fromEntries(initialSearchParams())
// The key itself is used by app.vue to sign in. Here it only says this is a fresh link: on a reload
// it has already left the address, and the member it signed in is enough.
const uid = parseInt(link.u)

const status = ref('processing')

onMounted(async () => {
  if (!uid) {
    // A link that names nobody, such as the one in a moderator's test copy, has nothing to act on.
    status.value = 'manual'
    return
  }

  try {
    // app.vue handles u/k login globally, so we just need to wait for
    // the auth state to settle, then check if we're logged in as the
    // expected user.
    // Poll for loginStateKnown (set by fetchUser in the login flow).
    const deadline = Date.now() + 10000
    while (!authStore.loginStateKnown && Date.now() < deadline) {
      await new Promise((resolve) => setTimeout(resolve, 200))
    }

    const loggedInAs = authStore.user?.id

    if (loggedInAs === uid) {
      // relevantallowed is what older senders check; marketingconsent is the consent itself.
      await authStore.saveAndGet({
        relevantallowed: false,
        marketingconsent: false,
      })
      status.value = 'success'
    } else {
      status.value = 'failed'
    }
  } catch (e) {
    console.log('Marketing opt-out failed', e)
    status.value = 'failed'
  }
})
</script>
