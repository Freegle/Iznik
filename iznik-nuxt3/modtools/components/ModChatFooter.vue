<template>
  <div class="cont bg-white">
    <div>
      <notice-message v-if="otheruser?.deleted" variant="info" class="mb-2">
        This member has deleted their account, so you can't chat to them.
      </notice-message>
      <div v-else-if="showNotices && noticesToShow" class="d-flex">
        <div class="flex-grow-1">
          <notice-message
            v-if="badratings"
            variant="warning"
            class="clickme"
            data-label="Info"
            @click="showInfo"
          >
            <p>
              <v-icon icon="exclamation-triangle" />&nbsp;This member has a lot
              of thumbs down ratings. That might not be their fault, but please
              make very clear arrangements. If you have a good experience with
              them, give them a thumbs up.
            </p>
            <UserRatings
              v-if="chat.otheruid"
              :id="chat.otheruid"
              :key="'otheruser-' + chat.otheruid"
            />
          </notice-message>
          <notice-message
            v-else-if="expectedreplies"
            variant="warning"
            class="clickme"
            data-label="Info"
            @click="showInfo"
          >
            <v-icon icon="exclamation-triangle" />&nbsp;{{ expectedreplies }}
            still waiting for them to reply on here.
          </notice-message>
          <notice-message v-if="otheruser?.spammer" variant="danger">
            This person has been reported as a spammer or scammer. Please do not
            talk to them and under no circumstances send them any money. Do not
            arrange anything by courier.
          </notice-message>
          <notice-message v-if="thumbsdown" variant="warning">
            <p>
              <v-icon icon="exclamation-triangle" />&nbsp;You previously gave
              this member a thumbs down.
            </p>
          </notice-message>
          <ModComments
            v-if="mod && chat && chat.chattype === 'User2Mod' && otheruser"
            :userid="otheruser.id"
            class="mt-1"
            @editing="editing"
          />
        </div>
        <b-button
          variant="warning"
          class="float-end bg-warning"
          title="Hide warnings"
          data-label="Hide warnings"
          @click="showNotices = false"
        >
          <v-icon icon="times-circle" scale="1.5" />
        </b-button>
      </div>
      <div v-if="!otheruser?.deleted">
        <div v-if="uploading" class="bg-white">
          <OurUploader
            v-model="currentAtts"
            type="ChatMessage"
            start-open
            multiple
          />
        </div>
        <NoticeMessage
          v-if="sendError"
          variant="warning"
          data-test="send-failed"
        >
          {{ sendError }}
        </NoticeMessage>
        <label for="chatmessage" class="visually-hidden">Chat message</label>
        <b-form-textarea
          v-if="enterNewLine && !otheruser?.spammer"
          id="chatmessage"
          ref="chatarea"
          v-model="sendmessage"
          class="h-100"
          placeholder="Type here..."
          enterkeyhint="enter"
          @keydown="typing"
          @keydown.enter="sendOnShortcut"
          @focus="markRead"
        />
        <b-form-textarea
          v-else-if="!otheruser?.spammer"
          id="chatmessage"
          ref="chatarea"
          v-model="sendmessage"
          class="h-100"
          placeholder="Type here..."
          enterkeyhint="send"
          autocapitalize="none"
          @keydown="typing"
          @keydown.enter="sendOnShortcut"
          @keydown.enter.exact.prevent
          @keyup.enter.exact="sendOnEnter"
          @keydown.enter.shift.exact.prevent="newline"
          @keydown.alt.shift.enter.exact.prevent="newline"
          @focus="markRead"
        />
        <Dropdown
          v-if="showSuggested"
          placement="top"
          :shown="showSuggested"
          :triggers="[]"
          :auto-hide="false"
          class="position-absolute"
          :style="
            caretPosition
              ? {
                  top: `${caretPosition.top}px`,
                  left: `${caretPosition.left}px`,
                }
              : {}
          "
        >
          <template #popper>
            <div
              style="cursor: pointer"
              class="px-2 py-2"
              @mousedown="applySuggestedAddress()"
            >
              {{ suggestedAddress?.address?.singleline }}
            </div>
          </template>
        </Dropdown>
      </div>
    </div>
    <div
      v-if="!otheruser?.spammer && !otheruser?.deleted"
      class="bg-white pt-1 pb-1"
    >
      <div class="d-none d-lg-block">
        <span v-if="chat && chat.chattype === 'User2User' && otheruser">
          <b-button
            v-b-tooltip="'Promise an item to this member'"
            variant="secondary"
            class="ms-1 me-2"
            data-label="Promise"
            @click="promise(null)"
          >
            <v-icon icon="handshake" class="fa-fw" />&nbsp;Promise
          </b-button>
          <b-button
            v-b-tooltip="'Send your address'"
            variant="secondary"
            class="me-2"
            data-label="Send address"
            @click="addressBook"
          >
            <v-icon icon="address-book" class="fa-fw" />&nbsp;Address
          </b-button>
          <b-button
            v-if="!tooSoonToNudge"
            v-b-tooltip="'Waiting for a reply?  Nudge this member.'"
            variant="secondary"
            class="me-2"
            data-label="Nudge"
            @click="nudge"
          >
            <v-icon icon="bell" class="fa-fw" />&nbsp;Nudge
          </b-button>
          <div
            v-if="tooSoonToNudge"
            v-b-tooltip="
              'You need to wait a day since the last message before nudging.'
            "
            class="d-inline"
          >
            <b-button
              variant="secondary"
              class="me-2"
              data-label="Nudge too soon"
              @click="nudgeTooSoon"
            >
              <v-icon icon="bell" class="fa-fw" />&nbsp;Nudge
            </b-button>
          </div>
        </span>
        <span v-if="chat && chat.chattype === 'User2Mod'">
          <b-button
            v-if="mod"
            variant="secondary"
            data-label="Spammer"
            @click="spamReport"
          >
            <v-icon icon="ban" /> Spammer
          </b-button>
          <external-link
            v-if="chat && chat.chattype === 'User2Mod' && mod"
            href="https://discourse.ilovefreegle.org/c/central"
            class="nocolor btn btn-secondary"
          >
            <v-icon icon="question-circle" /> Central
          </external-link>
          <b-button
            v-if="chat && chat.chattype === 'User2Mod' && mod"
            v-b-tooltip.hover.top
            title="Ask Support for help"
            variant="secondary"
            data-label="Refer to support"
            @click="confirmReferToSupport"
          >
            <v-icon icon="question-circle" /> Refer to Support
          </b-button>
          <b-button
            v-if="chat && chat.chattype === 'User2Mod' && mod"
            v-b-tooltip.hover.top
            title="Add a note for this member, and optionally alert other groups"
            variant="secondary"
            data-label="Add a note"
            @click="addAComment"
          >
            <v-icon icon="tag" /> Add note
          </b-button>
        </span>
        <SpinButton
          size="md"
          variant="primary"
          class="float-end ms-2 me-2"
          :button-title="sending ? 'Sending...' : 'Send'"
          label="Send"
          icon-name="angle-double-right"
          done-icon=""
          iconlast
          data-label="Send"
          @handle="send"
        />
        <b-button
          v-b-tooltip="'Upload a photo'"
          variant="secondary"
          class="float-end"
          data-label="Photo"
          @click="photoAdd"
        >
          <v-icon icon="camera" />
          Photo
        </b-button>
      </div>
      <div class="d-flex d-lg-none justify-content-between align-middle">
        <div
          v-if="chat && chat.chattype === 'User2User' && otheruser"
          class="ms-1 me-2"
          data-label="Promise"
          @click="promise(null)"
        >
          <v-icon
            scale="2"
            icon="handshake"
            class="fa-mob"
            :class="{ shrink: shrink }"
          />
          <div class="mobtext text--smallest">Promise</div>
        </div>
        <div
          v-if="chat && chat.chattype === 'User2User' && otheruser"
          disabled
          class="me-2"
          data-label="Send address"
          @click="addressBook"
        >
          <v-icon
            scale="3"
            icon="address-book"
            class="fa-mob"
            :class="{ shrink: shrink }"
          />
          <div class="mobtext text--smallest">Address</div>
        </div>
        <div
          v-if="chat && chat.chattype === 'User2Mod' && mod"
          class="me-2"
          data-label="Spammer"
          @click="spamReport"
        >
          <v-icon
            scale="2"
            icon="ban"
            class="fa-mob"
            :class="{ shrink: shrink }"
          />
          <div class="mobtext text--smallest">Spammer</div>
        </div>
        <external-link
          v-if="chat && chat.chattype === 'User2Mod' && mod"
          href="https://discourse.ilovefreegle.org/c/central"
          class="nocolor me-2"
        >
          <v-icon
            scale="2"
            icon="question-circle"
            class="fa-mob"
            :class="{ shrink: shrink }"
          />
          <div class="mobtext text--smallest">Central</div>
        </external-link>
        <div
          v-if="chat && chat.chattype === 'User2Mod' && mod"
          class="me-2"
          data-label="Refer to support"
          @click="confirmReferToSupport"
        >
          <v-icon
            scale="2"
            icon="question-circle"
            class="fa-mob"
            :class="{ shrink: shrink }"
          />
          <div class="mobtext text--smallest">Support</div>
        </div>
        <div
          v-if="chat && chat.chattype === 'User2Mod' && mod"
          class="me-2"
          data-label="Add a note"
          @click="addAComment"
        >
          <v-icon
            scale="2"
            icon="tag"
            class="fa-mob"
            :class="{ shrink: shrink }"
          />
          <div class="mobtext text--smallest">Add note</div>
        </div>
        <div
          v-if="
            chat &&
            chat.chattype === 'User2User' &&
            otheruser &&
            !tooSoonToNudge
          "
          class="me-2"
          data-label="Nudge"
          @click="nudge"
        >
          <v-icon
            scale="2"
            icon="bell"
            class="fa-mob"
            :class="{ shrink: shrink }"
          />
          <div class="mobtext text--smallest">Nudge</div>
        </div>
        <div
          v-if="
            chat && chat.chattype === 'User2User' && otheruser && tooSoonToNudge
          "
          class="me-2"
          data-label="Nudge too soon"
          @click="nudgeTooSoon"
        >
          <v-icon
            scale="2"
            icon="bell"
            class="fa-mob"
            :class="{ shrink: shrink }"
          />
          <div class="mobtext text--smallest">Nudge</div>
        </div>
        <div class="" data-label="Photo" @click="photoAdd">
          <v-icon
            scale="2"
            icon="camera"
            class="fa-mob"
            :class="{ shrink: shrink }"
          />
          <div class="mobtext text--smallest">Photo</div>
        </div>
        <SpinButton
          variant="primary"
          size="md"
          label="Send"
          icon-name="angle-double-right"
          :class="{ shrink: shrink }"
          done-icon=""
          iconlast
          data-label="Send"
          @handle="send"
        />
      </div>
    </div>
    <PromiseModal
      v-if="showPromise"
      :messages="ouroffers"
      :selected-message="likelymsg ? likelymsg : 0"
      :users="otheruser ? [otheruser] : []"
      :selected-user="otheruser ? otheruser.id : null"
      :maybe="showPromiseMaybe"
      @hide="fetchMessages"
      @hidden="showPromise = false"
    />
    <ProfileModal
      v-if="showProfileModal && otheruser"
      :id="otheruser ? otheruser.id : null"
      @hidden="showProfileModal = false"
    />
    <AddressModal
      v-if="showAddress"
      :choose="true"
      t-o-d-o
      @chosen="sendAddress"
      @hidden="showAddress = false"
    />
    <ChatRSVPModal
      v-if="RSVP"
      :id="id"
      ref="rsvp"
      :user="otheruser"
      @hidden="RSVP = false"
    />
    <NudgeTooSoonWarningModal
      v-if="showNudgeTooSoonWarningModal"
      @confirm="doNudge"
      @hidden="showNudgeTooSoonWarningModal = false"
    />
    <NudgeWarningModal
      v-if="showNudgeWarningModal"
      @confirm="doNudge"
      @hidden="showNudgeWarningModal = false"
    />
    <MicroVolunteering v-if="showMicrovolunteering" />
    <NoticeMessage
      v-if="referResult === 'sent'"
      variant="info"
      class="mt-1"
      data-test="refer-sent"
    >
      Referred to Support. They will look at the chat and reply by email to your
      community's volunteers address, which arrives in ModTools Chats.
    </NoticeMessage>
    <NoticeMessage
      v-else-if="referResult === 'failed'"
      variant="danger"
      class="mt-1"
      data-test="refer-failed"
    >
      Sorry, that didn't work. Please email support@ilovefreegle.org with a link
      to this chat instead.
    </NoticeMessage>
    <ConfirmModal
      v-if="showConfirmModal"
      title="Refer this chat to Support?"
      @confirm="referToSupport"
      @hidden="showConfirmModal = false"
    >
      <p>
        The Support volunteers will have a look at the chat. They reply by email
        to your community's volunteers address.
      </p>
      <label for="refer-reason" class="form-label">
        What do you need help with? (optional)
      </label>
      <b-form-textarea
        id="refer-reason"
        v-model="referReason"
        rows="3"
        maxlength="2000"
        autocapitalize="none"
        data-test="refer-reason"
      />
    </ConfirmModal>
    <ModSpammerReport
      v-if="showSpamModal && chat.user1"
      :userid="chat.user1"
      @hidden="showSpamModal = false"
    />
    <ModCommentAddModal
      v-if="showAddCommentModal && chat.user1"
      :userid="chat.user1"
      :groupid="chat.groupid || chat.group?.id || 0"
      @hidden="showAddCommentModal = false"
    />
  </div>
</template>
<script setup>
import {
  ref,
  computed,
  watch,
  onMounted,
  onBeforeUnmount,
  nextTick,
  defineAsyncComponent,
} from 'vue'
import getCaretCoordinates from 'textarea-caret'
import { Dropdown } from 'floating-vue'
import { storeToRefs } from 'pinia'
import { TYPING_TIME_INVERVAL } from '~/constants'
import SpinButton from '~/components/SpinButton'
import { setupChatMT } from '~/modtools/composables/useChatMT'
import { useMiscStore } from '~/stores/misc'
import { fetchOurOffers } from '~/composables/useThrottle'
import { useAuthStore } from '~/stores/auth'
import { useAddressStore } from '~/stores/address'
import { useChatDraftStore } from '~/stores/chatdraft'
import { untwem } from '~/composables/useTwem'
import 'floating-vue/dist/style.css'
import Api from '~/api'
import { useMe } from '~/composables/useMe'
import { isSendShortcut } from '~/composables/chatSendShortcut'
import { createAttachmentSender } from '~/composables/chatAttachmentSender'
import { useUserStore } from '~/stores/user'
import { useNuxtApp } from '#app'
const { $api } = useNuxtApp()

// Define props
const props = defineProps({
  id: { type: Number, required: true },
})

// Define emits
const emit = defineEmits(['typing', 'scrollbottom'])

// Don't use dynamic imports because it stops us being able to scroll to the bottom after render.
const OurUploader = defineAsyncComponent(
  () => import('~/components/OurUploader')
)
const UserRatings = defineAsyncComponent(
  () => import('~/components/UserRatings')
)
const PromiseModal = defineAsyncComponent(
  () => import('~/components/PromiseModal')
)
const ProfileModal = defineAsyncComponent(
  () => import('~/components/ProfileModal')
)
const AddressModal = defineAsyncComponent(
  () => import('~/components/AddressModal')
)
const NoticeMessage = defineAsyncComponent(
  () => import('~/components/NoticeMessage')
)
const ChatRSVPModal = defineAsyncComponent(
  () => import('~/components/ChatRSVPModal')
)
const NudgeWarningModal = defineAsyncComponent(
  () => import('~/components/NudgeWarningModal')
)
const NudgeTooSoonWarningModal = defineAsyncComponent(
  () => import('~/components/NudgeTooSoonWarningModal')
)
const MicroVolunteering = defineAsyncComponent(
  () => import('~/components/MicroVolunteering')
)
const ModComments = defineAsyncComponent(
  () => import('~/modtools/components/ModComments')
)
const ModSpammerReport = defineAsyncComponent(
  () => import('~/modtools/components/ModSpammerReport')
)
const ModCommentAddModal = defineAsyncComponent(
  () => import('~/modtools/components/ModCommentAddModal')
)
const ConfirmModal = defineAsyncComponent(
  () => import('~/components/ConfirmModal')
)

const { me, myid, mod } = useMe()

// Setup stores
const authStore = useAuthStore()
const miscStore = useMiscStore()
const addressStore = useAddressStore()
const userStore = useUserStore()
const chatDraftStore = useChatDraftStore()

// Setup chat data using MT-specific composable. setupChatMT() is synchronous and must NOT
// be awaited: a top-level await in <script setup> makes Vue treat setup as async and
// silently detaches watch()/onBeforeUnmount() registered afterwards (they never fire),
// which would break the compose-draft flush-on-switch below. Mirrors the same fix in the
// Freegle ChatFooter (topic 9884).
const { chat, otheruser, tooSoonToNudge, chatStore, chatmessages } =
  setupChatMT(props.id)

// Extract writable state from store
const { lastTyping } = storeToRefs(miscStore)

// Refs (former data properties)
const sending = ref(false)
const sendError = ref(null)
const uploading = ref(false)
const showMicrovolunteering = ref(false)
const showNotices = ref(true)
const dontHideNotices = ref(false)
const showPromise = ref(false)
const showPromiseMaybe = ref(false)
const showProfileModal = ref(false)
const showAddress = ref(false)
const sendmessage = ref(null)
// Composing-draft persistence: how long after the last keystroke the draft is saved.
const DRAFT_SAVE_DEBOUNCE = 500
let draftSaveTimer = null
const RSVP = ref(false)
const likelymsg = ref(null)
const ouroffers = ref([])
const showNudgeTooSoonWarningModal = ref(false)
const showNudgeWarningModal = ref(false)
const hideSuggestedAddress = ref(false)
const caretPosition = ref({ top: 0, left: 0 })
const currentAtts = ref([])
const chatarea = ref(null)
const rsvp = ref(null)
const showSpamModal = ref(false)
const showConfirmModal = ref(false)
const showAddCommentModal = ref(false)

if (chat.value?.user1) {
  await userStore.fetch(chat.value.user1)
}

// Computed properties
const shrink = computed(() => {
  return sendmessage.value?.length > 120
})

const height = computed(() => {
  // Bootstrap Vue Next doesn't yet have autoresizing.
  const heightValue = Math.min(6, Math.round(sendmessage.value?.length / 60))
  return heightValue + 6 + 'rem'
})

const noticesToShow = computed(() => {
  return (
    badratings.value ||
    expectedreplies.value ||
    otheruser.value?.spammer ||
    otheruser.value?.deleted ||
    thumbsdown.value ||
    (otheruser.value &&
      otheruser.value.comments &&
      otheruser.value.comments.length)
  )
})

const thumbsdown = computed(() => {
  return otheruser.value?.info?.ratings?.Mine === 'Down'
})

const badratings = computed(() => {
  let ret = false

  if (
    otheruser.value?.info?.ratings &&
    otheruser.value.info.ratings.Down > 2 &&
    otheruser.value.info.ratings.Down * 2 > otheruser.value.info.ratings.Up
  ) {
    ret = true
  }

  return ret
})

const enterNewLine = computed({
  get() {
    // MT: Use MT-specific setting
    return !miscStore?.get('enternewlinemt')
  },
  set: async (newVal) => {
    const settings = me.value.settings
    settings.enterNewLine = newVal

    await authStore.saveAndGet({
      settings,
    })
  },
})

const expectedreplies = computed(() => {
  const count = otheruser.value?.expectedreplies
  if (count) {
    return count === 1 ? '1 freegler is' : `${count} freeglers are`
  }

  return null
})

const possibleAddresses = computed(() => {
  const seen = {}
  const ret = []

  Object.values(addressStore.properties).forEach((p) => {
    if (!seen[p.singleline]) {
      ret.push(p)
      seen[p.singleline] = true
    }
  })

  ret.sort((a, b) => {
    return a.singleline.localeCompare(b.singleline)
  })

  return ret
})

const suggestedAddress = computed(() => {
  let ret = null
  let bestMatch = 0
  let bestAddr = null

  const sendMessageLength = sendmessage.value?.length
  const possibleAddressesLength = possibleAddresses.value?.length
  const sendLower = sendmessage.value?.toLowerCase()

  if (sendMessageLength >= 3 && possibleAddressesLength) {
    // Scan through the possible addresses, looking for the longest prefix of the address which appears as a
    // suffix of the typed message. This finds when they're typing a possibly matching address.
    for (let i = 0; i < possibleAddressesLength; i++) {
      const addr = possibleAddresses.value[i].singleline.toLowerCase()

      for (let j = 1; j <= addr.length; j++) {
        const prefix = addr.substring(0, j)
        const suffix = sendLower.substring(sendLower.length - j)

        if (prefix === suffix && prefix.length > bestMatch) {
          bestMatch = prefix.length
          bestAddr = possibleAddresses.value[i]
        }
      }
    }
  }

  if (bestMatch >= 3) {
    ret = {
      address: bestAddr,
      matchedLength: bestMatch,
    }
  }

  return ret
})

const showSuggested = computed(() => {
  return !hideSuggestedAddress.value && suggestedAddress.value !== null
})

// Methods
const editing = () => {
  dontHideNotices.value = true
}

const updateCaretPosition = () => {
  const textarea = chatarea.value.$el
  const caretCoords = getCaretCoordinates(textarea, textarea.selectionEnd)
  const textareaPosition = textarea.getBoundingClientRect()
  caretPosition.value = {
    top: caretCoords.top + textareaPosition.top,
    left: caretCoords.left + textareaPosition.left,
  }
}

const applySuggestedAddress = async () => {
  const matchedLength = suggestedAddress.value.matchedLength
  const suggestedAddressText = suggestedAddress.value.address.singleline
  // No need to apply suggestion if length of match and address are equal
  if (matchedLength === suggestedAddressText.length) {
    return
  }
  sendmessage.value =
    sendmessage.value.substring(0, sendmessage.value.length - matchedLength) +
    suggestedAddress.value.address.singleline +
    ' '
  hideSuggestedAddress.value = true
  api.bandit.chosen({
    uid: 'SuggestedAddress',
    variant: 'chosen',
  })
  await nextTick()
  const el = chatarea.value?.$el

  if (el) {
    setTimeout(() => {
      // Focus at end of text.
      el.focus()
      el.selectionStart = sendmessage.value.length
    }, 100)
  }
}

const _updateAfterSend = async () => {
  sending.value = false

  // Mark read immediately — the mod has clearly seen this chat.
  // This optimistically clears the unread badge without waiting for API.
  await chatStore.markRead(props.id)

  // Force-fetch messages to pick up the newly sent one. The force flag
  // bypasses the length check in the store — without it, a race between
  // the fire-and-forget fetch in send() and this fetch can result in
  // both returning stale data, with the length check preventing update.
  await chatStore.fetchMessages(props.id, true)
  emit('scrollbottom')

  // We also want to trigger an update in the chat list.
  await chatStore.fetchChat(props.id)
}

const markRead = async () => {
  await chatStore.markRead(props.id)
  _updateAfterSend()
}

const doNudge = async () => {
  await chatStore.nudge(props.id)
  _updateAfterSend()
}

const nudge = () => {
  showNudgeWarningModal.value = true
}

const nudgeTooSoon = () => {
  showNudgeTooSoonWarningModal.value = true
}

const newline = () => {
  const p = chatarea.value.selectionStart
  if (p) {
    sendmessage.value =
      sendmessage.value.substring(0, p) + '\n' + sendmessage.value.substring(p)
    nextTick(() => {
      chatarea.value.selectionStart = p + 1
      chatarea.value.selectionEnd = p + 1
    })
  } else {
    sendmessage.value += '\n'
  }
}

const addressBook = async () => {
  await addressStore.fetch()
  showAddress.value = true
}

const photoAdd = () => {
  // Flag that we're uploading. This will trigger the render of the filepond instance and subsequently the
  // processed callback below.
  uploading.value = true
}

const promise = (date, maybe) => {
  // Show the modal first, as eye candy.
  showPromiseMaybe.value = !!maybe
  showPromise.value = !maybe

  nextTick(async () => {
    ouroffers.value = await fetchOurOffers()

    // Find the last message referenced in this chat, if any. That's the most likely one you'd want to promise,
    // so it should be the default.
    likelymsg.value = 0

    for (const msg of chatmessages.value) {
      if (msg.type === 'Interested' && msg.refmsgid) {
        // Check that it's still in our list of messages
        for (const ours of ouroffers.value) {
          if (
            ours.id === msg.refmsgid &&
            !ours.promised &&
            (!ours.outcomes || ours.outcomes.length === 0)
          ) {
            likelymsg.value = msg.refmsgid
            showPromise.value = true
          }
        }
      }
    }
  })
}

const showInfo = () => {
  showProfileModal.value = true
}

const sendOnEnter = () => {
  send()
}

const sendOnShortcut = (e) => {
  if (isSendShortcut(e)) {
    e.preventDefault()
    send()
  }
}

const send = async (callback) => {
  if (!sending.value) {
    let msg = sendmessage.value

    if (msg) {
      sending.value = true

      // If the current last message in this chat is an "interested" from the other party, then we're going to ask
      // if they expect a reply.
      const needRSVP =
        chatmessages.value.length &&
        chatmessages.value[chatmessages.value.length - 1].type ===
          'Interested' &&
        chatmessages.value[chatmessages.value.length - 1].userid !==
          myid.value &&
        chat.value.chattype === 'User2User'

      // Encode up any emojis.
      msg = untwem(msg)

      // Send it. As in ChatFooter: a failed send must not throw to the global
      // error.vue page and must not leave the SpinButton hanging — catch it,
      // keep the typed text so they don't lose it, and explain inline instead.
      try {
        sendError.value = null
        await chatStore.send(props.id, msg)
      } catch (e) {
        sending.value = false
        const status = e?.response?.status
        if (status === 404) {
          sendError.value =
            "Sorry, this chat is no longer available, so your message couldn't be sent."
        } else {
          sendError.value =
            "Sorry, your message couldn't be sent just now. Please try again."
        }
        if (typeof callback === 'function') {
          callback()
        }
        return
      }

      // Clear the message now it's sent - and drop the saved draft so it can't be restored.
      sendmessage.value = ''
      if (draftSaveTimer) clearTimeout(draftSaveTimer)
      chatDraftStore.clearDraft(props.id)

      await _updateAfterSend()

      if (needRSVP) {
        RSVP.value = true
      } else {
        // We've sent a message. This would be a good time to do some microvolunteering.
        showMicrovolunteering.value = true
      }
    }
  }

  if (typeof callback === 'function') {
    // For the send-on-enter case we are passed the native event, whereas for SpinButton we are passed a callback.
    callback()
  }
}

const fetchMessages = async () => {
  await chatStore.fetchMessages(props.id)
}

const sendAddress = async (id) => {
  await chatStore.send(props.id, null, id)
  await _updateAfterSend()

  // If we've sent an address to someone who has recently replied to an offer, then it's quite likely that we
  // are promising the item to them. Pop up a modified Promise modal to make it easy to do that.
  promise(null, true)
}

const typing = async () => {
  const now = new Date().getTime()

  if (!lastTyping.value || now - lastTyping.value > TYPING_TIME_INVERVAL) {
    // Let the server know that we are typing, no more frequently than every 10 seconds.
    await chatStore.typing(props.id)
    lastTyping.value = now
  }
}

// MT-specific methods
const spamReport = () => {
  showSpamModal.value = true
}
// 'sent' or 'failed' after a referral, so the moderator knows whether Support will see it.
// Nothing was shown before, and a refused request looked exactly like a sent one.
const referResult = ref(null)
const referReason = ref('')
const referToSupport = async () => {
  referResult.value = null
  try {
    await $api.chat.referToSupport(
      props.id,
      referReason.value.trim().slice(0, 2000)
    )
    referReason.value = ''
    referResult.value = 'sent'
  } catch (e) {
    referResult.value = 'failed'
  }
}
const confirmReferToSupport = () => {
  showConfirmModal.value = true
}
const addAComment = () => {
  showAddCommentModal.value = true
}

// Watch for changes
watch(
  suggestedAddress,
  async (newVal) => {
    if (newVal?.address?.singleline?.length !== newVal?.matchedLength) {
      hideSuggestedAddress.value = false
      await nextTick()
      updateCaretPosition()
    }
  },
  { deep: true }
)

watch(sendmessage, (newVal, oldVal) => {
  // This will result in the chat header shrinking once you start typing, to give more room, and then
  // expanding back again if you delete everything. Only emit the event when the state changes.
  if ((newVal && !oldVal) || (!newVal && oldVal)) {
    emit('typing', newVal?.length)
  }

  // Persist the typed-but-unsent text (debounced) so switching to another chat - or reloading -
  // doesn't lose it. Cleared on a successful send and when the box is emptied.
  if (draftSaveTimer) clearTimeout(draftSaveTimer)
  draftSaveTimer = setTimeout(() => {
    chatDraftStore.saveDraft(props.id, sendmessage.value)
  }, DRAFT_SAVE_DEBOUNCE)
})

// Restore this chat's saved draft into the compose box. On an in-place id change, save the
// previous chat's draft first so switching never loses text. Only fills an empty box, never
// clobbering live typing.
watch(
  () => props.id,
  (newId, oldId) => {
    if (oldId && oldId !== newId) {
      chatDraftStore.saveDraft(oldId, sendmessage.value)
    }
    const saved = chatDraftStore.getDraft(newId)
    if (saved && !sendmessage.value) {
      sendmessage.value = saved
    }
  },
  { immediate: true }
)

// A draft typed just before switching may still be sitting in the debounce timer when this
// component is torn down on the switch - flush it so nothing is lost.
onBeforeUnmount(() => {
  if (draftSaveTimer) clearTimeout(draftSaveTimer)
  chatDraftStore.saveDraft(props.id, sendmessage.value)
})

watch(
  () => me.value,
  async (newVal) => {
    if (newVal?.settings?.mylocation?.id) {
      // We know our postcode. This will usually be the case if we've posted.
      //
      // Fetch the addresses in that postcode - we can then spot them when people type and suggest
      // them.
      await addressStore.fetchProperties(newVal?.settings?.mylocation?.id)
    }
  },
  { immediate: true }
)

const runtimeConfig = useRuntimeConfig()
const api = Api(runtimeConfig)

watch(showSuggested, (newVal) => {
  if (newVal) {
    api.bandit.shown({
      uid: 'SuggestedAddress',
      variant: 'chosen',
    })
    api.bandit.shown({
      uid: 'SuggestedAddress',
      variant: 'cancel',
    })
  }
})

// Each uploaded image is sent once, however many times the list changes while the
// uploader is adding to it (see composables/chatAttachmentSender.js).
const sendNewAttachments = createAttachmentSender((imageid) =>
  chatStore.send(props.id, null, null, imageid)
)

watch(
  currentAtts,
  async (newVal) => {
    const sends = sendNewAttachments(newVal)
    if (sends.length) {
      sending.value = true

      console.log('Upload photos', JSON.stringify(newVal))

      await Promise.all(sends)

      await _updateAfterSend()
      sending.value = false
      uploading.value = false
      currentAtts.value = []
    }
  },
  { deep: true }
)

// Lifecycle hooks
onMounted(() => {
  setTimeout(() => {
    if (!dontHideNotices.value) {
      showNotices.value = false
    }
  }, 30000)
})
</script>
<style scoped lang="scss">
@import 'assets/css/_color-vars.scss';

.mobtext {
  text-align: center !important;
}

.fa-mob {
  height: 2rem;
  width: 100%;
}

.shrink {
  height: 0.8rem;
}

.nocolor {
  color: initial;
}

.cont {
  display: grid;
  grid-template-columns: auto;
  grid-auto-rows: max-content;
}

.btn-warning {
  background-color: $color-yellow-1 !important;
  color: black !important;
  border: 0;
}

.maxheight {
  max-height: 33vh;
}

:deep(textarea) {
  transition: height 1s;

  height: v-bind(height) !important;
}
</style>
