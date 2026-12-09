<template>
  <!-- Hidden while the forced-login or new-user welcome modal is up so the
       overlay can't sit over (and intercept clicks on) those teleported modals;
       the pane stays mounted so reply state is preserved, and it reappears once
       they're dismissed. -->
  <div
    v-show="!forceLogin && !stateMachine.showWelcomeModal.value"
    class="reply-overlay"
    role="dialog"
    aria-modal="true"
    aria-label="Reply"
    @click.self="close"
  >
    <div class="reply-card">
      <!-- Header: matches the real chat header so the transition is seamless -->
      <header class="reply-card__header">
        <button
          type="button"
          class="reply-card__back"
          aria-label="Go back"
          @click="close"
        >
          <v-icon icon="arrow-left" />
        </button>
        <ProfileImage
          v-if="poster"
          :image="poster.profile?.paththumb"
          :externaluid="poster.profile?.externaluid"
          :ouruid="poster.profile?.ouruid"
          :externalmods="poster.profile?.externalmods"
          :name="poster.displayname"
          class="reply-card__avatar"
          is-thumbnail
          size="md"
        />
        <div class="reply-card__heading">
          <div class="reply-card__name-row">
            <span class="reply-card__name">{{
              poster?.displayname || 'Freegler'
            }}</span>
            <SupporterInfo
              v-if="poster?.supporter"
              size="sm"
              class="reply-card__supporter"
            />
          </div>
          <!-- Same profile info the chat header shows: ratings, when they were last
               seen, typical reply time and how far away they are - so replying from
               browse/email carries the same reassurance as being in the chat. -->
          <div v-if="poster && poster.info" class="reply-card__stats">
            <UserRatings :id="poster.id" size="sm" />
            <span
              v-if="posterLastSeen"
              v-b-tooltip.bottom="LAST_SEEN_TOOLTIP"
              class="reply-stat-chip"
            >
              <v-icon icon="clock" class="reply-stat-icon" />
              Last seen {{ posterLastSeen }}
            </span>
            <span
              v-if="replytime"
              v-b-tooltip.bottom="REPLY_TIME_TOOLTIP"
              class="reply-stat-chip"
            >
              <v-icon icon="reply" class="reply-stat-icon" />
              Replies in {{ replytime }}
            </span>
            <span
              v-if="milesaway"
              v-b-tooltip.bottom="
                milesIsRoad ? DISTANCE_TOOLTIP_ROAD : DISTANCE_TOOLTIP
              "
              class="reply-stat-chip"
            >
              <v-icon icon="map-marker-alt" class="reply-stat-icon" />
              {{ milesaway }} miles away
            </span>
          </div>
        </div>
      </header>

      <!-- Body: chat-style background with the post shown as a received message -->
      <div class="reply-card__body">
        <p v-if="message" class="reply-card__intro">
          Send {{ poster?.displayname || 'this freegler' }} a message about
          {{ message.type === 'Offer' ? 'their offer' : 'what they want' }}.
        </p>

        <!-- The post being replied to, shown as a chat message from the poster.
             We swallow the card's own click (which would navigate to the post
             page — pointless while you're already replying to it) but, when the
             post has photos, repurpose the tap to open the photo zoom modal so
             people arriving from an email can still enlarge the picture. -->
        <div
          v-if="message"
          class="reply-card__incoming"
          @click.capture.stop.prevent="onPostClick"
        >
          <ChatMessageCard :id="messageId" class="reply-card__post" />
        </div>

        <!-- Rippled-in explainer, aligned under the post card: it reached the
             viewer's area on a later day than it was first posted, so make that
             gap explicit rather than leaving the "posted N days ago" read feel
             wrong. Only rendered when rippleDates is set (see rippledInAreaDates):
             hidden for non-rippled posts and same-day ripples. -->
        <p v-if="rippleDates" class="reply-card__ripple">
          Posted {{ fmt(rippleDates.firstPosted) }}, available in your area from
          {{ fmt(rippleDates.availableFrom) }}
        </p>

        <!-- Delivery notice -->
        <NoticeMessage
          v-if="message?.deliverypossible"
          variant="info"
          class="reply-card__notice"
        >
          <v-icon icon="info-circle" /> Delivery may be possible
        </NoticeMessage>

        <!-- Distance warning -->
        <NoticeMessage
          v-if="crowMiles > faraway && message?.type === 'Offer'"
          variant="warning"
          class="reply-card__notice"
        >
          This item is {{ milesaway }} miles away. Before replying, are you sure
          you can collect from there?
        </NoticeMessage>

        <!-- Promised warning -->
        <NoticeMessage
          v-if="message?.promised && !message?.promisedtoyou"
          variant="warning"
          class="reply-card__notice"
        >
          Already promised — you might not get it.
        </NoticeMessage>

        <!-- Account deleted notice -->
        <NoticeMessage
          v-if="me?.deleted"
          variant="danger"
          class="reply-card__notice"
        >
          You can't reply until you've decided whether to restore your account.
        </NoticeMessage>
      </div>

      <!-- A ban refuses the reply for good. -->
      <NoticeMessage
        v-if="replyRefused && !me?.deleted"
        variant="info"
        class="reply-card__reach-blocked"
        data-testid="reply-refused"
      >
        You can't reply to this post.
      </NoticeMessage>

      <!-- Rippling-out reply hold (#5): the reach hasn't reached this viewer yet. We no longer
           hide the composer — the reply is accepted and HELD, then delivered when the post
           ripples to them (the server records a rippling_held_replies row). Tell them what
           will happen so the send isn't a surprise. -->
      <NoticeMessage
        v-if="reachBlocked && !me?.deleted"
        variant="info"
        class="reply-card__reach-blocked"
      >
        <span v-if="reachFinished" data-testid="reach-finished">
          This has finished rippling out and didn't get as far as your area, but
          go ahead and reply. We'll pass it on to the owner straight away.
        </span>
        <span v-else-if="reachNotice" data-testid="reach-blocked-eta">
          This hasn't reached your area yet, but go ahead and reply.
          {{ reachNotice }}
        </span>
        <span v-else>
          This hasn't reached your area yet — but go ahead and reply. We'll pass
          it on to the owner as soon as it does.
        </span>
      </NoticeMessage>

      <!-- Composer: matches the real chat footer. The fields scroll inside
           composer-scrollable; the error notice and Send row stay pinned
           below so the primary action is never scrolled out of view, even
           in very short windows. -->
      <div v-if="!me?.deleted && !replyRefused" class="reply-card__composer">
        <div class="composer-scrollable">
          <!-- Email for logged-out users -->
          <div v-if="!me" class="composer-field">
            <EmailValidator
              ref="emailValidatorRef"
              v-model:email="stateMachine.email.value"
              v-model:valid="stateMachine.emailValid.value"
              size="lg"
              label="Your email address"
              class="test-email-reply-validator"
            />
          </div>

          <VeeForm ref="form" class="composer-form">
            <!-- A post the server split into items: say which ones you'd like. The
                 choice is written as the first line of the reply, where it can be
                 seen and changed. -->
            <div
              v-if="splitItems.length"
              class="composer-field"
              data-testid="reply-item-choice"
            >
              <span class="composer-label">Which would you like?</span>
              <div
                class="collect-chips"
                role="group"
                aria-label="Which would you like?"
              >
                <button
                  v-for="item in splitItems"
                  :key="item.id"
                  type="button"
                  class="collect-chip"
                  :class="{
                    'collect-chip--on': chosenItems.includes(item.name),
                  }"
                  :aria-pressed="chosenItems.includes(item.name)"
                  :data-testid="'reply-item-' + item.id"
                  @click="toggleItem(item)"
                >
                  {{ item.name }}
                </button>
              </div>
            </div>

            <!-- Reply text -->
            <div class="composer-field">
              <label
                :for="'replytomessage-' + messageId"
                class="composer-label"
              >
                Your message
              </label>
              <Field
                :id="'replytomessage-' + messageId"
                v-model="stateMachine.replyText.value"
                name="reply"
                :rules="validateReply"
                :validate-on-mount="false"
                :validate-on-model-update="false"
                as="textarea"
                rows="3"
                class="composer-input"
                :placeholder="
                  message?.type === 'Offer'
                    ? 'Explain why you\'d like it…'
                    : 'Can you help? Let them know…'
                "
                @input="stateMachine.startTyping"
              />
              <ErrorMessage name="reply" class="composer-error" />
            </div>

            <!-- Collection time (Offers only) -->
            <div
              v-if="message?.type === 'Offer'"
              class="composer-field composer-field--collect"
            >
              <label
                :for="'replytomessage2-' + messageId"
                class="composer-label"
              >
                <v-icon icon="calendar-alt" class="composer-label-icon" />
                When could you collect?
              </label>
              <Field
                :id="'replytomessage2-' + messageId"
                v-model="stateMachine.collectText.value"
                name="collect"
                :rules="validateCollect"
                :validate-on-mount="false"
                :validate-on-model-update="false"
                as="textarea"
                rows="2"
                class="composer-input"
                placeholder="e.g. weekday evenings or this weekend"
              />
              <div
                v-if="collectChips"
                class="collect-chips"
                role="group"
                aria-label="Quick answers"
              >
                <button
                  v-for="chip in COLLECT_CHIPS"
                  :key="chip"
                  type="button"
                  class="collect-chip"
                  :class="{
                    'collect-chip--on': stateMachine.collectText.value === chip,
                  }"
                  :aria-pressed="stateMachine.collectText.value === chip"
                  @click="pickCollectChip(chip)"
                >
                  {{ chip }}
                </button>
              </div>
              <ErrorMessage name="collect" class="composer-error" />
            </div>
          </VeeForm>

          <!-- Optional photo, sent as a second message after the reply text. -->
          <div class="composer-field composer-field--photo">
            <div v-if="stateMachine.replyImage.value" class="composer-photo">
              <img
                :src="stateMachine.replyImage.value.paththumb"
                alt="Your photo"
                class="composer-photo__img"
              />
              <b-button
                variant="link"
                size="sm"
                class="p-0"
                @click="removePhoto"
              >
                Remove photo
              </b-button>
            </div>
            <OurUploader
              v-else-if="addingPhoto"
              v-model="photoAtts"
              type="ChatMessage"
              start-open
            />
            <b-button
              v-else
              variant="link"
              size="sm"
              class="composer-photo-add p-0"
              @click="addingPhoto = true"
            >
              <v-icon icon="camera" class="composer-label-icon" />
              Add a photo
            </b-button>
          </div>

          <p v-if="me && !alreadyAMember" class="composer-hint">
            You're not yet a member of this community; we'll join you. Change
            emails or leave communities from <em>Settings</em>.
          </p>

          <NewFreegler v-if="!me" class="composer-hint" />
        </div>

        <!-- Error message -->
        <NoticeMessage
          v-if="stateMachine.error.value"
          variant="danger"
          class="reply-card__notice mb-0"
        >
          {{ stateMachine.error.value }}
          <b-button
            variant="link"
            size="sm"
            class="p-0 ms-2"
            @click="stateMachine.retry"
          >
            Try again
          </b-button>
        </NoticeMessage>

        <!-- Send -->
        <div class="composer-send">
          <SpinButton
            variant="primary"
            size="lg"
            done-icon=""
            icon-name="angle-double-right"
            :disabled="
              !stateMachine.canSend.value || stateMachine.isProcessing.value
            "
            iconlast
            class="composer-send-btn"
            @handle="handleSend"
          >
            Send
          </SpinButton>
        </div>
      </div>
    </div>

    <!-- Welcome modal for new users -->
    <b-modal
      v-if="stateMachine.showWelcomeModal.value"
      id="newUserModal"
      ref="newUserModal"
      scrollable
      ok-only
      ok-title="Close and Continue"
      @ok="handleNewUserModalOk"
    >
      <template #title>
        <h2>Welcome to Freegle!</h2>
      </template>
      <NewUserInfo :password="stateMachine.newUserPassword.value" />
    </b-modal>

    <!-- Hidden ChatButton for state machine -->
    <div class="d-none">
      <ChatButton ref="replyToPostChatButton" :userid="replyToUser" />
    </div>

    <!-- Photo zoom: lets people enlarge the post's photo from inside the reply
         pane, matching the behaviour on Browse. -->
    <MessagePhotosModal
      v-if="showPhotos && attachmentCount"
      :id="messageId"
      @hidden="showPhotos = false"
    />
  </div>
</template>

<script setup>
import { Form as VeeForm, Field, ErrorMessage } from 'vee-validate'
import {
  defineAsyncComponent,
  ref,
  computed,
  watch,
  nextTick,
  onMounted,
  onUnmounted,
} from 'vue'
import dayjs from 'dayjs'
import { useMessageStore } from '~/stores/message'
import { isAutoSplit, withItemChoice } from '~/composables/useAutoSplit'
import { useUserStore } from '~/stores/user'
import { useMiscStore } from '~/stores/misc'
import { useAuthStore } from '~/stores/auth'
import { milesAway } from '~/composables/useDistance'
import { roadDistance, roadMilesRounded } from '~/composables/useDriveDistance'
import { useMe } from '~/composables/useMe'
import {
  useReplyStateMachine,
  ReplyState,
} from '~/composables/useReplyStateMachine'
import { useRoute } from '#imports'
import { action } from '~/composables/useClientLog'
import { flowArm, FlowName } from '~/composables/useFlowTelemetry'
import { replySurfaceForRoute } from '~/composables/useReplySurface'
import EmailValidator from '~/components/EmailValidator'
import NewUserInfo from '~/components/NewUserInfo'
import ChatButton from '~/components/ChatButton'
import ChatMessageCard from '~/components/ChatMessageCard'
import SpinButton from '~/components/SpinButton.vue'
import NoticeMessage from '~/components/NoticeMessage'
import ProfileImage from '~/components/ProfileImage'
import UserRatings from '~/components/UserRatings'
import SupporterInfo from '~/components/SupporterInfo'
import { timeago } from '~/composables/useTimeFormat'
import { rippledInAreaDates } from '~/composables/rippleStatus'
import { reachNoticeSentence } from '~/composables/reachArrival'
import {
  FAR_AWAY,
  LAST_SEEN_TOOLTIP,
  REPLY_TIME_TOOLTIP,
  DISTANCE_TOOLTIP,
  DISTANCE_TOOLTIP_ROAD,
} from '~/constants'

const NewFreegler = defineAsyncComponent(
  () => import('~/components/NewFreegler')
)
const MessagePhotosModal = defineAsyncComponent(
  () => import('~/components/MessagePhotosModal')
)
const OurUploader = defineAsyncComponent(
  () => import('~/components/OurUploader')
)

const props = defineProps({
  messageId: {
    type: Number,
    required: true,
  },
  // When the reply was started from a list page (browse / explore), send the
  // reply without navigating to the chat, so the opener can keep the user on
  // that list to reply to more items.
  stayOnSend: {
    type: Boolean,
    default: false,
  },
})

const emit = defineEmits(['close', 'sent'])

const faraway = FAR_AWAY

const messageStore = useMessageStore()
const userStore = useUserStore()
// Captured at setup (useRoute needs the component context); read at send time -
// the route object is reactive so it reflects wherever the user actually is then.
const route = useRoute()
const miscStore = useMiscStore()
const authStore = useAuthStore()
const forceLogin = computed(() => authStore.forceLogin)
const { me, myGroups } = useMe()

// Initialize state machine
const stateMachine = useReplyStateMachine(props.messageId, {
  stayOnPage: props.stayOnSend,
})

// References
const form = ref(null)
const newUserModal = ref(null)
const replyToPostChatButton = ref(null)
const emailValidatorRef = ref(null)

// Fetch the message data. Guarded: this is a top-level await in async setup
// under <Suspense>, so an unhandled rejection (e.g. a transient connectivity
// blip) would mean the overlay never mounts and the Reply click is a silent
// no-op. The message is almost always already in the store from the page
// that opened this pane, so on failure render with cached data instead of
// nothing; the composer gates itself if data is genuinely missing.
try {
  await messageStore.fetch(props.messageId)
} catch (e) {
  action('chatreplypane_fetch_failed', { message_id: props.messageId })
}

// The items of an automatically split post that are still on offer, for the "Which would
// you like?" choice. A clearance has its own reply ("Register interest"), so never here.
const splitItems = computed(() =>
  isAutoSplit(message.value)
    ? message.value.bulkitems.filter((i) => i.available !== false)
    : []
)
const chosenItems = ref([])
function toggleItem(item) {
  chosenItems.value = chosenItems.value.includes(item.name)
    ? chosenItems.value.filter((n) => n !== item.name)
    : [...chosenItems.value, item.name]
  stateMachine.replyText.value = withItemChoice(
    stateMachine.replyText.value,
    chosenItems.value
  )
}

const message = computed(() => {
  return messageStore?.byId(props.messageId)
})

// Rippling-out reply gate (#5): the API returns replyeligible === false when the post is
// visible to this viewer but its reach hasn't reached them yet. Gate the composer so no entry
// path shows a reply box whose send the server-side reach check would reject.
const reachBlocked = computed(
  () => message.value?.replyeligible === false && !message.value?.replyrefused
)

// A ban refuses the reply for good: one plain notice, no composer.
const replyRefused = computed(() => message.value?.replyrefused === true)

// When the post is due to reach here, as a sentence. Null when the API sent no
// estimate, in which case the notice falls back to saying only that we'll pass it on.
const reachNotice = computed(() =>
  reachNoticeSentence(
    message.value?.reachesyouat,
    message.value?.reachesyoufully
  )
)

// The reach has stopped expanding without covering this viewer, so the post is not on
// its way at all. Say so, rather than dating an arrival that has already passed ("any
// moment now" about a reach that ended weeks ago, Discourse 9808/797). The reply is
// still held for a moment and released by the finished-reach sweep, so it does go
// straight on.
const reachFinished = computed(() => message.value?.reachfinished === true)

const attachmentCount = computed(() => message.value?.attachments?.length || 0)

// Tapping the post card would normally navigate to the post page; inside the
// reply pane that's pointless (you're already replying), so we open the photo
// zoom modal instead when there's a photo to enlarge.
const showPhotos = ref(false)
function onPostClick() {
  if (attachmentCount.value) {
    showPhotos.value = true
  }
}

// Fetch poster info
watch(
  () => message.value?.fromuser,
  (userId) => {
    if (userId) {
      userStore.fetch(userId)
    }
  },
  { immediate: true }
)

const poster = computed(() => {
  return message.value?.fromuser
    ? userStore?.byId(message.value?.fromuser)
    : null
})

// When the poster was last seen, formatted like the chat header. Keeps the "ago"
// so the chip reads "Last seen 2 hours ago" and copes with forms like
// "a few seconds ago".
const posterLastSeen = computed(() => {
  if (!poster.value?.lastaccess) return null
  return timeago(poster.value.lastaccess)
})

// How quickly the poster typically replies - mirrors the chat header's phrasing.
const replytime = computed(() => {
  const secs = poster.value?.info?.replytime
  if (!secs) return null

  let val
  let unit
  if (secs < 60) {
    val = Math.round(secs)
    unit = 'second'
  } else if (secs < 60 * 60) {
    val = Math.round(secs / 60)
    unit = 'minute'
  } else if (secs < 24 * 60 * 60) {
    val = Math.round(secs / 60 / 60)
    unit = 'hour'
  } else {
    val = Math.round(secs / 60 / 60 / 24)
    unit = 'day'
  }

  return `${val} ${unit}${val === 1 ? '' : 's'}`
})

// Cross-day rippled-in dates for the note under the post card (null when not applicable).
const rippleDates = computed(() =>
  rippledInAreaDates(message.value?.groups, myGroups.value)
)

function fmt(val) {
  const d = dayjs(val)
  return d.year() === dayjs().year()
    ? d.format('D MMM')
    : d.format('D MMM YYYY')
}

// crowMiles feeds the far-away WARNING threshold (logic, deliberately kept
// crow-flies and blur-stable); milesaway is the DISPLAY value and prefers
// road distance from the reach engine.
const crowMiles = computed(() => {
  return milesAway(
    me.value?.lat,
    me.value?.lng,
    message.value?.lat,
    message.value?.lng
  )
})

const roadDist = computed(() => {
  if (message.value?.roadmins != null) {
    // Shipped with the message fetch itself (server-side batched call).
    return { mins: message.value.roadmins, miles: message.value.roadmiles }
  }
  if (!message.value?.lat) {
    return null
  }
  return roadDistance(message.value.lat, message.value.lng).value
})

const milesaway = computed(() => {
  const road = roadDist.value
  if (road?.miles != null) {
    return roadMilesRounded(road.miles)
  }
  return crowMiles.value
})

// The tooltip must describe the number actually shown: road when the engine
// answered, crow-flies otherwise.
const milesIsRoad = computed(() => roadDist.value?.miles != null)

const alreadyAMember = computed(() => {
  let found = false

  if (message.value?.groups) {
    for (const messageGroup of message.value.groups) {
      Object.keys(myGroups.value).forEach((key) => {
        const group = myGroups.value[key]

        if (messageGroup.groupid === group.id) {
          found = true
        }
      })
    }
  }

  return found
})

const replyToUser = computed(() => {
  return message.value?.fromuser
})

// Watch for login state changes to resume authentication flow
watch(me, async (newVal, oldVal) => {
  if (
    !oldVal &&
    newVal &&
    stateMachine.state.value === ReplyState.AUTHENTICATING
  ) {
    try {
      await stateMachine.onLoginSuccess()
    } catch (e) {
      console.error(
        '[ChatReplyPane] onLoginSuccess failed, falling back to COMPOSING:',
        e
      )
    }
  }
})

// Watch for chat button ref becoming available
watch(replyToPostChatButton, (newVal) => {
  if (newVal) {
    stateMachine.setRefs({ chatButton: newVal })
  }
})

// Watch for form ref
watch(form, (newVal) => {
  if (newVal) {
    stateMachine.setRefs({ form: newVal })
  }
})

// Set refs on mount
onMounted(() => {
  // Hide the sticky ad/jobs banner while the overlay is open.
  miscStore.setReplyOverlayOpen(true)

  stateMachine.setRefs({
    form: form.value,
    chatButton: replyToPostChatButton.value,
    emailValidator: emailValidatorRef.value,
  })

  action('chat_reply_pane_viewed', {
    message_id: props.messageId,
    reply_source: replySurfaceForRoute(route),
    message_type: message.value?.type,
    is_logged_in: !!me.value,
  })
})

onUnmounted(() => {
  miscStore.setReplyOverlayOpen(false)
})

// Watch for state machine completion - the ChatButton's openChat already
// navigates to /chats/:id, so we just let the opener know the reply was sent.
watch(
  () => stateMachine.isComplete.value,
  (isComplete) => {
    if (isComplete) {
      emit('sent')
    }
  }
)

// Watch for welcome modal state
watch(
  () => stateMachine.showWelcomeModal.value,
  async (showModal) => {
    if (showModal) {
      await nextTick()
      newUserModal.value?.show()
    }
  }
)

// Optional photo. The uploader hands back a list; we keep one photo.
const addingPhoto = ref(false)
const photoAtts = ref([])

watch(
  photoAtts,
  (atts) => {
    const att = atts?.[atts.length - 1]
    if (att) {
      stateMachine.replyImage.value = { id: att.id, paththumb: att.paththumb }
      stateMachine.startTyping()
      addingPhoto.value = false
      photoAtts.value = []
    }
  },
  { deep: true }
)

function removePhoto() {
  stateMachine.replyImage.value = null
}

// Experiment reply-collect-chips: under the collection box, three buttons that fill it. Read once, and
// only for an Offer, the only post with the box. Control (and the app, which is always control) is unchanged.
const COLLECT_CHIPS = ['This weekend', 'Weekday evenings', 'Any time']
const collectArm = ref(null)
let collectArmRead = false
watch(
  () => message.value?.type,
  (type) => {
    if (type === 'Offer' && !collectArmRead) {
      collectArmRead = true
      collectArm.value = flowArm(FlowName.REPLY, 'reply-collect-chips')
    }
  },
  { immediate: true }
)
const collectChips = computed(() => collectArm.value === 'b')

function pickCollectChip(chip) {
  stateMachine.collectText.value = chip
  // Filled by a button, not typed: clear any "please suggest" error that is showing.
  form.value?.setFieldValue?.('collect', chip)
  form.value?.setFieldError?.('collect', undefined)
}

function validateCollect(value) {
  if (value && value.trim()) {
    return true
  }
  return 'Please suggest some days and times when you could collect.'
}

function validateReply(value) {
  if (!value?.trim()) {
    return 'Please fill out your reply.'
  }

  if (
    message.value?.type === 'Offer' &&
    value &&
    value.length <= 35 &&
    value.toLowerCase().includes('still available')
  ) {
    return (
      "You don't need to ask if things are still available. Just write whatever you " +
      "would have said next - explain why you'd like it and when you could collect."
    )
  }

  return true
}

async function handleSend(callback) {
  // Ensure refs are set before submitting
  stateMachine.setRefs({
    form: form.value,
    chatButton: replyToPostChatButton.value,
    emailValidator: emailValidatorRef.value,
  })

  // The surface the user is committing the reply from (browse, search, message_page,
  // email deep link, ...) - sent to the server as advisory provenance for the rippling
  // reply attribution, and logged with the Loki reply_* events.
  stateMachine.setReplySource(replySurfaceForRoute(route))
  await stateMachine.submit(callback)
}

function handleNewUserModalOk() {
  stateMachine.closeWelcomeModal()
}

function close() {
  emit('close')
}
</script>

<style scoped lang="scss">
$reply-header-green: #61ae24;
$reply-body-bg: #f5f5f5;
$reply-input-bg: #faf9f7;
$reply-border: #cdcdcd;

.reply-overlay {
  position: fixed;
  inset: 0;
  /* Above the sticky ad banner and bottom nav (z 10000 / 1030) but below the
     forced-login modal (.verytop, z 10000 teleported after us). */
  z-index: 9999;
  display: flex;
  background: $color-white;

  /* On larger screens, present as a focused card on a dimmed backdrop. */
  @media (min-width: 992px) {
    background: rgba(0, 0, 0, 0.45);
    align-items: center;
    justify-content: center;
    padding: 24px;
  }
}

.reply-card {
  display: flex;
  flex-direction: column;
  width: 100%;
  height: 100%;
  min-height: 0;
  background: $color-white;
  overflow: hidden;

  @media (min-width: 992px) {
    width: 100%;
    max-width: 640px;
    height: 100%;
    max-height: 780px;
    border-radius: 16px;
    box-shadow: 0 12px 40px rgba(0, 0, 0, 0.28);
  }
}

/* ---- Header ---- */
/* Light profile header, matching the chat page's own header so replying feels
   like a continuation of the same conversation. */
.reply-card__header {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
  padding: 10px 14px;
  background: $color-white;
  color: $color-gray--darker;
  border-bottom: 1px solid $reply-border;
  min-height: 60px;
}

.reply-card__back {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: 40px;
  height: 40px;
  padding: 0;
  border: none;
  border-radius: 50%;
  background: $color-gray--lighter;
  color: $color-gray--darker;
  font-size: 1.1rem;
  cursor: pointer;
  transition: background 0.15s ease;

  &:hover,
  &:focus-visible {
    background: $color-gray--light;
    outline: none;
  }
}

.reply-card__avatar {
  flex-shrink: 0;
}

.reply-card__heading {
  display: flex;
  flex-direction: column;
  gap: 3px;
  /* Take the space between the avatar and the edge, and allow shrinking so a long
     display name ellipsises and the stat chips wrap instead of overflowing. */
  flex: 1 1 auto;
  min-width: 0;
  line-height: 1.25;
}

.reply-card__name-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.reply-card__name {
  font-weight: 700;
  font-size: 1.05rem;
  color: $color-gray--darker;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.reply-card__supporter {
  flex-shrink: 0;
}

.reply-card__stats {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.reply-stat-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  background: $color-gray--lighter;
  font-size: 0.75rem;
  color: $color-gray--darker;
  font-weight: 500;
  border-radius: var(--radius-sm, 0.375rem);

  /* Spelling the labels out costs width, so shrink rather than wrap on phones. */
  @media (max-width: 575.98px) {
    gap: 3px;
    padding: 2px 6px;
    font-size: 0.65rem;
  }
}

.reply-stat-icon {
  font-size: 0.7rem;
  color: $color-green--darker;

  @media (max-width: 575.98px) {
    font-size: 0.6rem;
  }
}

/* ---- Body (chat conversation area) ---- */
.reply-card__body {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: 16px 14px;
  background-color: $reply-body-bg;
  background-image: url('/chat-pattern.svg');
  background-repeat: repeat;
}

/* Body content is left-aligned as a single column so the intro, the post card and
   the rippled-in caption all share one edge (no mix of centred and left-aligned). */
.reply-card__intro {
  margin: 0 0 12px;
  text-align: left;
  font-size: 0.8rem;
  color: $color-gray--dark;
}

.reply-card__incoming {
  display: flex;
  justify-content: flex-start;
  margin-bottom: 8px;
}

.reply-card__post {
  width: 100%;
  max-width: 280px;
  border-radius: 14px;
  overflow: hidden;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.16);
  cursor: default;
}

/* Caption under the card, sharing the body's left edge. Kept to a single line
   (the body is wider than the card, so it doesn't wrap once "First" is dropped). */
.reply-card__ripple {
  margin: 0 0 12px;
  text-align: left;
  white-space: nowrap;
  font-size: 0.72rem;
  color: $color-gray--dark;
}

.reply-card__notice {
  margin-bottom: 10px;
}

/* ---- Composer (chat footer) ---- */
.reply-card__composer {
  display: flex;
  flex-direction: column;
  flex-shrink: 0;
  max-height: 62%;
  padding: 12px 14px calc(12px + env(safe-area-inset-bottom, 0px));
  background: $color-white;
  border-top: 1px solid $reply-border;
}

/* The fields scroll; the error notice and Send row below stay pinned so the
   primary action can't end up below the fold in short windows (e.g. 820x420,
   an email client's embedded browser). */
.composer-scrollable {
  min-height: 0;
  overflow-y: auto;
}

.composer-form {
  display: flex;
  flex-direction: column;
}

.composer-field {
  margin-bottom: 10px;

  &:last-child {
    margin-bottom: 0;
  }
}

.composer-label {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 4px;
  font-weight: 600;
  font-size: 0.85rem;
  color: $color-gray--dark;
}

.composer-label-icon {
  color: $reply-header-green;
}

.composer-input {
  width: 100%;
  border: 1px solid $reply-border;
  border-radius: 8px;
  padding: 10px 12px;
  font-size: 0.95rem;
  background: $reply-input-bg;
  resize: none;
  transition:
    border-color 0.15s ease,
    box-shadow 0.15s ease,
    background 0.15s ease;

  &::placeholder {
    color: $color-gray--normal;
  }

  &:focus {
    outline: none;
    background: $color-white;
    border-color: $reply-header-green;
    box-shadow: 0 0 0 3px rgba(97, 174, 36, 0.16);
  }
}

.collect-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}

.collect-chip {
  border: 1px solid $reply-border;
  border-radius: 999px;
  background: $color-white;
  color: $color-gray--dark;
  padding: 6px 14px;
  font-size: 0.85rem;
  font-weight: 600;
  min-height: 36px;
  // Buttons are nowrap site-wide; let a chip wrap rather than run off a narrow screen.
  white-space: normal !important;

  &:hover {
    border-color: $reply-header-green;
  }

  &--on {
    background: $reply-header-green;
    border-color: $reply-header-green;
    color: $color-white;
  }
}

.composer-error {
  display: block;
  margin-top: 4px;
  color: $color-red;
  font-weight: 700;
  font-size: 0.85rem;
}

.composer-photo {
  display: flex;
  align-items: center;
  gap: 10px;
}

.composer-photo__img {
  width: 64px;
  height: 64px;
  object-fit: cover;
  border-radius: 8px;
  border: 1px solid $reply-border;
}

.composer-photo-add {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
  font-size: 0.85rem;
  text-decoration: none;
}

.composer-hint {
  margin: 8px 0 0;
  font-size: 0.78rem;
  color: $color-gray--dark;

  :deep(p) {
    margin: 0;
    font-size: 0.78rem;
    color: $color-gray--dark;
  }
}

.composer-send {
  display: flex;
  justify-content: flex-end;
  flex-shrink: 0;
  margin-top: 12px;
}

.composer-send-btn {
  min-width: 140px;
}

@media (max-width: 575px) {
  .composer-send-btn {
    width: 100%;
  }
}
</style>
