<template>
  <client-only v-if="me">
    <div>
      <b-row class="m-0">
        <b-col cols="0" lg="3" class="d-none d-lg-block" />
        <b-col cols="12" lg="6" class="p-0">
          <b-modal
            id="successmodal"
            v-model="succeeded"
            scrollable
            title="Verification Succeeded"
            no-stacking
          >
            <template #default>
              <b-row>
                <b-col>
                  <p v-if="alreadyConfirmed">
                    Your email addresses are all confirmed already. Happy
                    freegling!
                  </p>
                  <p v-else>
                    Thanks - we've verified your email address. Happy freegling!
                  </p>
                  <p>
                    Don't forget to check your spam folder - sometimes mails end
                    up in there.
                  </p>
                </b-col>
              </b-row>
            </template>
            <template #footer>
              <b-button variant="primary" @click="closed"> Close </b-button>
            </template>
          </b-modal>
          <b-modal
            id="failuremodal"
            v-model="failed"
            scrollable
            title="Verification Failed"
            no-stacking
          >
            <template #default>
              <b-row>
                <b-col>
                  <p>Sorry - we failed to verify your email address.</p>
                  <p v-if="failureReason">{{ failureReason }}</p>
                  <template v-else>
                    <p>
                      <strong>Please try again.</strong> Resend verification
                      mail to:
                    </p>
                    <b-form-input
                      v-model="email"
                      placeholder="Enter your email"
                      class="mb-2"
                    />
                    <p v-if="resendRefused" class="text-danger">
                      {{ resendRefused }}
                    </p>
                  </template>
                  <p>
                    <!-- eslint-disable-next-line -->
                  If you keep having trouble, please mail <ExternalLink href="mailto:support@ilovefreegle.org">support@ilovefreegle.org</ExternalLink>.
                  </p>
                </b-col>
              </b-row>
            </template>
            <template #footer>
              <b-button variant="white" @click="closed"> Cancel </b-button>
              <b-button
                v-if="!failureReason"
                variant="primary"
                :disabled="!email"
                @click="resend"
              >
                Resend verification mail
              </b-button>
            </template>
          </b-modal>
          <b-modal
            id="retrymodal"
            v-model="resent"
            scrollable
            title="Verification Sent"
            no-stacking
          >
            <template #default>
              <b-row>
                <b-col>
                  <p>
                    We've resent the mail. Please check your email, including
                    your spam folders
                  </p>
                  <p>
                    If you have multiple verification mails, please click on the
                    most recent.
                  </p>
                  <p>
                    <!-- eslint-disable-next-line -->
                  If you keep having trouble, please mail <ExternalLink href="mailto:support@ilovefreegle.org">support@ilovefreegle.org</ExternalLink>.
                  </p>
                </b-col>
              </b-row>
            </template>
            <template #footer>
              <b-button variant="primary" @click="closed"> Close </b-button>
            </template>
          </b-modal>
        </b-col>
        <b-col cols="0" lg="3" class="d-none d-lg-block" />
      </b-row>
    </div>
  </client-only>
</template>
<script setup>
import { ref, watch, onBeforeUnmount } from 'vue'
import { useAuthStore } from '~/stores/auth'
import { buildHead } from '~/composables/useBuildHead'
import { useMe } from '~/composables/useMe'
import { emailedLink } from '~/composables/emailedLinkSignIn'
import { confirmEmailKey } from '~/composables/confirmEmailKey'
import { useRoute, useRouter } from '#imports'

const ExternalLink = defineAsyncComponent(
  () => import('~/components/ExternalLink')
)

definePageMeta({
  layout: 'login',
})

const runtimeConfig = useRuntimeConfig()
const route = useRoute()
const router = useRouter()
const key = route.params.key

useHead(
  buildHead(
    route,
    runtimeConfig,
    'Confirm Email',
    'Confirm your email address so that we send mails to the right place.'
  )
)

const authStore = useAuthStore()
const { me } = useMe()

// State
const succeeded = ref(false)
const failed = ref(false)
const resent = ref(false)
const email = ref(null)
// Why the key was refused, when the server says (a TrashNothing address, a 403). Resending
// would be refused the same way, so it is not offered.
const failureReason = ref(null)
// The link was used before: confirming spends the key, so a second click is refused.
const alreadyConfirmed = ref(false)
// Why a resend was refused, e.g. to a TrashNothing address (ret 12).
const resendRefused = ref(null)

// Methods
const closed = () => {
  router.push('/chitchat')
}

const resend = async () => {
  const data = await authStore.saveEmail(email.value)

  resendRefused.value = data?.ret === 12 ? data.status : null

  if (data && (data.ret === 0 || data.ret === 10)) {
    resent.value = true
  }
}

const confirm = async () => {
  email.value = me.value?.email

  try {
    await confirmEmailKey(authStore, key, me.value?.id)

    succeeded.value = true
  } catch (e) {
    failureReason.value =
      e?.response?.status === 403 ? e.response.data?.message || null : null

    // The server cannot tell a spent key from an unknown one. If none of the member's addresses is
    // still waiting to be confirmed, there is nothing for this link to do, so say that rather than
    // failure. The member is normally loaded already; a fetch is a second request that could fail.
    if (!failureReason.value) {
      const user = me.value?.emails
        ? me.value
        : await authStore.fetchUser().catch(() => null)
      const emails = user?.emails || []

      if (emails.length && emails.every((m) => m.validated)) {
        alreadyConfirmed.value = true
        succeeded.value = true
        return
      }
    }

    failed.value = true
  }
}

// The link signs nobody in, so somebody who is not signed in is asked to, and the address is
// confirmed as soon as they are. The sign-in box says why, without naming the account or address.
// An older link still signs in (?u=&k=), so wait until that is done, and try again if they then
// switch or sign in to another account, since the key belongs to one account only.
let triedFor = null
watch(
  [() => me.value?.id, () => emailedLink.pending],
  ([id, pending]) => {
    if (import.meta.server || pending) {
      return
    }

    if (!id) {
      authStore.loginReason =
        'To confirm this email address, sign in to the account you added it to.'
    } else if (id !== triedFor && !succeeded.value) {
      triedFor = id
      authStore.loginReason = null
      failed.value = false
      failureReason.value = null
      confirm()
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  authStore.loginReason = null
})
</script>
