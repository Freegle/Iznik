<template>
  <div v-if="user" class="profile-mobile">
    <!-- Hero Section -->
    <div class="hero-section">
      <!-- Profile Image -->
      <div class="profile-image-container">
        <ProfileImage
          :image="user.profile?.path"
          :name="user.displayname"
          class="profile-image"
          is-thumbnail
          size="xl"
        />
        <div v-if="user.supporter" class="supporter-badge">
          <v-icon icon="heart" />
        </div>
      </div>

      <!-- User Name -->
      <h1 class="user-name">{{ user.displayname }}</h1>
      <nuxt-link v-if="mod" :to="`/profile/${id}`" class="member-id"
        >#{{ id }}</nuxt-link
      >

      <!-- Freegler Since -->
      <div class="member-since">
        Freegler since {{ dateonly(user.added) }}
        <span v-if="user?.showmod" class="volunteer-badge">
          <v-icon icon="leaf" /> Volunteer
        </span>
      </div>

      <!-- Location and distance -->
      <div v-if="locationName || milesaway" class="location-row">
        <v-icon icon="map-marker-alt" class="location-icon" />
        <span class="location-text">
          <span v-if="locationName">{{ locationName }}</span>
          <span v-if="locationName && milesaway" class="location-separator"
            >·</span
          >
          <span
            v-if="milesaway"
            :title="milesIsRoad ? DISTANCE_TOOLTIP_ROAD : DISTANCE_TOOLTIP"
            >{{ milesaway }}</span
          >
        </span>
      </div>

      <!-- Reply time pill -->
      <div v-if="replyTimeText" class="reply-pill">
        <v-icon icon="clock" /> {{ replyTimeText }}
      </div>

      <!-- Stats Box -->
      <div class="stats-box">
        <div class="stats-box-title">
          <span class="stats-box-title-text">IN THE LAST 90 DAYS</span>
        </div>
        <div class="stats-row">
          <!-- These two open the posts they count. Replies and collections are
               about other people's posts, so those stay as plain numbers. -->
          <component
            :is="stat.count ? 'button' : 'div'"
            v-for="stat in postStats"
            :key="stat.type"
            class="stat-item"
            :class="[stat.class, { 'stat-item--button': stat.count }]"
            :type="stat.count ? 'button' : null"
            :aria-expanded="stat.count ? String(openPosts === stat.type) : null"
            @click="stat.count && togglePosts(stat.type)"
          >
            <span class="stat-value">{{ stat.count }}</span>
            <span class="stat-label">
              {{ stat.label }}
              <v-icon
                v-if="stat.count"
                :icon="openPosts === stat.type ? 'chevron-up' : 'chevron-down'"
              />
            </span>
          </component>
          <div class="stat-item stat-replies">
            <span class="stat-value">{{ user.info?.replies || 0 }}</span>
            <span class="stat-label">Replies</span>
          </div>
          <div class="stat-item stat-collected">
            <span class="stat-value">{{ user.info?.collected || 0 }}</span>
            <span class="stat-label">Collected</span>
          </div>
        </div>
      </div>

      <!-- Action Buttons -->
      <div class="action-buttons">
        <UserRatings :id="id" size="md" :disabled="!myid" class="ratings" />
        <!-- Most messages sent from a profile are about one of the person's
             posts, so when they have some up the button asks which one first
             (#11). The ChatButton does the chat opening; our own button goes in
             its slot so the question comes before it. -->
        <ChatButton
          v-if="myid && id !== myid"
          ref="chatButton"
          :userid="id"
          size="md"
          title="Message"
          variant="primary"
        >
          <b-button
            size="md"
            variant="primary"
            class="message-btn"
            @click="onMessageClick"
          >
            <v-icon icon="comments" />
            <span class="ms-1">Message</span>
          </b-button>
        </ChatButton>
      </div>
      <PostSelectionModal
        v-if="showPostSelection"
        :posts="activePosts"
        :name="user.displayname"
        :sending="sending"
        :error="sendError"
        @select="onPostSelected"
        @other="onSomethingElse"
        @hidden="showPostSelection = false"
      />
    </div>

    <!-- Content Section -->
    <div class="content-section">
      <!-- The posts behind the number that was tapped -->
      <div v-if="openPosts" ref="countedSection" class="posts-section counted">
        <div class="section-header">
          <v-icon
            :icon="openPosts === 'Offer' ? 'gift' : 'shopping-cart'"
            :class="['section-icon', openPosts.toLowerCase()]"
          />
          <span
            >{{ openPosts === 'Offer' ? 'OFFERs' : 'WANTEDs' }} in the last 90
            days</span
          >
        </div>
        <div v-if="countedFailed" class="no-posts">
          Sorry, these posts didn't load. Please try again.
        </div>
        <div v-else-if="!countedPosts" class="no-posts">Loading...</div>
        <ProfilePostList
          v-else-if="countedOpen.length"
          :key="openPosts"
          :posts="countedOpen"
        />
        <div v-else class="no-posts">None to show</div>
      </div>

      <!-- Supporter Notice -->
      <div v-if="user.supporter" class="supporter-notice">
        <v-icon icon="heart" />
        <span>Kindly supports Freegle with donations of time or money</span>
      </div>

      <!-- About Me -->
      <div v-if="aboutme" class="about-section">
        <div class="section-label">ABOUT ME</div>
        <blockquote class="about-quote">"{{ aboutme }}"</blockquote>
      </div>

      <!-- Expected replies warning -->
      <div v-if="user.expectedreplies" class="expected-replies-warning">
        <v-icon icon="exclamation-triangle" />
        {{ expectedrepliesText }} still waiting for a reply
      </div>

      <!-- Active OFFERs -->
      <div class="posts-section">
        <div class="section-header">
          <v-icon icon="gift" class="section-icon offer" />
          <span>{{ activeOFFERCount }}</span>
        </div>
        <div v-if="activeOffers.length" class="posts-grid">
          <MessageList
            :messages-for-list="activeOffers"
            selected-type="Offer"
            :jobs="false"
          />
        </div>
        <div v-else class="no-posts">None at the moment</div>
      </div>

      <!-- Active WANTEDs -->
      <div class="posts-section">
        <div class="section-header">
          <v-icon icon="shopping-cart" class="section-icon wanted" />
          <span>{{ activeWANTEDCount }}</span>
        </div>
        <div v-if="activeWanteds.length" class="posts-grid">
          <MessageList
            :messages-for-list="activeWanteds"
            selected-type="Wanted"
            :jobs="false"
          />
        </div>
        <div v-else class="no-posts">None at the moment</div>
      </div>
    </div>
  </div>
</template>

<script setup>
import pluralize from 'pluralize'
import { ref, computed, defineAsyncComponent, nextTick } from 'vue'
import { useUserStore } from '~/stores/user'
import { milesAway } from '~/composables/useDistance'
import { DISTANCE_TOOLTIP, DISTANCE_TOOLTIP_ROAD } from '~/constants'
import { roadDistance, roadMilesRounded } from '~/composables/useDriveDistance'
import { useMessageStore } from '~/stores/message'
import { twem } from '~/composables/useTwem'
import { useMe } from '~/composables/useMe'
import { dateonly } from '~/composables/useTimeFormat'
import ProfileImage from '~/components/ProfileImage'
import UserRatings from '~/components/UserRatings'
import ChatButton from '~/components/ChatButton'
import PostSelectionModal from '~/components/PostSelectionModal'
import ProfilePostList from '~/components/ProfilePostList'

const MessageList = defineAsyncComponent(
  () => import('~/components/MessageList.vue')
)

const props = defineProps({
  id: {
    type: Number,
    required: true,
  },
})

const userStore = useUserStore()
const messageStore = useMessageStore()
const { me, myid, mod } = useMe()

// Get active messages
const messages = await messageStore.fetchByUser(props.id, true, true)

// Load them into store
messages.forEach((message) => {
  messageStore.fetch(message.id)
})

// Get public location
await userStore.fetchPublicLocation(props.id)

const user = computed(() => {
  return props.id ? userStore?.byId(props.id) : null
})

const publicLocation = computed(() => {
  return props.id ? userStore?.publicLocationById(props.id) : null
})

function active(type) {
  const ret = []
  for (const message of messages) {
    if (message.type === type && !message.successful) {
      ret.push(message)
    }
  }
  return ret
}

// The OFFERs and WANTEDs counts open the posts they count, finished ones too.
const DAYS_COUNTED = 90
const postStats = computed(() => [
  {
    type: 'Offer',
    label: 'OFFERs',
    class: 'stat-offers',
    count: user.value?.info?.offers || 0,
  },
  {
    type: 'Wanted',
    label: 'WANTEDs',
    class: 'stat-wanteds',
    count: user.value?.info?.wanteds || 0,
  },
])
const openPosts = ref(null)
const countedPosts = ref(null)
const countedFailed = ref(false)
const countedSection = ref(null)

// The number (GetUserInfo) goes by messages.arrival, which the API does not send. `date` stands in for it:
// on live data it gave the same total for all but one of 1,497 members. The `arrival` it does send is the
// group's, which a repost moves.
const countedOpen = computed(() => {
  const day = new Date(Date.now() - DAYS_COUNTED * 24 * 60 * 60 * 1000)
  const since = Date.parse(day.toISOString().substring(0, 10))

  // Our own list also has posts waiting for a moderator, which are not counted.
  return (countedPosts.value || [])
    .filter(
      (post) =>
        post.type === openPosts.value &&
        (!post.collection || post.collection === 'Approved') &&
        Date.parse(post.date) > since
    )
    .sort((a, b) => Date.parse(b.date) - Date.parse(a.date))
})

async function togglePosts(type) {
  if (openPosts.value === type) {
    openPosts.value = null
    return
  }

  openPosts.value = type

  if (!countedPosts.value) {
    countedFailed.value = false

    try {
      countedPosts.value = await messageStore.fetchAllByUser(props.id)
    } catch (e) {
      countedFailed.value = true
    }
  }

  await nextTick()
  countedSection.value?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
}

const activeOffers = computed(() => active('Offer'))
const activeWanteds = computed(() => active('Wanted'))
// The posts a message can be about. The list from fetchByUser carries ids and
// types; the subjects, promises and deadlines arrive with the full records the
// loop above fetches into the store, so read them from there. A post the member
// could not reply to from its own page (promised to somebody else, finished, or
// past its deadline) is left out, so this route cannot get round those checks.
const activePosts = computed(() =>
  [...activeOffers.value, ...activeWanteds.value]
    .filter((post) => {
      const full = messageStore.byId(post.id)
      if (post.hasoutcome || full?.outcomes?.length) {
        return false
      }
      if (full?.promised && !full?.promisedtoyou) {
        return false
      }
      if (full?.deadline && new Date(full.deadline).getTime() < Date.now()) {
        return false
      }
      return true
    })
    .map((post) => {
      const full = messageStore.byId(post.id)
      return {
        id: post.id,
        type: post.type,
        subject:
          full?.subject ||
          post.subject ||
          (post.type === 'Offer' ? 'An OFFER' : 'A WANTED'),
      }
    })
)

// Messaging them: ask which post it is about when they have any up (#11).
// A ctrl-click, cmd-click or middle-click wants a new tab, which the question
// cannot follow into, so that opens the chat directly as before.
const chatButton = ref(null)
const showPostSelection = ref(false)
const sending = ref(false)
const sendError = ref(null)

function onMessageClick(event) {
  const openInNewTab = Boolean(
    event && (event.ctrlKey || event.metaKey || event.button === 1)
  )

  if (activePosts.value.length && !openInNewTab) {
    showPostSelection.value = true
  } else {
    chatButton.value?.openChat(null, null, null, openInNewTab)
  }
}

// The question stays open until the chat is on screen, so a send that fails
// leaves the message where they typed it with a note, rather than losing it.
async function openChatFromQuestion(text, msgid) {
  if (sending.value) {
    return
  }

  sending.value = true
  sendError.value = null

  try {
    await chatButton.value?.openChat(null, text, msgid, false, false, 'profile')
  } catch (e) {
    sendError.value = "Sorry, that didn't send. Please try again."
  } finally {
    sending.value = false
  }
}

function onPostSelected({ id, text }) {
  // Sent as a reply to the post, so it arrives as an "interested" message
  // that names the post, the same as replying from the post itself.
  return openChatFromQuestion(text, id)
}

function onSomethingElse() {
  return openChatFromQuestion(null, null)
}

const aboutme = computed(() => {
  return user.value?.aboutme ? twem(user.value.aboutme.text) : null
})

const expectedrepliesText = computed(() => {
  return pluralize('freegler', user.value?.expectedreplies, true)
})

const roadDist = computed(() => {
  if (!user.value?.lat && !user.value?.lng) {
    return null
  }
  return roadDistance(user.value.lat, user.value.lng).value
})

const milesIsRoad = computed(() => roadDist.value?.miles != null)

const milesaway = computed(() => {
  const road = roadDist.value
  if (road?.miles != null) {
    return (
      'about ' +
      pluralize('mile', roadMilesRounded(road.miles), true) +
      ' by road'
    )
  }
  const dist = milesAway(
    me.value?.lat,
    me.value?.lng,
    user.value?.lat,
    user.value?.lng
  )
  return dist ? pluralize('mile', dist, true) : null
})

const activeOFFERCount = computed(() => {
  return pluralize('active OFFER', activeOffers.value.length, true)
})

const activeWANTEDCount = computed(() => {
  return pluralize('active WANTED', activeWanteds.value.length, true)
})

// Location name for display
const locationName = computed(() => {
  if (!publicLocation.value) return null
  return publicLocation.value.location || publicLocation.value.groupname || null
})

// Compact reply time text for pill display
const replyTimeText = computed(() => {
  if (!user.value?.info?.replytime) return null
  const secs = user.value.info.replytime
  let time
  if (secs < 60) {
    time = Math.round(secs) + 's'
  } else if (secs < 60 * 60) {
    time = Math.round(secs / 60) + 'm'
  } else if (secs < 24 * 60 * 60) {
    time = Math.round(secs / 60 / 60) + 'h'
  } else {
    time = Math.round(secs / 60 / 60 / 24) + 'd'
  }
  return `Replies ~${time}`
})
</script>

<style scoped lang="scss">
@import 'assets/css/_color-vars.scss';

.profile-mobile {
  min-height: 100vh;
  background: $color-white;
  max-width: 800px;
  margin: 0 auto;
}

// Hero Section
.hero-section {
  background: $color-white;
  padding: 0.75rem 1rem 1rem;
  display: flex;
  flex-direction: column;
  align-items: center;
  position: relative;
  border-bottom: 1px solid $color-gray-3;
}

.profile-image-container {
  position: relative;
  margin-bottom: 0.5rem;
}

.profile-image {
  :deep(.ProfileImage__container) {
    width: 100px;
    height: 100px;
  }

  :deep(img),
  :deep(picture img) {
    width: 100px !important;
    height: 100px !important;
    min-width: 100px !important;
    min-height: 100px !important;
    max-width: 100px !important;
    max-height: 100px !important;
    border: 3px solid $color-gray-3 !important;
  }

  :deep(.generated-avatar) {
    width: 100px !important;
    height: 100px !important;
    border: 3px solid $color-gray-3 !important;
  }
}

.supporter-badge {
  position: absolute;
  bottom: 0;
  right: 0;
  background: gold;
  color: $color-white;
  width: 28px;
  height: 28px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 2px solid $color-white;
  font-size: 0.85rem;
}

.user-name {
  color: $color-gray--darker;
  font-size: 1.5rem;
  font-weight: 700;
  margin: 0;
  text-align: center;
}

.member-id {
  font-size: 0.75rem;
  color: $color-gray--base;
  text-align: center;
  text-decoration: none;
  transition: all var(--transition-fast);

  &:hover {
    color: var(--color-gray-600);
    text-decoration: underline;
  }
}

.member-since {
  color: var(--color-gray-600);
  font-size: 0.85rem;
  margin-top: 0.1rem;
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
  justify-content: center;
}

.volunteer-badge {
  background: $color-success;
  color: $color-white;
  padding: 0.15rem 0.5rem;
  border-radius: 1rem;
  font-size: 0.75rem;
}

// Location row
.location-row {
  display: flex;
  align-items: flex-start;
  justify-content: center;
  gap: 0.35rem;
  margin-top: 0.35rem;
  padding: 0 1rem;
}

.location-icon {
  color: var(--color-gray-600);
  font-size: 0.85rem;
  margin-top: 0.25rem;
  flex-shrink: 0;
}

.location-text {
  font-size: 0.95rem;
  color: $color-gray--darker;
  text-align: center;
  font-weight: 600;
}

.location-separator {
  margin: 0 0.25rem;
  color: $color-gray--base;
}

// Reply time pill
.reply-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  font-size: 0.8rem;
  color: $color-white;
  background: $color-success;
  padding: 0.25rem 0.65rem;
  border-radius: 1rem;
  margin-top: 0.35rem;
}

// Stats Box
.stats-box {
  position: relative;
  border: 1px solid $color-gray-3;
  margin: 0.75rem 1rem 0;
  padding: 0.75rem 0.5rem 0.5rem;
}

.stats-box-title {
  position: absolute;
  top: 0;
  left: 50%;
  transform: translate(-50%, -50%);
  background: $color-white;
  padding: 0 0.75rem;
  line-height: 1;
  border-radius: var(--radius-md, 0.5rem) var(--radius-md, 0.5rem) 0 0;
}

.stats-box-title-text {
  font-size: 0.65rem;
  font-weight: 500;
  color: $color-gray--base;
  letter-spacing: 0.1em;
  white-space: nowrap;
  display: block;
}

// Stats Row
.stats-row {
  display: flex;
  align-items: stretch;
  justify-content: center;
  gap: 0.5rem;
  padding: 0.25rem;
}

.stat-item {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  flex: 1;
  padding: 0.6rem 0.5rem;
  border-radius: var(--radius-md, 0.5rem);
}

.stat-item--button {
  border: 0;
  cursor: pointer;
}

.stat-offers {
  background: linear-gradient(
    180deg,
    rgba(40, 167, 69, 0.08) 0%,
    rgba(40, 167, 69, 0.15) 100%
  );
}

.stat-wanteds {
  background: linear-gradient(
    180deg,
    rgba(0, 123, 255, 0.08) 0%,
    rgba(0, 123, 255, 0.15) 100%
  );
}

.stat-replies {
  background: linear-gradient(
    180deg,
    rgba(255, 193, 7, 0.12) 0%,
    rgba(255, 193, 7, 0.22) 100%
  );
}

.stat-collected {
  background: linear-gradient(
    180deg,
    rgba(111, 66, 193, 0.08) 0%,
    rgba(111, 66, 193, 0.15) 100%
  );
}

.stat-value {
  font-size: 1.5rem;
  font-weight: 700;
  color: $color-success;
}

.stat-label {
  font-size: 0.7rem;
  color: var(--color-gray-600);
  text-transform: uppercase;
  letter-spacing: 0.05em;
}

// Action Buttons
.action-buttons {
  display: flex;
  align-items: center;
  gap: 1rem;
  margin-top: 0.5rem;
}

.message-btn.btn {
  font-weight: 600;
}

// Content Section
.content-section {
  padding: 1rem;
}

// Supporter Notice
.supporter-notice {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  background: #fff8dc;
  border-left: 3px solid gold;
  margin-bottom: 1rem;
  font-size: 0.85rem;
  color: #8b7355;
}

// About Section
.about-section {
  margin-bottom: 1rem;
}

.section-label {
  font-size: 0.7rem;
  font-weight: 600;
  color: var(--color-gray-600);
  letter-spacing: 0.1em;
  margin-bottom: 0.5rem;
}

.about-quote {
  background: $color-gray--lighter;
  border-left: 3px solid $color-success;
  padding: 1rem;
  margin: 0;
  font-style: italic;
  color: $color-gray--darker;
  line-height: 1.5;
}

// Expected Replies Warning
.expected-replies-warning {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  background: $color-yellow-1;
  border-left: 3px solid $color-warning;
  margin-bottom: 1rem;
  font-size: 0.85rem;
  color: $color-yellow-3;
}

// Posts Section
.posts-section {
  margin-bottom: 1rem;
}

.section-header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  background: $color-gray--lighter;
  font-weight: 600;
  color: $color-gray--darker;
  border-radius: var(--radius-md, 0.5rem) var(--radius-md, 0.5rem) 0 0;
}

.section-icon {
  &.offer {
    color: $color-success;
  }

  &.wanted {
    color: $color-secondary;
  }
}

.posts-grid {
  padding: 0.5rem;
}

.no-posts {
  padding: 1rem;
  text-align: center;
  color: var(--color-gray-600);
  font-size: 0.9rem;
}
</style>
