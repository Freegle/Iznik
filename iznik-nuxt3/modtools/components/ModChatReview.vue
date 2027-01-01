<template>
  <div v-if="message" data-ux-label="Chat review">
    <b-card no-body>
      <b-card-header>
        <div class="d-flex justify-content-between flex-wrap">
          <div class="d-flex justify-content-start flex-wrap">
            <ModChatReviewUser
              :userid="
                message.fromuserid || message.fromuser?.id || message.userid
              "
              class="me-2"
              tag="From: "
              :groupid="
                message.groupidfrom ||
                message.groupfrom?.id ||
                message.groupid ||
                message.group?.id ||
                0
              "
              @reload="reload"
            />
            <v-icon
              icon="arrow-circle-right"
              scale="2"
              class="mt-1 text-info"
            />
            <ModChatReviewUser
              v-if="message.touserid || message.touser"
              :userid="message.touserid || message.touser?.id"
              class="ms-2"
              tag="To: "
              :groupid="
                message.groupid ||
                message.group?.id ||
                message.groupidfrom ||
                message.groupfrom?.id ||
                0
              "
              @reload="reload"
            />
            <span
              v-else-if="chatroomName"
              class="ms-2 align-self-center"
              data-testid="user2mod-to"
            >
              <strong>To: </strong>{{ chatroomName }} Volunteers
            </span>
          </div>
          <div v-if="message.bymailid || message.msgid">
            <b-button variant="white" class="ms-2" @click="showOriginal = true">
              <v-icon icon="info-circle" /> View original email
            </b-button>
          </div>
        </div>
      </b-card-header>
      <b-card-body>
        <NoticeMessage v-if="message.reviewreason" class="mb-2">
          This is here because: {{ reviewreason }}
        </NoticeMessage>
        <NoticeMessage v-if="message.held" class="mb-2" variant="warning">
          <span v-if="me.id === message.held.id">
            You held this {{ timeago(message.held.timestamp) }}. Others can't
            release it or act on it.
          </span>
          <span v-else>
            Held by
            <strong>
              <ExternalLink :href="'mailto:' + message.held.email">{{
                message.held.name
              }}</ExternalLink>
            </strong>
            {{ timeago(message.held.timestamp) }}. Please check with them if you
            think it should be released.
          </span>
        </NoticeMessage>
        <!-- Rippling reply-hold. Four outcomes a mod must be able to tell apart; before this
             only "held now" was visible, so a hold that had already released left no trace and
             its delay looked like a mail fault, while taken-gone/dropped wrongly read as
             "still on its way". -->
        <NoticeMessage
          v-if="ripplingHoldState === 'held'"
          class="mb-2"
          variant="warning"
          data-testid="rippling-held-notice"
        >
          <v-icon icon="pause-circle" class="me-1" />
          Held: rippling out - this reply arrived before the post's reach grew
          to cover the sender's location<span v-if="ripplingHeldFor"
            >, and has been waiting {{ ripplingHeldFor }}</span
          >. It will be delivered automatically once the reach expands far
          enough.
        </NoticeMessage>
        <NoticeMessage
          v-else-if="ripplingHoldState === 'released'"
          class="mb-2"
          variant="warning"
          data-testid="rippling-delayed-notice"
        >
          <v-icon icon="clock" class="me-1" />
          Held as too far for: {{ ripplingHeldFor }}. The sender was outside the
          post's reach when they replied, so rippling out held the reply for
          that long before delivering it. The recipient saw nothing in the
          meantime and the sender had no answer - so each may believe the other
          ignored them.
        </NoticeMessage>
        <!-- Terminal, never delivered. In practice this is always 'taken-gone':
             nothing in the codebase writes 'dropped', and production has never
             recorded one (0 rows since the table began, against ~9,800 released
             and ~3,200 taken-gone). The generic wording is kept as a safety net
             for a status we do not produce, rather than inventing a story for it. -->
        <NoticeMessage
          v-else-if="ripplingHoldState === 'undelivered'"
          class="mb-2"
          variant="danger"
          data-testid="rippling-undelivered-notice"
        >
          <v-icon icon="ban" class="me-1" />
          <span v-if="message.ripplinghold?.status === 'taken-gone'">
            Never reached the recipient: held as too far for
            {{ ripplingHeldFor }}, and in that time the item was taken by
            someone else, so the reply was dropped undelivered.
          </span>
          <span v-else>
            Never reached the recipient: held as too far for
            {{ ripplingHeldFor }}, then ended without being delivered.
          </span>
        </NoticeMessage>
        <NoticeMessage
          v-if="message.processingfailreason"
          class="mb-2"
          variant="danger"
          data-testid="processing-suppressed-notice"
        >
          <v-icon icon="ban" class="me-1" />
          <span v-if="message.processingfailreason === 'BannedInCommonGroups'">
            Not delivered: the sender is banned on every community they and the
            recipient share, so this never reached them and never will.
          </span>
          <span v-else-if="message.processingfailreason === 'BannedFromPost'">
            Not delivered: the sender is banned from a community this post is
            on, and belongs to no other community it is on.
          </span>
          <span v-else-if="message.processingfailreason === 'Spammer'">
            Not delivered: the sender was flagged as a spammer when this was
            processed, so it never reached the recipient.
          </span>
          <span v-else-if="message.processingfailreason === 'ReplyWithdrawn'">
            Not delivered: Freegle asked the sender whether they still wanted an
            item that looked damaged or too big to carry, and they said no.
          </span>
          <span
            v-else-if="message.processingfailreason === 'ReplyNotConfirmed'"
          >
            Not delivered: Freegle asked the sender whether they still wanted an
            item that looked damaged or too big to carry, and they never
            answered.
          </span>
          <span v-else-if="message.processingfailreason === 'ReplyPostGone'">
            Not delivered: Freegle asked the sender whether they still wanted an
            item that looked damaged or too big to carry, and the item went
            before this was sent on.
          </span>
          <span v-else>
            Not delivered ({{ message.processingfailreason }}) - this never
            reached the recipient.
          </span>
        </NoticeMessage>
        <div class="rounded bg-white p-2 fw-bold border border-warning mb-2">
          <ChatMessage
            :id="message.id"
            :chatid="message.chatid"
            :pov="chatPov"
            last
            highlight-emails
            is-m-t
          />

          <!-- OLD ChatMessage :chatid="message.chatroom.id" :chatmessage="message" :otheruser="message.fromuser" last highlight-emails :id="message.id" /-->
          <!-- :chatusers="chatusers" -->
        </div>
        <ModSpammer
          v-if="message.touser?.spammer"
          :userid="message.touser?.id"
        />
        <div class="d-flex justify-content-between flex-wrap">
          <span>
            {{ timeago(message.date) }}
          </span>
          <span v-if="message.widerchatreview" class="text-danger">
            <v-icon icon="info-circle" class="me-1" />
            <em>Quicker Chat Review</em>
          </span>
          <span v-if="message.group">
            <v-icon icon="info-circle" /> {{ message.touser?.displayname }} is
            on
            {{ message.group.namedisplay }}
            <span v-if="!message.widerchatreview">
              which you mod.
              <b-button
                :to="
                  '/members/approved/' +
                  message.group.id +
                  '/' +
                  message.touser?.id
                "
                variant="link"
                class="p-0 border-0 align-top"
              >
                Go to membership
              </b-button>
            </span>
          </span>
          <!-- Which community the POST is on. The line above says why you can
               act (the other member is on a group you mod), which is a
               different thing - a mod of many communities was having to open
               each chat to work out whether the post was theirs to handle. -->
          <span v-if="message.refmsggroups?.length">
            <v-icon icon="signpost-2" /> Post is on
            {{ postGroupNames(message) }}
            <a
              v-if="hiddenPostGroups(message) > 0"
              href="#"
              @click.prevent="showAllPostGroups = true"
              >and {{ hiddenPostGroups(message) }} more</a
            >
            <a
              v-else-if="
                showAllPostGroups && postGroupCount(message) > POST_GROUPS_SHOWN
              "
              href="#"
              @click.prevent="showAllPostGroups = false"
              >show fewer</a
            >
          </span>
          <span>
            <v-icon icon="hashtag" class="text-muted" scale="0.75" />{{
              message.id
            }}
          </span>
        </div>
        <ModSpammer
          v-if="message.fromuser?.spammer"
          :userid="message.fromuser?.id"
        />
        <div class="d-flex justify-content-around">
          <div v-if="isActiveMod && message.fromuser">
            <span>
              <!-- eslint-disable-next-line -->
              <v-icon icon="info-circle" /> {{ message.fromuser?.displayname }} is
              <span>
                <span v-if="message.groupfrom"
                  >on {{ message.groupfrom.namedisplay
                  }}<span v-if="!message.widerchatreview">, which you mod</span
                  >. </span
                ><span v-else>not on any groups which you actively mod. </span>
                <b-button
                  v-if="message.groupfrom"
                  :to="
                    '/members/approved/' +
                    message.groupfrom.id +
                    '/' +
                    message.fromuser?.id
                  "
                  variant="link"
                  class="p-0 border-0 align-top"
                >
                  Go to membership
                </b-button>
              </span>
            </span>
          </div>
        </div>
      </b-card-body>
      <b-card-footer>
        <div class="d-flex flex-wrap justify-content-start">
          <template v-if="!message.widerchatreview && isActiveMod && !modsHeld">
            <ModChatViewButton :id="message.chatid" :pov="chatPov" />
            <b-button
              v-if="message.held && me.id === message.held.id"
              variant="warning"
              class="me-2 mb-1"
              @click="release"
            >
              <v-icon icon="play" /> Release
            </b-button>
            <SpinButton
              v-if="!message.held || me.id === message.held.id"
              icon-name="exclamation-triangle"
              label="Add Mod Message"
              variant="warning"
              class="me-2 mb-1"
              @handle="showModnote"
            />
            <SpinButton
              v-if="!message.held || me.id === message.held.id"
              icon-name="eraser"
              label="Remove highlighted emails"
              variant="warning"
              class="me-2 mb-1"
              @handle="redactEmails"
            />
          </template>
          <SpinButton
            v-if="!message.held || me.id === message.held.id"
            icon-name="check"
            label="Approve - Not Spam"
            spinclass="text-white"
            variant="primary"
            class="me-2 mb-1"
            @handle="approve"
          />
          <template v-if="!message.widerchatreview && isActiveMod && !modsHeld">
            <SpinButton
              v-if="!message.held"
              icon-name="check"
              label="Approve and whitelist"
              spinclass="text-white"
              variant="primary"
              class="me-2 mb-1"
              confirm
              @handle="whitelist"
            />
            <SpinButton
              v-if="!message.held"
              icon-name="pause"
              label="Hold"
              variant="warning"
              class="me-2 mb-1"
              @handle="hold"
            />
            <SpinButton
              v-if="!message.held || me.id === message.held.id"
              icon-name="trash-alt"
              label="Delete"
              variant="danger"
              class="me-2 mb-1"
              confirm
              @handle="reject"
            />
            <SpinButton
              v-if="!message.held || me.id === message.held.id"
              icon-name="ban"
              label="Spam"
              variant="danger"
              class="me-2 mb-1"
              confirm
              @handle="reject"
            />
          </template>
        </div>
      </b-card-footer>
    </b-card>
    <ModChatNoteModal
      v-if="showModChatNoteModal && message"
      ref="modnote"
      :chatid="message.chatid"
      @hidden="showModChatNoteModal = false"
    />
    <ModMessageEmailModal
      v-if="showOriginal"
      :id="message.bymailid || message.msgid"
      @hidden="showOriginal = false"
    />
  </div>
</template>
<script setup>
import { ref, computed } from 'vue'
import { useMe } from '~/composables/useMe'
import { useModMe } from '~/modtools/composables/useModMe'
import { useChatStore } from '~/stores/chat'
import { useAuthStore } from '~/stores/auth'
import { useLockdown } from '~/modtools/composables/useLockdown'
// Imported rather than relying on the Nuxt auto-import: the component unit tests mount without
// the auto-import layer (they inject timeago as a mock), and a hold duration is worth asserting
// against the real formatter rather than a stub.
import { durationMinutes } from '~/composables/useTimeFormat'
import { ROLE_MODERATOR, ROLE_OWNER } from '~/constants'

const props = defineProps({
  id: {
    type: Number,
    required: true,
  },
  messageid: {
    type: Number,
    required: true,
  },
})

const chatStore = useChatStore()
const authStore = useAuthStore()
const { modsHeld } = useLockdown()

const message = computed(() => chatStore.messageById(props.messageid))

// Use a consistent pov based on the chatroom's user2, not the per-message touser.
// This ensures messages from user1 always appear on the left and user2 on the right,
// regardless of which direction the reviewed message was sent.
// For User2Mod chats (user2=NULL in DB, touserid=0), show the chatroom's group name in the To: position.
// The chatroom name for User2Mod is the mod group's short name (set by Go API).
const chatroomName = computed(() => {
  const chatroom = chatStore.byChatId(message.value?.chatid)
  if (!chatroom || chatroom.chattype !== 'User2Mod') return null
  return chatroom.name || null
})

// Use touserid (the recipient of the reviewed message) as pov so the sender always
// appears on the left in View Chat. chat.user2 was wrong when the sender IS user2 —
// it placed the suspicious sender on the right as "self", masking who sent the message.
const chatPov = computed(() => {
  const touserid = message.value?.touserid
  if (touserid) return touserid
  // touserid=0 or absent (User2Mod with no specific recipient) — fall back to
  // chat.user2, which is also 0 for User2Mod and becomes null via ||.
  const chat = chatStore.byChatId(message.value?.chatid)
  if (chat) return chat.user2 || null
  return null
})

// Which rippling reply-hold notice applies: 'held' | 'released' | 'undelivered' | null.
// Collapses the four raw statuses into the three notices, because 'taken-gone' and 'dropped'
// both mean "never arrived, never will" and read the same way to a mod.
const ripplingHoldState = computed(() => {
  const status = message.value?.ripplinghold?.status
  if (status === 'held') return 'held'
  if (status === 'released') return 'released'
  if (status === 'taken-gone' || status === 'dropped') return 'undelivered'
  // Older API build (or a cached response) sends heldbyrippling with no detail: still warn.
  return message.value?.heldbyrippling ? 'held' : null
})

// How long the reply was undelivered. Empty string when the API sent no detail, which the
// 'held' notice guards on so it degrades to the original wording.
const ripplingHeldFor = computed(() =>
  durationMinutes(message.value?.ripplinghold?.heldminutes)
)

const isActiveMod = computed(() => {
  const groupid = message.value?.group?.id
  if (!groupid) return true
  const membership = authStore.groups?.find((g) => g.groupid === groupid)
  // If we have any mod-level role on the group (Moderator/Owner), we can act on
  // chat reviews — even if active=0 (backup mod).  The API already decided to
  // show us this review; we should be able to take action on it.
  if (!membership) return false
  return membership.role === ROLE_MODERATOR || membership.role === ROLE_OWNER
})

const emit = defineEmits(['reload'])

const { me } = useMe()
const { checkWork } = useModMe()

const modnote = ref(null)

const showOriginal = ref(false)
const showModChatNoteModal = ref(false)

const reviewreason = computed(() => {
  let ret = null

  if (message.value && message.value.reviewreason) {
    switch (message.value.reviewreason) {
      case 'Last': {
        ret = 'Earlier message was held for review, so this one is too.'
        break
      }
      case 'Force': {
        ret = 'Possible spam.'
        break
      }
      case 'Fully': {
        ret = 'This member is set to have all chat messages reviewed.'
        break
      }
      case 'TooMany': {
        ret =
          'This member has sent a lot of chat messages recently, which can indicate scammers/spammers.'
        break
      }
      case 'User': {
        ret =
          'The member has been flagged for review, so this message was flagged too.  Please check the member logs for more info.'
        break
      }
      case 'UnknownMessage': {
        ret =
          'This is a reply to a post we cannot find.  Sometimes that is a spammer using old data.'
        break
      }
      case 'Spam': {
        ret =
          "This message failed spam checks, but we don't have any more information about why."
        break
      }
      case 'CountryBlocked': {
        ret = 'It comes from a country we are blocking.'
        break
      }
      case 'SubjectUsedForDifferentGroups': {
        ret =
          'The same subject line has been used on a lot of different groups.'
        break
      }
      case 'SpamAssassin': {
        ret = 'The SpamAssassin filter thinks it might be spam.'
        break
      }
      case 'Greetings spam': {
        ret = 'It looks like a particular kind of greetings spam.'
        break
      }
      case 'Referenced known spammer': {
        ret = 'It refers to a known spammer.'
        break
      }
      case 'Known spam keyword': {
        ret = 'It uses a known spam keyword.'
        break
      }
      case 'URL on DBL': {
        ret = 'It refers to a suspicious website.'
        break
      }
      case 'BulkVolunteerMail': {
        ret = 'They have mailed many volunteer@ emails.'
        break
      }
      case 'UsedOurDomain': {
        ret = 'They have used our web domain in a suspicious way.'
        break
      }
      case 'WorryWord': {
        ret = 'It uses a known Worry Word.'
        break
      }
      case 'Script': {
        ret = 'It contains a suspicious <script> tag.'
        break
      }
      case 'Link': {
        ret = 'It contains a link.'
        break
      }
      case 'Money': {
        ret = 'It looks like it refers to money.'
        break
      }
      case 'Email': {
        ret = 'It contains an email address.'
        break
      }
      case 'Language': {
        ret =
          'It might not be in English, so needs checking via Google Translate.'
        break
      }
      case 'SameImage': {
        ret =
          'Same image sent many times recently, which sometimes indicates spam.'
        break
      }
      case 'DodgyImage': {
        ret = 'Suspect text or email found in image, so needs checking.'
        break
      }
      case 'Lockdown': {
        ret = 'Held by lockdown during a security incident. Approve if genuine.'
        break
      }
      default: {
        ret = message.value.reviewreason
      }
    }
  }

  return ret
})

// The communities the post is on, origin first as the server orders them, then
// the ones it rippled to. Comma-separated, the way group lists read elsewhere -
// Long lists (a post rippled across many communities) show the first few with
// an "and N more" link, as group lists do elsewhere; the link expands them all.
const POST_GROUPS_SHOWN = 3
const showAllPostGroups = ref(false)

function allPostGroupNames(message) {
  return (message?.refmsggroups ?? []).map((g) => g.namedisplay).filter(Boolean)
}

function postGroupCount(message) {
  return allPostGroupNames(message).length
}

function hiddenPostGroups(message) {
  return showAllPostGroups.value
    ? 0
    : Math.max(0, postGroupCount(message) - POST_GROUPS_SHOWN)
}

function postGroupNames(message) {
  const names = allPostGroupNames(message)
  return (
    showAllPostGroups.value ? names : names.slice(0, POST_GROUPS_SHOWN)
  ).join(', ')
}

function reload() {
  emit('reload')
}

async function release() {
  await chatStore.releaseChat(props.messageid)
  emit('reload')
  checkWork(true)
}

async function hold(callback) {
  // Unlike approve/reject/release/whitelist, holding doesn't remove the message
  // from the review queue - it should stay in place with its Hold button
  // replaced by Release, exactly like a held pending post. So this doesn't
  // emit('reload'): chatStore.holdChat() already updates the held message in
  // the store directly, and reloading the whole list here would reset scroll
  // to the top (Discourse #9879/1).
  await chatStore.holdChat(props.messageid)
  checkWork(true)
  callback()
}

async function approve(callback) {
  await chatStore.approveChat(props.messageid)
  emit('reload')
  checkWork(true)
  callback()
}

async function reject(callback) {
  await chatStore.rejectChat(props.messageid)
  emit('reload')
  checkWork(true)
  callback()
}

async function whitelist(callback) {
  await chatStore.approveAllFutureChat(props.messageid)
  emit('reload')
  checkWork(true)
  callback()
}

function showModnote(callback) {
  showModChatNoteModal.value = true
  modnote.value?.show()
  callback()
}

async function redactEmails(callback) {
  await chatStore.redactChat(props.messageid)
  emit('reload')
  callback()
}
</script>
<style scoped lang="scss">
//@import 'color-vars';

.highlight {
  color: var(--color-link);
  background-color: initial;
}
</style>
