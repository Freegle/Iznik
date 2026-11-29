<template>
  <div class="merge-page">
    <div class="merge-page__content">
      <NoticeMessage v-if="invalid" variant="danger">
        <p>
          That request isn't valid. Perhaps you've already merged? Or maybe
          clicked on the wrong link.
        </p>
        <p>
          If you continue to have problems, please contact our support
          volunteers at
          <SupportLink />.
        </p>
      </NoticeMessage>
      <div v-else-if="merge">
        <p class="merge-page__intro">We think you have two Freegle accounts.</p>
        <ul>
          <li>
            <!-- eslint-disable-next-line-->
              <strong>{{ merge.user1.name }} <span v-if="merge.user1.email">({{ merge.user1.email }})</span></strong> You have signed in to this with {{ u1logins }}.
          </li>
          <li>
            <!-- eslint-disable-next-line-->
              <strong>{{ merge.user2.name }} <span v-if="merge.user2.email">({{ merge.user2.email }})</span></strong> You have signed in to this with {{ u2logins }}.
          </li>
        </ul>
        <NoticeMessage v-if="alreadyCombined" variant="info" class="mb-2">
          These accounts are already combined, so there is nothing more to do.
        </NoticeMessage>
        <NoticeMessage v-else-if="refusedReason" variant="danger" class="mb-2">
          <p>Sorry, we can't do that. {{ refusedReason }}</p>
          <p>
            If you need help, contact our support volunteers at <SupportLink />.
          </p>
        </NoticeMessage>
        <NoticeMessage v-else-if="failed" variant="danger" class="mb-2">
          <p>
            Sorry, that didn't work, and nothing has been changed. Please try
            again, or contact our support volunteers at
            <SupportLink />.
          </p>
        </NoticeMessage>
        <div v-if="rejected">
          <NoticeMessage variant="info" class="mb-2">
            Ok, we'll keep them separate. Thanks for letting us know.
          </NoticeMessage>
          <p>You can close this page now, or:</p>
          <b-button size="lg" to="/" variant="primary" class="mb-2">
            Continue
          </b-button>
        </div>
        <div v-else-if="!merging">
          <p>This can cause you to miss messages.</p>
          <p>Would you like to combine them into a single account?</p>
          <div class="d-flex justify-content-between mb-2">
            <b-button variant="primary" @click="mergeit"> Yes please </b-button>
            <b-button variant="warning" @click="reject"> No thanks </b-button>
          </div>
        </div>
        <div v-else>
          <hr />
          <p>
            Ok, let's merge them. We need to know which email address you
            prefer.
          </p>
          <p>This is my main email address:</p>
          <b-form-select v-model="preferred" class="mt-1 mb-1">
            <option :value="null">-- Please choose --</option>
            <option :value="merge.user1.id">
              {{ merge.user1.email }}
            </option>
            <option :value="merge.user2.id">
              {{ merge.user2.email }}
            </option>
          </b-form-select>
          <SpinButton
            v-if="preferred && !mergeComplete"
            class="mt-2"
            variant="primary"
            size="lg"
            icon-name="angle-double-right"
            @handle="combine"
          />
          <div v-if="mergeComplete">
            <hr />
            <p>
              We've merged your accounts. Please check your name in
              <!-- eslint-disable-next-line-->
                <nuxt-link to="/settings">Settings</nuxt-link>
              to make sure it's what you want it to be.
            </p>
            <p>You can close this page now, or:</p>
            <b-button size="lg" to="/" variant="primary" class="mb-2">
              Continue
            </b-button>
          </div>
          <hr />
          <p>
            If you have problems or questions, please contact our support
            volunteers at
            <!-- eslint-disable-next-line -->
              <ExternalLink href="mailto:geeks@ilovefreegle.org">geeks@ilovefreegle.org</ExternalLink>
            >
          </p>
        </div>
      </div>
    </div>
  </div>
</template>
<script setup>
import {
  ref,
  computed,
  useRuntimeConfig,
  defineAsyncComponent,
  useRoute,
} from '#imports'
import SpinButton from '~/components/SpinButton'
import NoticeMessage from '~/components/NoticeMessage'
import Api from '~/api'
import SupportLink from '~/components/SupportLink'

const ExternalLink = defineAsyncComponent(
  () => import('~/components/ExternalLink')
)

const route = useRoute()
const id = route.query.id
const uid = route.query.uid
const runtimeConfig = useRuntimeConfig()
const api = Api(runtimeConfig)

const merge = ref(null)
const invalid = ref(false)
const merging = ref(false)
const rejected = ref(false)
const preferred = ref(null)
const mergeComplete = ref(false)
const failed = ref(false)
// The server's reason when it refused (400, 403, 404), which trying again cannot change.
const refusedReason = ref(null)
// The offer was accepted before (409): the accounts are one already.
const alreadyCombined = ref(false)

// Server replies worded for developers, not members. These fall back to the general message.
const DEVELOPER_WORDING = [
  'Missing parameters',
  'Missing id or uid',
  'Invalid parameters',
  'Invalid action',
  'User mismatch',
  'Not found',
  'Not logged in',
  'Permission denied',
]

// Sort a failed call into what the member is told.
function noteFailure(e) {
  const status = e?.response?.status
  const message = e?.response?.data?.message
  if (status === 409) {
    alreadyCombined.value = true
  } else if (
    status >= 400 &&
    status < 500 &&
    message &&
    !DEVELOPER_WORDING.includes(message)
  ) {
    refusedReason.value = message
  } else {
    failed.value = true
  }
}

function clearFailure() {
  failed.value = false
  refusedReason.value = null
  alreadyCombined.value = false
}

// Initial fetch of merge data
try {
  merge.value = await api.merge.fetch({
    id,
    uid,
  })
} catch (e) {}

if (!merge.value?.id || !merge.value.user1?.id || !merge.value.user2?.id) {
  invalid.value = true
}

function logins(user) {
  const ret = []

  user.logins.forEach((login) => {
    switch (login.type) {
      case 'Native': {
        ret.push('Email/Password')
        break
      }
      case 'Facebook': {
        ret.push('Facebook')
        break
      }
      case 'Yahoo': {
        ret.push('Yahoo')
        break
      }
      case 'Google': {
        ret.push('Google')
        break
      }
    }
  })

  return [...new Set(ret)].join(', ')
}

const u1logins = computed(() => {
  return merge.value ? logins(merge.value.user1) : ''
})

const u2logins = computed(() => {
  return merge.value ? logins(merge.value.user2) : ''
})

function mergeit() {
  merging.value = true
}

async function reject() {
  clearFailure()

  try {
    await api.merge.reject({
      id,
      uid,
      user1: merge.value.user1.id,
      user2: merge.value.user2.id,
    })

    rejected.value = true
  } catch (e) {
    noteFailure(e)
  }
}

async function combine(callback) {
  clearFailure()

  try {
    await api.merge.accept({
      id,
      uid,
      user1: preferred.value,
      user2:
        preferred.value === merge.value.user1.id
          ? merge.value.user2.id
          : merge.value.user1.id,
    })

    mergeComplete.value = true
  } catch (e) {
    noteFailure(e)
  }

  callback()
}
</script>
<style scoped lang="scss">
@import 'bootstrap/scss/functions';
@import 'bootstrap/scss/variables';
@import 'bootstrap/scss/mixins/_breakpoints';
@import 'assets/css/_color-vars.scss';

.merge-page {
  background: $color-gray--lighter;
  min-height: 100vh;
  padding: 1rem;

  @include media-breakpoint-up(md) {
    padding: 1.5rem;
  }
}

.merge-page__content {
  max-width: 600px;
  margin: 0 auto;
  background: white;
  padding: 1.5rem;
  box-shadow: var(--shadow-sm);
}

.merge-page__intro {
  font-size: 0.95rem;
  color: $gray-700;
  margin-bottom: 1rem;
}
</style>
