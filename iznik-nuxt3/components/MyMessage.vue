<template>
  <div
    v-observe-visibility="visibilityChanged"
    class="my-message-mobile"
    :style="!visible ? 'min-height: 150px' : ''"
  >
    <div v-if="visible && message?.id">
      <div
        v-if="showOld || !message.outcomes?.length"
        class="message-card-border"
        :class="{
          'message-card-border--offer': message.type === 'Offer',
          'message-card-border--wanted': message.type === 'Wanted',
        }"
      >
        <div class="message-card" :data-message-id="message.id">
          <!-- Rejected notice -->
          <notice-message v-if="rejected" class="mb-2" variant="warning">
            <v-icon icon="exclamation-triangle" /> This post has been returned
            to you. It is not public yet.
          </notice-message>

          <!-- Title bar, mobile only. Sits above the photo, so each card opens
               with a solid band of the post's own colour. -->
          <div class="title-bar d-lg-none">
            <div class="title-row">
              <component
                :is="canToggleText ? 'button' : 'div'"
                class="title-content"
                :class="{ 'title-toggle': canToggleText }"
                v-bind="toggleBindings"
                @click="canToggleText && toggleText()"
              >
                <MessageTag
                  :id="message.id"
                  :inline="true"
                  class="title-tag ps-1 pe-1"
                />
                <!-- Item name only. The subject carries the location in
                     brackets, but this is the member's own post so they
                     already know where it is; it goes in the meta line
                     instead of eating the title. -->
                <span class="title-subject">{{ subjectItemName }}</span>
                <MessageAvailability
                  :availablenow="message.availablenow"
                  :partgone="message.partgone"
                  :availableinitially="message.availableinitially"
                  :bulkcount="message.bulkcount"
                  badge-class="title-count"
                />
                <v-icon
                  v-if="canToggleText"
                  :icon="textOpen ? 'chevron-up' : 'chevron-down'"
                  class="title-toggle-icon"
                />
              </component>
              <div class="photo-actions">
                <button class="photo-action-btn" @click.stop="share">
                  <v-icon icon="share-alt" />
                </button>
              </div>
            </div>
            <div class="title-meta">
              <span v-if="postLocation" class="location">
                <v-icon icon="map-marker-alt" class="me-1" />{{ postLocation }}
              </span>
              <span
                v-if="postLocation && messageGroups.length"
                class="title-sep"
                >·</span
              >
              <!-- No home-community marker here: this is the member's own
                   post, so which community it started on is not news to them.
                   One name at a time: the row shares its width with the
                   location, the age and the id, which leaves room for about
                   one community name at this size. The rest are behind the
                   toggle. -->
              <ShowMore :items="messageGroups" :limit="1" inline>
                <template #item="{ item }"
                  ><nuxt-link
                    :to="'/explore/' + item.nameshort"
                    class="group-link"
                    @click.stop
                    >{{ item.namedisplay }}</nuxt-link
                  ></template
                >
              </ShowMore>
              <span
                v-if="messageGroups.length && timeAgoExpandedDisplay"
                class="title-sep"
                >·</span
              >
              <span v-if="timeAgoExpandedDisplay" class="group-time">{{
                timeAgoExpandedDisplay
              }}</span>
              <span class="title-sep">·</span>
              <nuxt-link
                :to="'/message/' + message.id"
                class="post-id-link"
                @click.stop
              >
                #{{ message.id }}
              </nuxt-link>
            </div>
          </div>

          <!-- Main content area — side-by-side at lg+ -->
          <div class="content-row">
            <div class="photo-section">
              <!-- Photo area -->
              <div class="photo-area">
                <!-- Status overlays -->
                <b-img
                  v-if="taken || received"
                  lazy
                  src="/freegled.jpg"
                  class="status-overlay"
                  alt="Completed"
                />
                <!-- Promised image overlay (matches browse page style) -->
                <b-img
                  v-else-if="message.promised && !message.outcomes?.length"
                  lazy
                  src="/promised.jpg"
                  class="status-overlay"
                  alt="Promised"
                />

                <!-- Photo count badge (desktop, multiple photos) -->
                <div
                  v-if="hasPhoto && message.attachments?.length > 1"
                  class="photo-counter d-none d-lg-flex"
                >
                  <v-icon icon="camera" class="me-1" />{{
                    message.attachments.length
                  }}
                </div>

                <!-- Photo (desktop: click opens zoom modal) -->
                <div
                  v-if="hasPhoto"
                  class="photo-container"
                  @click.stop="showMessagePhotosModal = true"
                >
                  <OurUploadedImage
                    v-if="message.attachments[0]?.ouruid"
                    :src="message.attachments[0].ouruid"
                    :modifiers="message.attachments[0].externalmods"
                    alt="Item Photo"
                    class="photo-image"
                    :width="400"
                    :height="200"
                  />
                  <ProxyImage
                    v-else-if="message.attachments[0]?.path"
                    class-name="photo-image"
                    alt="Item picture"
                    :src="message.attachments[0].path"
                    :width="400"
                    :height="200"
                    fit="cover"
                  />
                </div>

                <!-- No photo placeholder -->
                <div
                  v-else
                  class="no-photo-placeholder"
                  :class="placeholderClass"
                >
                  <div class="placeholder-pattern"></div>
                  <div class="icon-circle">
                    <v-icon :icon="categoryIcon" class="placeholder-icon" />
                  </div>
                </div>

                <!-- Title overlay (mobile only) -->
                <div class="title-overlay d-lg-none">
                  <div class="title-row">
                    <div class="title-content">
                      <MessageTag
                        :id="message.id"
                        :inline="true"
                        class="title-tag ps-1 pe-1"
                      />
                      <span class="title-subject"
                        >{{ strippedSubject }}
                        <MessageAvailability
                          :availablenow="message.availablenow"
                          :partgone="message.partgone"
                          :availableinitially="message.availableinitially"
                          :bulkcount="message.bulkcount"
                          badge-class="ms-1"
                          badge-style="font-size: 0.55em; vertical-align: middle"
                      /></span>
                    </div>
                    <div class="photo-actions">
                      <button class="photo-action-btn" @click.stop="share">
                        <v-icon icon="share-alt" />
                      </button>
                    </div>
                  </div>
                  <div v-if="message.area" class="info-row">
                    <span class="location">
                      <v-icon icon="map-marker-alt" class="me-1" />{{
                        message.area
                      }}
                    </span>
                  </div>
                  <div class="group-row">
                    <ShowMore :items="messageGroups" :limit="3" inline>
                      <template #item="{ item }"
                        ><v-icon
                          v-if="item.isHome"
                          icon="home"
                          class="me-1 text-muted"
                          title="Home community (where this was originally posted)"
                        /><nuxt-link
                          :to="'/explore/' + item.nameshort"
                          class="group-link"
                          @click.stop
                          >{{ item.namedisplay }}</nuxt-link
                        ></template
                      >
                    </ShowMore>
                    <span
                      v-if="messageGroups.length && timeAgoExpandedDisplay"
                      class="group-time-separator"
                      >·</span
                    >
                    <span v-if="timeAgoExpandedDisplay" class="group-time">{{
                      timeAgoExpandedDisplay
                    }}</span>
                    <span class="group-time-separator">·</span>
                    <nuxt-link
                      :to="'/message/' + message.id"
                      class="post-id-link"
                      @click.stop
                    >
                      #{{ message.id }}
                    </nuxt-link>
                  </div>
                </div>
              </div>
            </div>

            <!-- Desktop details panel (lg+) -->
            <div class="desktop-details d-none d-lg-flex">
              <!-- Title row with edit button inline -->
              <div class="desktop-header-row">
                <div class="desktop-title-area">
                  <component
                    :is="canToggleText ? 'button' : 'div'"
                    class="desktop-title-row"
                    :class="{ 'title-toggle': canToggleText }"
                    v-bind="toggleBindings"
                    @click="canToggleText && toggleText()"
                  >
                    <MessageTag
                      :id="message.id"
                      :inline="true"
                      class="desktop-tag"
                    />
                    <span class="desktop-subject"
                      >{{ strippedSubject }}
                      <MessageAvailability
                        :availablenow="message.availablenow"
                        :partgone="message.partgone"
                        :availableinitially="message.availableinitially"
                        :bulkcount="message.bulkcount"
                        badge-class="ms-1"
                        badge-style="font-size: 0.7em; vertical-align: middle"
                    /></span>
                    <v-icon
                      v-if="canToggleText"
                      :icon="textOpen ? 'chevron-up' : 'chevron-down'"
                      class="title-toggle-icon"
                    />
                  </component>
                  <div class="desktop-info">
                    <template v-if="message.area">
                      <v-icon icon="map-marker-alt" class="me-1" />
                      <span>{{ message.area }}</span>
                    </template>
                    <template v-if="messageGroups.length">
                      <span v-if="message.area" class="desktop-sep">·</span>
                      <ShowMore :items="messageGroups" :limit="3" inline>
                        <template #item="{ item }"
                          ><v-icon
                            v-if="item.isHome"
                            icon="home"
                            class="me-1 text-muted"
                            title="Home community (where this was originally posted)"
                          /><nuxt-link
                            :to="'/explore/' + item.nameshort"
                            class="desktop-group-link"
                            @click.stop
                            >{{ item.namedisplay }}</nuxt-link
                          ></template
                        >
                      </ShowMore>
                    </template>
                    <template v-if="timeAgoExpandedDisplay">
                      <span class="desktop-sep">·</span>
                      <span>{{ timeAgoExpandedDisplay }}</span>
                    </template>
                    <span class="desktop-sep">·</span>
                    <nuxt-link
                      :to="'/message/' + message.id"
                      class="desktop-id-link"
                      @click.stop
                    >
                      #{{ message.id }}
                    </nuxt-link>
                  </div>
                </div>
                <button
                  v-if="
                    !rejected &&
                    message.canedit !== false &&
                    (!message.outcomes?.length || props.action === 'extend')
                  "
                  class="desktop-edit-btn"
                  title="Edit this post"
                  @click.stop="edit"
                >
                  <v-icon icon="pen" />
                  <span class="desktop-edit-label">Edit</span>
                </button>
              </div>

              <!-- Promised banner (desktop) -->
              <div
                v-if="
                  message.promised &&
                  !message.outcomes?.length &&
                  !(taken || received)
                "
                class="desktop-promised"
              >
                <v-icon icon="handshake" class="me-1" />
                Promised to&nbsp;<strong>{{ promisedToName }}</strong>
                <button class="unpromise-btn ms-auto" @click.stop="unpromise">
                  Unpromise
                </button>
              </div>

              <!-- Auto-repost hint (desktop). It sits here, not under the
                   card, so the card stays the height of the photo. -->
              <p
                v-if="!replies?.length && willAutoRepost"
                class="desktop-no-replies"
              >
                No replies yet. Will auto-repost {{ canrepostatago }}.
              </p>

              <!-- Action buttons at bottom -->
              <div v-if="!rejected" class="desktop-actions">
                <button
                  v-if="message.type === 'Offer' && !taken && !withdrawn"
                  class="action-btn action-btn--primary"
                  title="Mark as taken"
                  @click.stop="outcome('Taken', $event)"
                >
                  <v-icon icon="check" />
                  <span>Mark as TAKEN</span>
                </button>
                <button
                  v-if="message.type === 'Wanted' && !received && !withdrawn"
                  class="action-btn action-btn--primary"
                  title="Mark as received"
                  @click.stop="outcome('Received', $event)"
                >
                  <v-icon icon="check" />
                  <span>Mark as RECEIVED</span>
                </button>
                <button
                  v-if="
                    message.type === 'Offer' &&
                    !taken &&
                    !withdrawn &&
                    canPromiseMore
                  "
                  class="action-btn action-btn--secondary"
                  title="Promise to someone"
                  @click.stop="openPromiseModal"
                >
                  <v-icon icon="handshake" />
                  <span>Promise</span>
                </button>
                <button
                  v-if="!taken && !received && !withdrawn"
                  class="action-btn action-btn--light"
                  title="Withdraw this post"
                  @click.stop="outcome('Withdrawn', $event)"
                >
                  <v-icon icon="trash-alt" />
                  <span>Withdraw</span>
                </button>
                <button
                  v-if="message.canrepost && message.location && message.item"
                  class="action-btn action-btn--light"
                  title="Repost this"
                  @click.stop="repost"
                >
                  <v-icon icon="sync" />
                  <span>Repost</span>
                </button>
              </div>
              <div v-else class="desktop-actions">
                <button
                  v-if="message.location && message.item"
                  class="action-btn action-btn--warning"
                  title="Edit and resend"
                  @click.stop="repost"
                >
                  <v-icon icon="pen" />
                  <span>Edit & Resend</span>
                </button>
                <button
                  v-if="!withdrawn"
                  class="action-btn action-btn--light"
                  title="Withdraw this post"
                  @click.stop="outcome('Withdrawn', $event)"
                >
                  <v-icon icon="trash-alt" />
                  <span>Withdraw</span>
                </button>
              </div>
            </div>
          </div>

          <NoticeMessage v-if="editRefused" variant="warning" class="m-2">
            {{ editRefused }}
          </NoticeMessage>

          <!-- The post's own text. The post page always shows it; on My Posts the
               title opens and closes it. -->
          <div v-if="showText" :id="textId" class="my-message-text">
            <MessageTextBody :id="message.id" />
          </div>

          <!-- Promised line - mobile only. The desktop panel above has its own banner;
               below lg this is the only place the poster learns who has it, and the
               button beside it is the only way to unpromise (Discourse 10152, 890). -->
          <div
            v-if="!rejected && isPromised && !taken && !received && !withdrawn"
            class="mobile-promised d-lg-none small text-muted px-2 pb-1"
          >
            <v-icon icon="handshake" class="me-1" />
            Promised to <strong>{{ promisedToName }}</strong>
          </div>

          <!-- Action buttons - mobile only -->
          <div v-if="!rejected" class="action-buttons d-lg-none">
            <div class="action-buttons-left">
              <button
                v-if="message.type === 'Offer' && !taken && !withdrawn"
                class="action-btn action-btn--primary"
                @click="outcome('Taken', $event)"
              >
                <v-icon icon="check" />
                <span>Mark as TAKEN</span>
              </button>
              <button
                v-if="message.type === 'Wanted' && !received && !withdrawn"
                class="action-btn action-btn--primary"
                @click="outcome('Received', $event)"
              >
                <v-icon icon="check" />
                <span>Mark as RECEIVED</span>
              </button>
              <button
                v-if="isPromised && !taken && !received && !withdrawn"
                class="action-btn action-btn--warning action-btn--unpromise"
                @click="unpromise($event)"
              >
                <v-icon icon="handshake" />
                <span>Unpromise</span>
              </button>
              <button
                v-if="
                  message.type === 'Offer' &&
                  !taken &&
                  !withdrawn &&
                  canPromiseMore
                "
                class="action-btn action-btn--secondary"
                @click="openPromiseModal"
              >
                <v-icon icon="handshake" />
                <span>Promise</span>
              </button>
              <button
                v-if="!taken && !received && !withdrawn"
                class="action-btn action-btn--light"
                @click="outcome('Withdrawn', $event)"
              >
                <v-icon icon="trash-alt" />
                <span>Withdraw</span>
              </button>
              <button
                v-if="message.canrepost && message.location && message.item"
                class="action-btn action-btn--light"
                @click="repost"
              >
                <v-icon icon="sync" />
                <span>Repost</span>
              </button>
            </div>
            <div class="action-buttons-right">
              <button
                v-if="
                  message.canedit !== false &&
                  (!message.outcomes?.length || props.action === 'extend')
                "
                class="action-btn action-btn--light"
                @click="edit"
              >
                <v-icon icon="pen" />
                <span>Edit</span>
              </button>
            </div>
          </div>

          <!-- Rejected actions - mobile only -->
          <div v-if="rejected" class="action-buttons d-lg-none">
            <button
              v-if="message.location && message.item"
              class="action-btn action-btn--warning"
              @click="repost"
            >
              <v-icon icon="pen" />
              <span>Edit & Resend</span>
            </button>
            <button
              v-if="!withdrawn"
              class="action-btn action-btn--light"
              @click="outcome('Withdrawn', $event)"
            >
              <v-icon icon="trash-alt" />
              <span>Withdraw</span>
            </button>
          </div>

          <!-- An OFFER the server split into items: undo, edit, and each item
               marked TAKEN on its own. -->
          <MyMessageItems :id="id" @all-taken="outcome('Taken')" />

          <!-- Replies section -->
          <div v-if="replies?.length > 0" class="replies-section">
            <div class="replies-header" @click="toggleExpanded">
              <div class="replies-avatars">
                <ProfileImage
                  v-for="(reply, index) in repliesPreview"
                  :key="'avatar-' + reply.userid"
                  :image="getUserProfile(reply.userid)?.paththumb"
                  :externaluid="getUserProfile(reply.userid)?.externaluid"
                  :ouruid="getUserProfile(reply.userid)?.ouruid"
                  :externalmods="getUserProfile(reply.userid)?.externalmods"
                  :name="getUserName(reply.userid)"
                  class="reply-avatar"
                  :style="{ zIndex: index + 1 }"
                  is-thumbnail
                  size="sm"
                />
                <div v-if="replies.length > 3" class="more-count">
                  +{{ replies.length - 3 }}
                </div>
              </div>
              <div class="replies-text">
                <span class="replies-count"
                  >{{ replies.length }}
                  {{ replies.length === 1 ? 'reply' : 'replies' }}</span
                >
                <v-icon
                  :icon="expanded ? 'caret-up' : 'caret-down'"
                  class="expand-icon"
                />
              </div>
            </div>

            <Transition name="replies-slide">
              <div v-if="expanded" class="replies-list">
                <MyMessageReply
                  v-for="reply in replies"
                  :key="'reply-' + reply.id"
                  :reply="reply"
                  :chats="chats"
                  :message="message"
                  :taken="taken"
                  :received="received"
                  :withdrawn="withdrawn"
                  :closest="reply.userid === closestUser"
                  :best="reply.userid === bestRatedUser"
                  :quickest="reply.userid === quickestUser"
                />
              </div>
            </Transition>
          </div>
          <div v-else-if="willAutoRepost" class="no-replies d-lg-none">
            <p class="text-muted small">
              No replies yet. Will auto-repost {{ canrepostatago }}.
            </p>
          </div>
        </div>
      </div>

      <!-- Modals -->
      <MessagePhotosModal
        v-if="showMessagePhotosModal && hasPhoto"
        :id="id"
        @hidden="showMessagePhotosModal = false"
      />
      <OutcomeModal
        v-if="showOutcomeModal"
        :id="id"
        :type="outcomeType"
        @outcome="bump++"
        @hidden="onOutcomeHidden"
      />
      <MessageShareModal
        v-if="showShareModal"
        :id="message.id"
        @hidden="showShareModal = false"
      />
      <MessageEditModal
        v-if="showEditModal"
        :id="id"
        @hidden="hidden"
        @refused="onEditRefused"
      />
      <LazyPromiseModal
        v-if="showPromiseModal"
        :messages="[message]"
        :selected-message="message.id"
        :users="replyusers"
        @hidden="showPromiseModal = false"
      />
      <RenegeModal
        v-if="showRenegeModal && promisedTo.length > 0"
        :messages="[message.id]"
        :selected-message="message.id"
        :users="promisedToUsers"
        :selected-user="promisedTo[0]?.id"
        @hidden="showRenegeModal = false"
      />
    </div>
  </div>
</template>

<script setup>
import dayjs from 'dayjs'
import MessageAvailability from './MessageAvailability'
import { useComposeStore } from '~/stores/compose'
import { useMessageStore } from '~/stores/message'
import { useChatStore } from '~/stores/chat'
import { useUserStore } from '~/stores/user'
import { useTrystStore } from '~/stores/tryst'
import { useLocationStore } from '~/stores/location'
import { useGroupStore } from '~/stores/group'
import { timeago } from '~/composables/useTimeFormat'
import { milesAway } from '~/composables/useDistance'
import { roadDistance } from '~/composables/useDriveDistance'
import { onMounted, ref, computed, watch, useRouter, toRef } from '#imports'
import { useMe } from '~/composables/useMe'
import { useMessageDisplay } from '~/composables/useMessageDisplay'
import { homeGroupFirst, isHomeGroup } from '~/composables/rippleStatus'
import ProfileImage from '~/components/ProfileImage'
import MessageTag from '~/components/MessageTag'
import OurUploadedImage from '~/components/OurUploadedImage'
import MessageTextBody from '~/components/MessageTextBody'

const MyMessageItems = defineAsyncComponent(
  () => import('./MyMessageItems.vue')
)
const MyMessageReply = defineAsyncComponent(
  () => import('./MyMessageReply.vue')
)
const MessageShareModal = defineAsyncComponent(
  () => import('./MessageShareModal')
)
const NoticeMessage = defineAsyncComponent(
  () => import('~/components/NoticeMessage')
)
const OutcomeModal = defineAsyncComponent(() => import('./OutcomeModal'))
const MessageEditModal = defineAsyncComponent(
  () => import('./MessageEditModal')
)
const RenegeModal = defineAsyncComponent(() => import('./RenegeModal'))
const MessagePhotosModal = defineAsyncComponent(
  () => import('~/components/MessagePhotosModal')
)

const props = defineProps({
  id: {
    type: Number,
    required: true,
  },
  showOld: {
    type: Boolean,
    required: true,
  },
  expand: {
    type: Boolean,
    required: false,
    default: false,
  },
  // The post's own page, which always shows the post's text. My Posts sets expand (replies open when there
  // are few posts), so expand cannot mean this.
  postPage: {
    type: Boolean,
    required: false,
    default: false,
  },
  action: {
    type: String,
    required: false,
    default: null,
  },
})

const messageStore = useMessageStore()
const chatStore = useChatStore()
const userStore = useUserStore()
const trystStore = useTrystStore()
const composeStore = useComposeStore()
const locationStore = useLocationStore()
const groupStore = useGroupStore()
const router = useRouter()
const { me } = useMe()

// Use shared display composable
const idRef = toRef(props, 'id')
const {
  message,
  strippedSubject,
  subjectItemName,
  subjectLocation,
  gotAttachments: hasPhoto,
  timeAgoExpandedDisplay,
  placeholderClass,
  categoryIcon,
} = useMessageDisplay(idRef)

// Where the item is. The area is the friendlier form, so prefer it and fall
// back to whatever the subject carried in brackets.
const postLocation = computed(
  () => message.value?.area || subjectLocation.value
)

// Start visible immediately if data is already in the store (prefetched before mount)
const visible = ref(!!messageStore.byId(props.id))
const expanded = ref(false)

// The post's own text. A poster could not read it on a phone: the card had none and the title did nothing
// when tapped. The post page always shows it; on My Posts the title opens and closes it.
const textOpen = ref(false)
const hasText = computed(() => !!message.value?.textbody?.trim())
const canToggleText = computed(() => hasText.value && !props.postPage)
const showText = computed(
  () => hasText.value && (props.postPage || textOpen.value)
)
const textId = computed(() => `my-message-text-${props.id}`)
const toggleBindings = computed(() =>
  canToggleText.value
    ? {
        type: 'button',
        'aria-expanded': String(textOpen.value),
        'aria-controls': textId.value,
      }
    : {}
)
function toggleText() {
  textOpen.value = !textOpen.value
}
const showOutcomeModal = ref(false)
const outcomeType = ref(null)
const showEditModal = ref(false)
// Why the last edit was not saved, in words for the poster.
const editRefused = ref(null)
const showShareModal = ref(false)
const showPromiseModal = ref(false)
const showRenegeModal = ref(false)
const showMessagePhotosModal = ref(false)
const bump = ref(0)

// Computed
const hasOutcome = (val) => {
  if (message.value?.outcomes?.length) {
    return message.value.outcomes.some((o) => o.outcome === val)
  }
  return false
}

const taken = computed(() => hasOutcome('Taken'))
const received = computed(() => hasOutcome('Received'))
const withdrawn = computed(() => hasOutcome('Withdrawn'))

const rejected = computed(() => {
  if (message.value?.groups) {
    return message.value.groups.some((g) => g.collection === 'Rejected')
  }
  return false
})

const replies = computed(() => {
  if (message.value?.replies) {
    const promisedUserIds = new Set(
      (message.value.promises || []).map((p) => p.userid)
    )
    return [...message.value.replies].sort((a, b) => {
      // Promised users come first
      const aPromised = promisedUserIds.has(a.userid)
      const bPromised = promisedUserIds.has(b.userid)
      if (aPromised && !bPromised) return -1
      if (!aPromised && bPromised) return 1
      // Then sort by date (most recent first)
      return new Date(b.date).getTime() - new Date(a.date).getTime()
    })
  }
  return []
})

const repliesPreview = computed(() => {
  return replies.value.slice(0, 3)
})

const replyuserids = computed(() => {
  const ret = []
  const seen = {}

  // First add users who sent "Interested" replies to this post
  if (message.value?.replies) {
    for (const reply of message.value.replies) {
      if (!seen[reply.userid]) {
        ret.push(reply.userid)
        seen[reply.userid] = true
      }
    }
  }

  // Then add users who are already promised
  if (message.value?.promises) {
    for (const promise of message.value.promises) {
      if (!seen[promise.userid]) {
        ret.push(promise.userid)
        seen[promise.userid] = true
      }
    }
  }

  // Finally add all users from all chats (so we can promise to anyone we've chatted with)
  const chatsList = chatStore?.list || []
  for (const chat of chatsList) {
    if (chat.otheruid && !seen[chat.otheruid]) {
      ret.push(chat.otheruid)
      seen[chat.otheruid] = true
    }
  }

  return ret
})

const replyusers = computed(() => {
  // Deleted accounts (shown as "A Freegler") and spammers are not people we
  // would promise to, so keep them out of the Promise dialog's suggestions.
  return replyuserids.value
    .map((uid) => userStore?.byId(uid))
    .filter((u) => u && !u.deleted && !u.spammer)
})

const closestUser = computed(() => {
  let ret = null
  let dist = null

  if (replyusers.value?.length > 1 && me.value) {
    replyusers.value.forEach((u) => {
      if (u) {
        // Drive time decides who is genuinely closest - the same measure the
        // rest of the site selects and ranks by - with crow miles only for a
        // replier the routing engine has no answer for yet. Mixing the two
        // units in one comparison would be meaningless, so crow only breaks
        // ties among the unanswered: any replier with a known drive time
        // outranks distance-only ones once answers land (they arrive in one
        // batched, cached lookup; the tag is text on a row, so a settle does
        // not move anything).
        const road = roadDistance(u.lat, u.lng).value
        const measure =
          road?.mins != null
            ? { known: 1, value: road.mins }
            : {
                known: 0,
                value: milesAway(u.lat, u.lng, me.value.lat, me.value.lng),
              }
        if (
          dist === null ||
          measure.known > dist.known ||
          (measure.known === dist.known && measure.value < dist.value)
        ) {
          dist = measure
          ret = u.id
        }
      }
    })
  }

  return ret
})

const bestRatedUser = computed(() => {
  let ret = null
  let rating = null

  if (replyusers.value?.length > 1) {
    replyusers.value.forEach((u) => {
      if (u && u.info?.ratings?.Up + u.info?.ratings?.Down > 2) {
        const thisrating =
          u.info.ratings.Up / (u.info.ratings.Up + u.info.ratings.Down)
        if (
          u.info.ratings.Up > u.info.ratings.Down &&
          u.info.ratings.Up > 2 &&
          (rating === null || thisrating > rating)
        ) {
          rating = thisrating
          ret = u.id
        }
      }
    })
  }

  return ret
})

const quickestUser = computed(() => {
  let ret = null
  let replytime = null

  if (replyusers.value?.length > 1) {
    replyusers.value.forEach((u) => {
      if (
        u &&
        u.info?.replytime &&
        (replytime === null || u.info.replytime < replytime)
      ) {
        replytime = u.info.replytime
        ret = u.id
      }
    })
  }

  return ret
})

const chats = computed(() => {
  const chatsList = chatStore?.list || []
  return chatsList.filter((c) => message.value?.refchatids?.includes(c.id))
})

const promisedTo = computed(() => {
  const ret = []
  if (message.value?.promises?.length) {
    message.value.promises.forEach((p) => {
      const isSomeone = p.userid === me.value?.id
      const user = userStore?.byId(p.userid)
      const tryst = trystStore?.getByUser(p.userid)
      const date = tryst
        ? dayjs(tryst.arrangedfor).format('ddd Do HH:mm')
        : null
      ret.push({
        id: p.userid,
        name: isSomeone ? 'Someone' : user?.displayname || 'Freegler',
        trystdate: date,
      })
    })
  }
  return ret
})

// Everyone the post is promised to: an offer of several things can be promised to several
// people, and the poster needs to see all of them.
const promisedToName = computed(() => {
  return promisedTo.value.map((p) => p.name).join(', ')
})

const promisedToUsers = computed(() => {
  // Mirror promisedTo: a promisee whose profile has not loaded yet is still a promisee,
  // so the Renege dialog's "to:" list carries them under the same placeholder name the
  // button already shows, rather than coming up empty. Unlike replyusers this is not
  // filtered for deleted or spammer members: the poster did promise them, and has to be
  // able to unpromise them.
  return promisedTo.value.map(
    (p) => userStore?.byId(p.id) || { id: p.id, displayname: p.name }
  )
})

const isPromised = computed(() => {
  return message.value?.promised && !message.value?.outcomes?.length
})

// The Promise button stays once something is promised if the post offers more than one thing, so
// the poster can promise the rest to someone else.
const canPromiseMore = computed(() => {
  return !isPromised.value || (message.value?.availableinitially ?? 1) > 1
})

// The v2 API returns this as `repostat`; V1 called it `canrepostat`. We read the
// v2 name - reading the V1 name meant this was always undefined, so the
// "Will auto-repost..." hint never appeared.
const willAutoRepost = computed(() => {
  if (taken.value || received.value || !message.value?.repostat) {
    return false
  }
  return dayjs(message.value.repostat).isAfter(dayjs())
})

const canrepostatago = computed(() => {
  return message.value?.repostat ? timeago(message.value.repostat) : null
})

const messageGroups = computed(() => {
  const raw = message.value?.groups
  if (raw?.length) {
    // List the home/origin group first: the list is truncated (ShowMore), so otherwise
    // the home group could be hidden behind "more". Flag it for the home icon.
    return homeGroupFirst(raw)
      .map((g) => {
        const grp = groupStore?.get(g.groupid)
        return grp ? { ...grp, isHome: isHomeGroup(g, raw) } : null
      })
      .filter(Boolean)
  }
  return []
})

// Methods
function getUserProfile(userid) {
  return userStore?.byId(userid)?.profile
}

function getUserName(userid) {
  return userStore?.byId(userid)?.displayname
}

function toggleExpanded() {
  expanded.value = !expanded.value
}

const visibilityChanged = async (isVisible) => {
  if (isVisible) {
    // If already cached, show immediately without waiting for batch timer
    if (messageStore.byId(props.id)) {
      visible.value = true
    }

    const msg = await messageStore.fetch(props.id)
    visible.value = true

    // Fetch group info for display
    if (msg?.groups?.length) {
      msg.groups.forEach((g) => groupStore.fetch(g.groupid))
    }
  }
}

const outcome = (type, e) => {
  if (e) {
    e.preventDefault()
    e.stopPropagation()
  }
  showOutcomeModal.value = true
  outcomeType.value = type
}

const onOutcomeHidden = () => {
  showOutcomeModal.value = false

  if (props.action === 'withdraw' || props.action === 'completed') {
    router.push('/myposts')
  }
}

const share = (e) => {
  if (e) {
    e.preventDefault()
    e.stopPropagation()
  }
  showShareModal.value = true
}

const openPromiseModal = (e) => {
  if (e) {
    e.preventDefault()
    e.stopPropagation()
  }
  // Fetch chats so we can show users with active chats
  chatStore.fetchChats()
  showPromiseModal.value = true
}

const unpromise = (e) => {
  if (e) {
    e.preventDefault()
    e.stopPropagation()
  }
  showRenegeModal.value = true
}

const edit = async (e) => {
  if (e) {
    e.preventDefault()
    e.stopPropagation()
  }
  await messageStore.fetch(props.id, true)
  editRefused.value = null
  showEditModal.value = true
}

const repost = async (e) => {
  if (e) {
    e.preventDefault()
    e.stopPropagation()
  }

  // Repost may be triggered via ?action=repost before the store has loaded
  // the message (e.g. direct link from an email). Sentry 7421179445 caught
  // message.value.id crashing here — fetch if missing.
  const msg = message.value || (await messageStore.fetch(props.id, true))
  if (!msg) return

  await composeStore.clearMessages()

  await composeStore.setMessage(
    0,
    {
      id: msg.id,
      savedBy: msg.fromuser,
      item: msg.item?.name.trim(),
      description: msg.textbody?.trim() || null,
      availablenow: msg.availablenow,
      type: msg.type,
      repostof: props.id,
      deadline: null,
    },
    me
  )

  if (msg.location?.name) {
    const locs = await locationStore.typeahead(msg.location.name)
    composeStore.postcode = locs[0]
  }

  // Set the group from the original message so the dropdown shows the correct
  // group rather than falling back to groupsnear[0] or a stale localStorage value.
  // For multi-group originals, default to the most-recent arrival — the user
  // can still change it in the compose dropdown.
  if (msg.groups?.length > 0) {
    const mostRecent = [...msg.groups].sort(
      (a, b) => new Date(b.arrival || 0) - new Date(a.arrival || 0)
    )[0]
    composeStore.group = mostRecent.groupid
  }

  await composeStore.setAttachmentsForMessage(0, msg.attachments)
  router.push(msg.type === 'Offer' ? '/give' : '/ask')
}

// The post in the store was read before the refusal. Read it again so Edit is
// not offered while the community's setting forbids the change.
const onEditRefused = async (words) => {
  editRefused.value =
    words ||
    "We couldn't save that change. Your community doesn't let you change the words or photos of a post once it's live."
  await messageStore.fetch(props.id, true)
}

const hidden = () => {
  showEditModal.value = false
  messageStore.fetch(props.id)
}

// Watchers
watch(
  message,
  (newVal) => {
    if (newVal?.promises) {
      newVal.promises.forEach((p) => userStore.fetch(p.userid))
    }
    if (newVal?.replycount === 1) {
      expanded.value = true
    }
  },
  { immediate: true }
)

watch(
  replies,
  (newVal) => {
    if (newVal?.length === 1) {
      expanded.value = true
    }
  },
  { immediate: true }
)

watch(replyuserids, (newVal) => {
  newVal.forEach((uid) => userStore.fetch(uid))
})

onMounted(async () => {
  expanded.value = props.expand

  // Auto-open edit modal for extend action
  if (props.action === 'extend') {
    await messageStore.fetch(props.id, true)
    showEditModal.value = true
  }

  // Auto-open outcome modal for withdraw/completed actions
  if (props.action === 'withdraw') {
    outcomeType.value = 'Withdrawn'
    showOutcomeModal.value = true
  } else if (props.action === 'completed') {
    const msg = message.value || (await messageStore.fetch(props.id, true))
    outcomeType.value = msg?.type === 'Offer' ? 'Taken' : 'Received'
    showOutcomeModal.value = true
  } else if (props.action === 'repost') {
    repost()
  } else if (props.action === 'promise') {
    // The Promised button in the chase-up and auto-repost mails lands here. Only an Offer with no
    // outcome can be promised; for anything else we just show the post.
    const msg = message.value || (await messageStore.fetch(props.id, true))

    if (msg?.type === 'Offer' && !msg?.outcomes?.length) {
      await chatStore.fetchChats()
      showPromiseModal.value = true
    }
  }
})
</script>

<style scoped lang="scss">
@import 'bootstrap/scss/functions';
@import 'bootstrap/scss/variables';
@import 'bootstrap/scss/mixins/_breakpoints';
@import 'assets/css/_color-vars.scss';

.my-message-mobile {
  margin-bottom: 16px;
  min-height: 1px;
}

/* Wrapper clips content to rounded shape, so the photo fills to the outer
   edge. On mobile the card is full width and runs square, edge to edge;
   corners are rounded only at lg+, where the card floats in the page. */
.message-card-border {
  position: relative;
  border-radius: 0;
  overflow: hidden;
  box-shadow: var(--shadow-md);
  margin-bottom: 16px;

  @include media-breakpoint-up(lg) {
    border-radius: var(--radius-md, 0.5rem);
    margin-bottom: 12px;
  }
}

/* The shadow carries the post's own colour, which ties the body of the card
   back to its header and marks where the card ends. */
.message-card-border--offer {
  box-shadow:
    0 5px 18px rgba($color-header, 0.7),
    0 1px 4px rgba($color-header, 0.55);
}

.message-card-border--wanted {
  box-shadow:
    0 5px 18px rgba(darken($color-blue--light, 20%), 0.7),
    0 1px 4px rgba(darken($color-blue--light, 20%), 0.55);
}

.message-card {
  background: white;
  overflow: hidden;
}

/* At lg+ the photo is as tall as the details beside it, and never less than a
   square. A fixed height left a blank strip under the photo whenever the
   details wrapped onto more lines. */
.photo-section {
  @include media-breakpoint-up(lg) {
    display: flex;
    width: 200px;
    min-height: 200px;
    flex-shrink: 0;
  }
}

.content-row {
  @include media-breakpoint-up(lg) {
    display: flex;
    align-items: stretch;
  }
}

.photo-area {
  position: relative;
  width: 100%;
  height: 0;
  padding-bottom: 50%;
  background: $color-gray--light;
  overflow: hidden;

  @include media-breakpoint-up(lg) {
    width: 200px;
    height: auto;
    min-height: 200px;
    padding-bottom: 0;
  }
}

.photo-container {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
  height: 100%;
  cursor: pointer;

  @include media-breakpoint-up(lg) {
    width: 200px;
    height: 100%;
  }
}

:deep(.photo-image),
:deep(picture),
:deep(picture img) {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  position: absolute;
  top: 0;
  left: 0;
}

.no-photo-placeholder {
  @include media-breakpoint-up(lg) {
    position: absolute;
    top: 0;
    left: 0;
    width: 200px;
    height: 100%;
  }
}

.photo-counter {
  position: absolute;
  top: 0.5rem;
  right: 0.5rem;
  background: rgba(0, 0, 0, 0.6);
  color: white;
  padding: 0.2rem 0.5rem;
  border-radius: 1rem;
  font-size: 0.75rem;
  z-index: 11;
  display: flex;
  align-items: center;
  pointer-events: none;
}

/* Desktop details panel */
.desktop-details {
  flex: 1;
  min-width: 0;
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  overflow: hidden;
  container-type: inline-size;
  container-name: details-panel;
}

.desktop-edit-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 10px;
  border: 1px solid var(--color-gray-400, #ced4da);
  border-radius: var(--radius-xl, 1.25rem);
  background: $color-gray--lighter;
  color: var(--color-gray-700, #495057);
  font-size: 0.8rem;
  cursor: pointer;
  white-space: nowrap;
  flex-shrink: 0;
  transition: all var(--transition-normal);

  @include media-breakpoint-between(lg, xxl) {
    padding: 4px 8px;

    .desktop-edit-label {
      display: none;
    }
  }

  &:hover {
    background: darken($color-gray--lighter, 10%);
  }
}

.desktop-header-row {
  display: flex;
  align-items: flex-start;
  gap: 6px;
}

.desktop-title-area {
  flex: 1;
  min-width: 0;
}

.desktop-title-row {
  display: flex;
  align-items: baseline;
  gap: 6px;
  flex-wrap: wrap;

  /* Below xxl the panel is narrow — reduce subject font size slightly */
  @include media-breakpoint-between(lg, xxl) {
    .desktop-subject {
      font-size: 0.95rem;
    }
  }
}

.desktop-tag {
  flex-shrink: 0;
}

:deep(.desktop-tag .tagbadge) {
  font-size: 0.75rem;
}

.desktop-subject {
  font-weight: 700;
  font-size: 1.1rem;
  color: $color-gray--darker;
  line-height: 1.3;
}

.desktop-info {
  font-size: 0.78rem;
  color: $color-gray--normal;
  margin-top: 2px;
  display: flex;
  align-items: center;
  gap: 2px;
  flex-wrap: wrap;
  line-height: 1.4;
}

.desktop-sep {
  margin: 0 3px;
  opacity: 0.5;
}

.desktop-group-link {
  color: $color-gray--normal;
  text-decoration: none;

  &:hover {
    text-decoration: underline;
  }
}

.desktop-id-link {
  color: $color-gray--base;
  text-decoration: none;
  font-size: 0.8rem;

  &:hover {
    text-decoration: underline;
  }
}

.desktop-promised {
  display: flex;
  align-items: center;
  padding: 6px 10px;
  background: $color-blue--x-light;
  border-radius: var(--radius-sm, 0.375rem);
  font-size: 0.85rem;
  color: $color-blue--1;
}

.desktop-no-replies {
  margin: 0;
  font-size: 0.85rem;
  color: $color-gray--normal;
}

.desktop-actions {
  display: flex;
  gap: 5px;
  flex-wrap: wrap;
  margin-top: auto;
  padding-top: 8px;
  border-top: 1px solid $color-gray--lighter;
}

.no-photo-placeholder {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  display: flex;
  align-items: center;
  justify-content: center;

  &.offer-gradient {
    background:
      radial-gradient(
        ellipse at 30% 20%,
        rgba(129, 199, 132, 0.9) 0%,
        transparent 50%
      ),
      radial-gradient(
        ellipse at 70% 80%,
        rgba(56, 142, 60, 0.8) 0%,
        transparent 50%
      ),
      linear-gradient(160deg, #66bb6a 0%, #43a047 50%, #2e7d32 100%);

    .placeholder-pattern {
      background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='70' height='70' viewBox='0 0 70 70'%3E%3Ctext x='35' y='52' font-family='Arial,sans-serif' font-size='50' font-weight='bold' fill='white' fill-opacity='0.12' text-anchor='middle'%3E?%3C/text%3E%3C/svg%3E");
      background-size: 70px 70px;
    }
  }

  &.wanted-gradient {
    background:
      radial-gradient(
        ellipse at 25% 25%,
        rgba(144, 202, 249, 0.9) 0%,
        transparent 45%
      ),
      radial-gradient(
        ellipse at 75% 75%,
        rgba(66, 165, 245, 0.7) 0%,
        transparent 45%
      ),
      linear-gradient(160deg, #64b5f6 0%, #42a5f5 50%, #1e88e5 100%);

    .placeholder-pattern {
      background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='70' height='70' viewBox='0 0 70 70'%3E%3Ctext x='35' y='52' font-family='Arial,sans-serif' font-size='50' font-weight='bold' fill='white' fill-opacity='0.12' text-anchor='middle'%3E?%3C/text%3E%3C/svg%3E");
      background-size: 70px 70px;
    }
  }
}

.placeholder-pattern {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
}

.icon-circle {
  width: 50px;
  height: 50px;
  border-radius: 50%;
  background: rgba(255, 255, 255, 0.2);
  display: flex;
  align-items: center;
  justify-content: center;
  backdrop-filter: blur(4px);
}

.placeholder-icon {
  font-size: 1.5rem;
  color: rgba(255, 255, 255, 0.9);
}

.status-overlay {
  position: absolute;
  z-index: 10;
  transform: rotate(15deg) translate(-50%, -50%);
  top: 50%;
  left: 50%;
  width: 60%;
  max-width: 160px;
  height: auto;
  pointer-events: none;
}

.unpromise-btn {
  background: $color-orange--dark;
  border: none;
  border-radius: var(--radius-sm, 0.375rem);
  color: white;
  padding: 2px 10px;
  font-size: 0.75rem;
  cursor: pointer;
  transition: background var(--transition-normal);

  &:hover {
    background: darken($color-orange--dark, 10%);
  }
}

.photo-actions {
  display: flex;
  gap: 6px;
  flex-shrink: 0;
  margin-left: 8px;
}

.photo-action-btn {
  width: 28px;
  height: 28px;
  border-radius: 50%;
  border: none;
  background: rgba(255, 255, 255, 0.25);
  color: white;
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all var(--transition-normal);

  &:hover {
    background: rgba(255, 255, 255, 0.4);
  }

  svg {
    font-size: 0.75rem;
  }
}

/* Mobile title bar. Sits above the photo rather than over it, so the top of
   each card is a solid band of colour and neighbouring posts cannot run
   together. Colour comes from the post type via .message-card-border--*. */
.title-bar {
  padding: 0.4rem 0.6rem 0.45rem;
  background: $color-gray--normal;
  color: white;
}

/* Both shades are dark enough for white text to clear WCAG AA: 7.1:1 on the
   green, 6.8:1 on the blue. Keep them dark if they are ever changed. */
.message-card-border--offer .title-bar {
  background: $color-header;
}

.message-card-border--wanted .title-bar {
  background: darken($color-blue--light, 20%);
}

.title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.title-content {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  flex: 1;
  min-width: 0;
}

.title-tag {
  flex-shrink: 0;
}

/* Solid white with the bar colour reversed out of it. On a coloured bar this
   stays legible and reads as a label rather than a second badge. */
:deep(.title-tag.tagbadge) {
  font-size: 0.6rem;
  background-color: white;
  color: $color-header;

  /* The tag is always all-caps, so it has no descenders, and the descent space
     the line box reserves sits empty below the baseline. The padding is 1px
     heavier on top to cancel that out, which puts equal space above and below
     the glyphs. Keep it asymmetric. */
  display: inline-flex;
  align-items: center;
  line-height: 1;
  padding: 4.5px 7px 3.5px;
}

.message-card-border--wanted :deep(.title-tag.tagbadge) {
  color: darken($color-blue--light, 20%);
}

/* One line, so the bar is a fixed height and every card matches. */
.title-subject {
  font-size: 0.95rem;
  font-weight: 600;
  line-height: 1.25;
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Outside .title-subject, or the ellipsis would eat it. */
.title-count {
  flex-shrink: 0;
  font-size: 0.55rem;
}

/* Every child shares one font size and one line-height. In a centre-aligned
   flex row a smaller child would get a shorter box and sit off from the text
   beside it, so do not set a size on an individual item here. */
.title-meta {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  overflow: hidden;
  gap: 4px;
  margin-top: 2px;
  font-size: 0.68rem;
  line-height: 1;
  opacity: 0.95;

  :deep(*) {
    line-height: 1;
  }

  /* The row stays on one line whatever it holds, so the bar is a fixed
     height. The community list is the only part that can grow, so it is the
     only part that gives way; everything else holds its width. */
  > * {
    flex-shrink: 0;
  }

  /* Lay the list out as a row of its own so a long community name can
     ellipsis without taking the "+N more" toggle with it. */
  :deep(.show-more) {
    display: flex;
    align-items: center;
    min-width: 0;
    flex-shrink: 1;
  }

  :deep(.show-more__item) {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  /* ShowMore's "+N more" toggle is a Bootstrap link button. On the bar it
     takes the white of the text around it, with an underline to keep it
     reading as something you can tap. Size is inherited so it lines up with
     the rest of the row. */
  :deep(.show-more__toggle) {
    --bs-btn-color: #fff;
    --bs-btn-hover-color: #fff;
    --bs-btn-active-color: #fff;
    color: white;
    font-size: inherit;
    text-decoration: underline;
    flex-shrink: 0;
    white-space: nowrap;
  }
}

.group-link {
  color: white;
  text-decoration: none;

  &:hover {
    text-decoration: underline;
  }
}

.title-sep {
  opacity: 0.6;
}

.group-time {
  opacity: 0.85;
}

.post-id-link {
  /* 0.8 alpha clears AA on the bar. Font size is inherited from .title-meta
     so it lines up with the text beside it. */
  color: rgba(255, 255, 255, 0.8);
  text-decoration: none;
  transition: all var(--transition-fast);

  &:hover {
    color: white;
    text-decoration: underline;
  }
}

.action-buttons {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 6px;
  padding: 10px 12px;
  border-bottom: 1px solid $color-gray--lighter;
}

.action-buttons-left {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.action-buttons-right {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  flex-shrink: 0;
}

.action-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 6px 12px;
  border: none;
  border-radius: var(--radius-xl, 1.25rem);
  corner-shape: round;
  font-size: 0.8rem;
  font-weight: 500;
  cursor: pointer;
  transition: all var(--transition-normal);

  &--primary {
    background: $color-green-background;
    color: white;

    &:hover {
      background: darken($color-green-background, 10%);
    }
  }

  &--secondary {
    background: $color-blue--bright;
    color: white;

    &:hover {
      background: darken($color-blue--bright, 10%);
    }
  }

  &--warning {
    background: $color-orange--dark;
    color: white;

    &:hover {
      background: darken($color-orange--dark, 10%);
    }
  }

  &--light {
    background: $color-gray--lighter;
    color: var(--color-gray-700, #495057);
    border: 1px solid var(--color-gray-400, #ced4da);

    &:hover {
      background: darken($color-gray--lighter, 10%);
    }
  }
}

/* Shrink action buttons when the details panel content box is narrow (must come after .action-btn base styles) */
@container details-panel (max-width: 400px) {
  .desktop-actions {
    gap: 3px;
  }

  .action-btn {
    padding: 5px 7px;
    font-size: 0.72rem;
    gap: 3px;
  }
}

.replies-section {
  padding: 0;
}

.replies-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 12px 14px;
  cursor: pointer;
  background: lighten($color-green-background, 45%);
  border-left: 4px solid $color-green-background;
  transition: all var(--transition-fast);

  &:hover {
    background: lighten($color-green-background, 40%);
  }

  @include media-breakpoint-up(lg) {
    background: $color-gray--lighter;
    border-left: none;
    border-top: 1px solid $color-gray--light;
    padding: 8px 14px;

    &:hover {
      background: darken($color-gray--lighter, 5%);
    }
  }
}

.replies-avatars {
  display: flex;
  align-items: center;
  height: 36px;
}

.reply-avatar {
  margin-left: -8px;
  position: relative;
  width: 32px;
  height: 32px;

  &:first-child {
    margin-left: 0;
  }

  :deep(.ProfileImage__container) {
    width: 32px !important;
    height: 32px !important;
  }

  :deep(.profile) {
    width: 32px !important;
    height: 32px !important;
    display: block !important;
  }

  :deep(.circle) {
    width: 32px !important;
    height: 32px !important;
    border: 2px solid white;
    border-radius: 50%;
    box-shadow: var(--shadow-sm);
    overflow: hidden;
    display: block !important;
  }

  :deep(picture) {
    width: 32px !important;
    height: 32px !important;
    display: block !important;
    border: 2px solid white;
    border-radius: 50%;
    box-shadow: var(--shadow-sm);
    overflow: hidden;
  }

  :deep(img) {
    width: 100% !important;
    height: 100% !important;
    object-fit: cover;
    display: block !important;
    border: none !important;
    border-radius: 50%;
  }

  :deep(.generated-avatar) {
    width: 32px !important;
    height: 32px !important;
    min-width: 32px !important;
    min-height: 32px !important;
    border: 2px solid white;
    border-radius: 50%;
    box-shadow: var(--shadow-sm);
    overflow: hidden;

    svg {
      width: 32px !important;
      height: 32px !important;
      display: block !important;
    }
  }
}

.more-count {
  width: 32px;
  height: 32px;
  border-radius: 50%;
  background: $color-green-background;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 0.75rem;
  font-weight: 600;
  color: white;
  margin-left: 4px;
  border: 2px solid white;
  box-shadow: var(--shadow-sm);
  z-index: 10;
  position: relative;
}

.replies-text {
  display: flex;
  align-items: center;
  gap: 8px;
  background: $color-green-background;
  color: white;
  padding: 8px 14px;
  border-radius: var(--radius-xl, 1.25rem);
  font-weight: 600;
}

.replies-count {
  font-size: 0.85rem;
  font-weight: 600;
}

.expand-icon {
  color: white;
}

.replies-list {
  padding: 0 12px 12px;
}

.no-replies {
  padding: 12px;
  text-align: center;
}

.replies-slide-enter-active,
.replies-slide-leave-active {
  transition: all var(--transition-slow);
  overflow: hidden;
}

.replies-slide-enter-from,
.replies-slide-leave-to {
  opacity: 0;
  max-height: 0;
  transform: translateY(-10px);
}

.replies-slide-enter-to,
.replies-slide-leave-from {
  opacity: 1;
  max-height: 2000px;
  transform: translateY(0);
}

/* The title opens the post's text. As a button it keeps the look it had as a heading. */
.title-toggle {
  background: none;
  border: 0;
  padding: 0;
  margin: 0;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.title-toggle-icon {
  flex-shrink: 0;
  margin-left: 0.25rem;
  opacity: 0.8;
}

.my-message-text {
  padding: 0.5rem 0.75rem;
  border-top: 1px solid $color-gray--light;
  overflow-wrap: anywhere;
}
</style>
