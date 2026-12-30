<template>
  <client-only v-if="me">
    <b-container fluid class="p-0 chitchat-page">
      <b-row class="m-0">
        <b-col cols="0" lg="3" class="p-0 pe-1">
          <VisibleWhen :at="['lg', 'xl', 'xxl']">
            <SidebarLeft show-community-events show-volunteer-opportunities />
          </VisibleWhen>
        </b-col>
        <b-col
          cols="12"
          md="8"
          offset-md="2"
          lg="6"
          offset-lg="0"
          class="newsfeedHolder p-0"
        >
          <GlobalMessage />
          <ExpectedRepliesWarning
            v-if="me && me.expectedreplies"
            :count="me.expectedreplies"
            :chats="me.expectedchats"
          />

          <!-- On a phone the post box is one line until tapped, so the first
               posts are in view; on a large screen it is always open. -->
          <div v-if="!id" class="composer-section">
            <div
              v-if="!showFullComposer"
              class="composer-card composer-collapsed"
            >
              <button
                type="button"
                class="composer-prompt"
                @click="openComposer(false)"
              >
                What's on your mind?
              </button>
              <button
                type="button"
                class="composer-camera"
                aria-label="Post a photo"
                @click="openComposer(true)"
              >
                <v-icon icon="camera" />
              </button>
            </div>
            <div v-else class="composer-card">
              <div v-if="!compact" class="composer-header">
                <v-icon icon="comments" class="header-icon" />
                <span class="header-title">Start a conversation</span>
              </div>
              <div class="composer-content">
                <AutoHeightTextarea
                  id="startThread"
                  ref="composerTextarea"
                  v-model="startThread"
                  rows="2"
                  max-rows="8"
                  placeholder="What's on your mind?"
                  class="composer-textarea"
                />
                <NoticeMessage
                  v-if="showGiveAsk"
                  ref="giveAsk"
                  variant="warning"
                  class="mt-2"
                >
                  <p>
                    If you're giving something away or looking for something,
                    please click here. Chitchat is for other discussion.
                  </p>
                  <div class="d-flex justify-content-between flex-wrap w-100">
                    <div class="post__button d-flex justify-content-around">
                      <b-button to="/give" variant="primary">
                        Give stuff
                      </b-button>
                    </div>
                    <div class="post__button d-flex justify-content-around">
                      <b-button to="/ask" variant="secondary">
                        Ask for stuff
                      </b-button>
                    </div>
                  </div>
                </NoticeMessage>
                <OurUploadedImage
                  v-if="ouruid"
                  format="webp"
                  fit="cover"
                  :src="ouruid"
                  :modifiers="imagemods"
                  alt="ChitChat Photo"
                  width="100"
                  class="mt-2 uploaded-preview"
                />
                <OurUploader
                  v-if="uploading"
                  v-model="currentAtts"
                  class="bg-white m-0 mt-2"
                  type="Newsfeed"
                />
                <div class="composer-actions">
                  <button class="action-btn photo-btn" @click="photoAdd">
                    <v-icon icon="camera" />
                    <span>Photo</span>
                  </button>
                  <button
                    class="action-btn post-btn"
                    :disabled="!startThread?.trim()"
                    @click="postIt"
                  >
                    <v-icon icon="paper-plane" />
                    <span>Post</span>
                  </button>
                </div>
                <p class="composer-hint">
                  <v-icon icon="globe-europe" class="hint-icon" />
                  Public · Be kind, we may moderate
                </p>
              </div>
            </div>

            <div v-if="compact" class="filter-chips">
              <button
                type="button"
                class="filter-chip filter-chip--distance"
                :aria-expanded="showDistance ? 'true' : 'false'"
                aria-controls="chitchat-distance-section"
                @click="showDistance = !showDistance"
              >
                <v-icon icon="map-marker-alt" class="filter-chip__icon" />
                {{ distanceLabel }}
                <v-icon
                  :icon="showDistance ? 'chevron-up' : 'chevron-down'"
                  class="filter-chip__caret"
                />
              </button>
              <button
                v-if="chitChatMod"
                type="button"
                class="filter-chip filter-chip--newsletters"
                :class="{ 'filter-chip--on': allNewsletters }"
                :aria-pressed="allNewsletters ? 'true' : 'false'"
                @click="allNewsletters = !allNewsletters"
              >
                <v-icon icon="newspaper" class="filter-chip__icon" />
                All newsletters
              </button>
              <button
                v-if="unreadCount"
                type="button"
                class="markallread-btn ms-auto"
                @click="markAllRead"
              >
                <v-icon icon="check-double" class="me-1" />Mark
                {{ unreadCount }} read
              </button>
            </div>

            <!-- Location filter -->
            <!-- v-show, not v-if: the slider tidies up older distance
                 settings when it mounts, which must still happen on a phone. -->
            <div
              v-show="!compact || showDistance"
              id="chitchat-distance-section"
              class="filter-section"
            >
              <div class="filter-row">
                <DistanceSliderRow
                  id="chitchat-distance"
                  axis="chitchat"
                  class="filter-slider"
                  aria-label="How far away chitchat can be from you"
                  right-label="Anywhere"
                  unlimited-at-top
                />
                <!-- Community News posts are targeted at one area and capped in
                     any one feed, so there is otherwise no way to review what is
                     going out nationally. -->
                <b-form-checkbox
                  v-if="chitChatMod && !compact"
                  v-model="allNewsletters"
                  class="filter-newsletters"
                >
                  All newsletter posts
                </b-form-checkbox>
              </div>
            </div>
          </div>

          <!-- Community Events summary (mobile only) -->
          <VisibleWhen :at="['xs', 'sm', 'md']">
            <NewsCommunityEventVolunteerSummary class="events-section" />
          </VisibleWhen>

          <!-- Only offered when there is something to clear, and only on the feed itself
               (not a single thread), where "all" has an obvious meaning. -->
          <div v-if="!id && unreadCount && !compact" class="markallread-row">
            <button type="button" class="markallread-btn" @click="markAllRead">
              <v-icon icon="check-double" class="me-1" />
              Mark all {{ unreadCount }} read
            </button>
          </div>

          <!-- Posts feed -->
          <div class="posts-feed">
            <NoticeMessage v-if="error" class="mt-2">
              Sorry, this thread isn't around any more.
            </NoticeMessage>
            <div v-else-if="id && loadingThread" class="text-center p-4">
              <b-spinner small />
            </div>
            <div v-else>
              <template
                v-for="(entry, index) in newsfeedToShow"
                :key="
                  'newsfeed-' +
                  entry?.id +
                  '-area-' +
                  selectedArea +
                  '-' +
                  infiniteId
                "
              >
                <NewsThread
                  :id="entry?.id"
                  :scroll-to="id ? String(id) : ''"
                  :context="id ? 'thread' : 'feed'"
                  :jump-to-new="jumpToNew"
                  :duplicate-count="getDuplicateCount(entry?.id)"
                  @rendered="rendered"
                  @expand-duplicates="expandDuplicates"
                />
                <MessageListUpToDate
                  v-if="index === upToDateDividerIndex"
                  class="up-to-date-card"
                />
              </template>
              <infinite-loading
                v-if="newsfeed.length"
                :identifier="infiniteId"
                :distance="infiniteDistance"
                @infinite="loadMore"
              />
            </div>
          </div>
        </b-col>
        <b-col cols="0" lg="3" class="p-0 ps-1">
          <VisibleWhen :at="['lg', 'xl', 'xxl']">
            <SidebarRight
              :show-job-opportunities="false"
              ad-unit-path="/22794232631/freegle_chat_app"
              ad-div-id="div-gpt-ad-1691925773522-0"
            />
          </VisibleWhen>
        </b-col>
      </b-row>
    </b-container>
  </client-only>
</template>
<script setup>
import { ref, computed, watch, nextTick, onBeforeUnmount, onMounted } from 'vue'
import { buildHead } from '~/composables/useBuildHead'
import { useMiscStore } from '~/stores/misc'
import { useNewsfeedStore } from '~/stores/newsfeed'
import { useTeamStore } from '~/stores/team'
import NewsCommunityEventVolunteerSummary from '~/components/NewsCommunityEventVolunteerSummary'
import { useMe } from '~/composables/useMe'
import VisibleWhen from '~/components/VisibleWhen'
import DistanceSliderRow from '~/components/DistanceSliderRow'
import GlobalMessage from '~/components/GlobalMessage'
import NoticeMessage from '~/components/NoticeMessage'
import AutoHeightTextarea from '~/components/AutoHeightTextarea'
import InfiniteLoading from '~/components/InfiniteLoading'
import NewsThread from '~/components/NewsThread.vue'
import MessageListUpToDate from '~/components/MessageListUpToDate.vue'
import { untwem } from '~/composables/useTwem'
import { useRoute } from '#imports'
import {
  BROWSE_MINUTES_MAX,
  SYSTEMROLE_ADMIN,
  SYSTEMROLE_MODERATOR,
  SYSTEMROLE_SUPPORT,
} from '~/constants'

const OurUploader = defineAsyncComponent(
  () => import('~/components/OurUploader')
)
const SidebarLeft = defineAsyncComponent(
  () => import('~/components/SidebarLeft')
)
const SidebarRight = defineAsyncComponent(
  () => import('~/components/SidebarRight')
)
const ExpectedRepliesWarning = defineAsyncComponent(
  () => import('~/components/ExpectedRepliesWarning')
)
const OurUploadedImage = defineAsyncComponent(
  () => import('~/components/OurUploadedImage')
)

// Route validation
definePageMeta({
  layout: 'login',
  validate: ({ params }) => {
    // Must be a number if present
    return !params.id || /^\d+$/.test(params.id)
  },
})

// Setup page head
const runtimeConfig = useRuntimeConfig()
const route = useRoute()
const id = parseInt(route.params.id) || null

// The feed's "N new" link ends in #new, meaning "take me to what I have not
// read". Anything else that opens a thread just opens it at the top.
const jumpToNew = route.hash === '#new'

useHead(
  buildHead(
    route,
    runtimeConfig,
    'ChitChat',
    'Chat to nearby freeglers...ask for advice, recommendations or just have a good old natter.',
    null,
    {
      class: 'overflow-y-scroll',
    }
  )
)

// Store setup
const miscStore = useMiscStore()
const newsfeedStore = useNewsfeedStore()
const teamStore = useTeamStore()

// We want this to be our next home page.
const existingHomepage = miscStore.get('lasthomepage')

if (existingHomepage !== 'news') {
  miscStore.set({
    key: 'lasthomepage',
    value: 'news',
  })
}

// Use me computed property from useMe composable for consistency
const { me, chitChatMod } = useMe()

// chitChatMod resolves team membership through the team store, so the team has
// to be loaded before the review filter can appear. The session already tells us
// which teams we are in, so ordinary members cost no extra request.
if (
  me.value &&
  (me.value.systemrole === SYSTEMROLE_MODERATOR ||
    me.value.systemrole === SYSTEMROLE_SUPPORT ||
    me.value.systemrole === SYSTEMROLE_ADMIN ||
    me.value.teams?.includes('ChitChat Moderation'))
) {
  teamStore.fetch('ChitChat Moderation')
}
const mod = computed(
  () =>
    me.value &&
    (me.value.systemrole === SYSTEMROLE_MODERATOR ||
      me.value.systemrole === SYSTEMROLE_SUPPORT ||
      me.value.systemrole === SYSTEMROLE_ADMIN)
)

// Refs and state
const show = ref(0)
const startThread = ref(null)
const uploading = ref(false)
const imageid = ref(null)
const ouruid = ref(null)
const imageuid = ref(null)
const imagemods = ref(null)
const distance = ref('nearby')
const infiniteDistance = ref(1000)
const runChecks = ref(true)
const infiniteState = ref(null)
const currentAtts = ref([])
const showGiveAsk = ref(false)
const shownGiveAsk = ref(false)
const error = ref(false)
const threadhead = ref(null)
const loadingThread = ref(false)
const infiniteId = ref(new Date().getTime())
const giveAsk = ref(null)
const composerTextarea = ref(null)

// Phones and small tablets: the same sizes that get the events line instead of
// the sidebars. The breakpoint arrives a moment after the page draws, so until
// then ask the browser directly; otherwise a phone would draw the large-screen
// layout and then fold it up. 991.98px is where Bootstrap's lg starts.
const compact = computed(() => {
  const breakpoint = miscStore.breakpoint
  if (breakpoint) {
    return ['xs', 'sm', 'md'].includes(breakpoint)
  }

  return Boolean(
    typeof window !== 'undefined' &&
    window.matchMedia?.('(max-width: 991.98px)')?.matches
  )
})
const composerOpen = ref(false)

// The box stays open while it holds anything, so a tablet turned from
// landscape to portrait does not hide typed text or drop a photo.
const showFullComposer = computed(
  () =>
    !compact.value ||
    composerOpen.value ||
    Boolean(startThread.value?.trim()) ||
    uploading.value ||
    Boolean(imageid.value)
)
const showDistance = ref(false)

function openComposer(withPhoto) {
  composerOpen.value = true

  if (withPhoto) {
    photoAdd()
  } else {
    nextTick(() => composerTextarea.value?.focus?.())
  }
}

// What the distance button says. newsfeedarea is the radius the feed uses, 0
// meaning anywhere; newsfeedMinutes is the travel time the slider saved it
// from. An older setting has a radius and no travel time.
const distanceLabel = computed(() => {
  const settings = me.value?.settings
  if (!settings?.newsfeedarea) {
    return 'Anywhere'
  }

  const minutes = settings.newsfeedMinutes
  if (typeof minutes === 'number' && minutes > 0) {
    return minutes >= BROWSE_MINUTES_MAX
      ? 'Anywhere'
      : `Up to ${minutes} min away`
  }

  return 'Nearby'
})

// The travel-time slider (DistanceSliderRow axis="chitchat") owns writes: it
// persists the minutes plus the derived crow radius into newsfeedarea, which
// this computed - and the feed fetch and navbar count - keep reading. 0 =
// anywhere (the slider's top stop).
const selectedArea = computed(() => {
  const settings = me.value?.settings
  return settings?.newsfeedarea || 0
})

// A reviewing tool rather than a preference, so it lives in local state rather
// than the profile settings - no server round-trip, and it doesn't follow the
// moderator onto their phone.
const allNewsletters = computed({
  get() {
    return Boolean(miscStore.get('chitchatallnewsletters'))
  },
  set(newval) {
    miscStore.set({
      key: 'chitchatallnewsletters',
      value: newval,
    })
  },
})

// Track which items have been expanded to show duplicates
const expandedItems = ref(new Set())

// Compute duplicate groups - items that are consecutive duplicates from same user
const duplicateGroups = computed(() => {
  const feed = Object.values(newsfeedStore?.feed || {})
  const groups = {} // Map from first item id to array of duplicate item ids

  let currentGroup = null
  let currentGroupItems = []

  feed.forEach((item, index) => {
    if (index === 0) {
      currentGroup = item.id
      currentGroupItems = [item.id]
      return
    }

    const prev = feed[index - 1]
    const isDuplicate =
      item.userid !== 0 &&
      item.userid === prev.userid &&
      typeof item.message === 'string' &&
      typeof prev.message === 'string' &&
      item.message === prev.message

    if (isDuplicate) {
      currentGroupItems.push(item.id)
    } else {
      // Save the previous group if it had duplicates
      if (currentGroupItems.length > 1) {
        groups[currentGroup] = currentGroupItems
      }
      // Start a new group
      currentGroup = item.id
      currentGroupItems = [item.id]
    }
  })

  // Don't forget the last group
  if (currentGroupItems.length > 1) {
    groups[currentGroup] = currentGroupItems
  }

  return groups
})

const newsfeed = computed(() => {
  const feed = Object.values(newsfeedStore?.feed || {})
  const groups = duplicateGroups.value
  const expanded = expandedItems.value

  // Build a set of all duplicate item IDs (excluding the first in each group)
  const hiddenDuplicates = new Set()
  Object.entries(groups).forEach(([firstId, itemIds]) => {
    if (!expanded.has(parseInt(firstId))) {
      // This group is not expanded, hide all but the first
      itemIds.slice(1).forEach((id) => hiddenDuplicates.add(id))
    }
  })

  return feed.filter((item) => !hiddenDuplicates.has(item.id))
})

function expandDuplicates(itemId) {
  expandedItems.value = new Set([...expandedItems.value, itemId])
}

function getDuplicateCount(itemId) {
  const groups = duplicateGroups.value
  return groups[itemId]?.length || 0
}

const newsfeedToShow = computed(() => {
  if (newsfeedStore) {
    if (id) {
      const thread = newsfeedStore.byId(threadhead.value)

      if (thread) {
        return [thread]
      } else {
        return []
      }
    } else {
      return newsfeed.value
        .slice(0, show.value)
        .filter((entry) => !entry.unfollowed)
    }
  }

  return []
})

// Track snapshot of what was seen before visiting this page.
// This is used to show the "you're up to date" divider.
const seenBeforeVisit = computed(() => newsfeedStore.seenBeforeVisit)

const unreadCount = computed(() => newsfeedStore.count)

async function markAllRead() {
  await newsfeedStore.markAllRead()
}

// Find the index in newsfeedToShow where we should show the divider.
// The divider goes after the last "new" item (items with id > seenBeforeVisit).
const upToDateDividerIndex = computed(() => {
  if (!seenBeforeVisit.value || id) {
    return -1
  }

  const items = newsfeedToShow.value
  let lastNewIndex = -1

  for (let i = 0; i < items.length; i++) {
    if (items[i].id > seenBeforeVisit.value) {
      lastNewIndex = i
    }
  }

  // Only show divider if there are both new and old items visible.
  if (lastNewIndex >= 0 && lastNewIndex < items.length - 1) {
    return lastNewIndex
  }

  return -1
})

// Watchers
watch(
  currentAtts,
  (newVal) => {
    if (newVal?.length) {
      uploading.value = false

      imageid.value = newVal[0].id
      imageuid.value = newVal[0].ouruid
      ouruid.value = newVal[0].ouruid
      imagemods.value = newVal[0].externalmods
    }
  },
  { deep: true }
)

// Methods
function rendered() {
  // We do this so that we wait until one item has rendered before inserting another.
  // Otherwise we get them appearing out of order, which is worse than there being a delay before they appear in series.
  console.log('Rendered')
  if (infiniteState.value) {
    infiniteState.value.loaded()
  }
}

function loadMore($state) {
  infiniteState.value = $state

  if (!me.value) {
    // Auth hasn't hydrated yet — don't call complete() as that permanently
    // stops the observer. Call loaded() and let it retry on next scroll.
    $state.loaded()
    return
  }

  if (show.value < newsfeed.value.length) {
    show.value += 1
  } else if (newsfeed.value.length === 0) {
    // Feed hasn't loaded yet — don't call complete() prematurely.
    $state.loaded()
  } else {
    $state.complete()

    // User has scrolled to the bottom - mark all as seen immediately.
    if (newsfeedStore.delayedSeenMode) {
      newsfeedStore.markAllSeen()
    }
  }
}

async function areaChange() {
  const newDistance = me.value?.settings?.newsfeedarea || 0
  await newsfeedStore.reset()
  // reset() clears the store's memory of the flag, so pass it explicitly.
  await newsfeedStore.fetchFeed(newDistance, allNewsletters.value)
  infiniteId.value++
  show.value = 0
}

async function postIt() {
  let msg = startThread.value

  if (msg && msg.trim().length) {
    // Encode up any emojis.
    msg = untwem(msg)

    await newsfeedStore.send(msg, null, null, imageid.value)

    // Clear the textarea now it's sent, and on a phone fold the box back to
    // one line so the new post is in view.
    startThread.value = null
    if (compact.value) {
      composerOpen.value = false
      uploading.value = false
    }

    // And any image id
    imageid.value = null
    imageuid.value = null
    ouruid.value = null
    imagemods.value = null

    // Show from top.
    infiniteId.value++
    show.value = 0
  }
}

function photoAdd() {
  // Flag that we're uploading.  This will trigger the render of the filepond instance
  uploading.value = true
}

function scrollToGiveAsk(give) {
  nextTick(() => {
    if (giveAsk.value) {
      giveAsk.value.$el.scrollIntoView()

      setTimeout(() => {
        if (give && giveAsk.value?.$refs.givebutton?.$el) {
          giveAsk.value.$refs.givebutton.$el.scrollIntoView()
        } else if (!give && giveAsk.value?.$refs.askbutton?.$el) {
          giveAsk.value.$refs.askbutton.$el.scrollIntoView()
        }
      }, 500)
    }

    window.scrollBy(0, 100)
    setTimeout(() => {
      showGiveAsk.value = false
    }, 30000)
  })
}

function runCheck() {
  // People sometimes try to use chitchat to offer/request items, despite obvious buttons
  if (runChecks.value) {
    let msg = startThread.value

    if (msg) {
      msg = msg.toLowerCase()

      if (!shownGiveAsk.value) {
        for (const word of [
          'offer',
          'giving away',
          'does anyone want',
          'collection from',
          'collection only',
        ]) {
          if (msg.length && msg.includes(word)) {
            showGiveAsk.value = true
            shownGiveAsk.value = true
            scrollToGiveAsk(true)
          }
        }
      }

      if (!shownGiveAsk.value) {
        for (const word of [
          'wanted',
          'wanting',
          'requesting',
          'looking for',
          'has anybody got',
          'has anyone got',
          'does anyone have',
          'i really need',
          'if anyone has',
        ]) {
          if (msg.length && msg.includes(word)) {
            showGiveAsk.value = true
            shownGiveAsk.value = true
            scrollToGiveAsk(false)
          }
        }
      }
    }

    setTimeout(runCheck, 1000)
  }
}

// Watch selectedArea for changes
watch(selectedArea, async () => {
  if (!me.value) {
    // Logout resets the auth store, which flips selectedArea to 0.  Fetching
    // the feed then would go out without a JWT and 401 → fatal error page.
    return
  }

  await areaChange()
})

// Turning the newsletter review filter on or off rebuilds the feed the same way
// a distance change does.
watch(allNewsletters, async () => {
  if (!me.value) {
    return
  }

  await areaChange()
})

// Lifecycle hooks
onMounted(() => {
  runCheck()

  // Start 30s timer to mark as seen. The baseline snapshot itself happens
  // before the fetch dispatch below - on every view, not just the feed - so
  // a notification deep link cannot instantly mark the whole thread seen.
  newsfeedStore.startDelayedSeen(30000)
})

onBeforeUnmount(() => {
  // Stop timers which would otherwise kill garbage collection.
  runChecks.value = false

  // Cancel the delayed seen timer if still running.
  // Note: we don't clear seenBeforeVisit here so the divider stays visible.
  if (newsfeedStore.delayedSeenTimer) {
    clearTimeout(newsfeedStore.delayedSeenTimer)
    newsfeedStore.delayedSeenTimer = null
  }
  newsfeedStore.delayedSeenMode = false
})

// Initial data loading
const settings = me.value?.settings
distance.value = settings?.newsfeedarea || 0

// Secure the seen baseline BEFORE any fetch is dispatched. This flips
// delayedSeenMode on so the fetches below cannot fire an instant Seen POST.
// The feed re-snapshots per visit (existing behaviour); a thread or deep-link
// view keeps any session baseline so New pills survive feed-to-thread
// navigation, and only snapshots on a cold load, where the first server
// seenwatermark response then overwrites it (see stores/newsfeed.js).
if (id) {
  newsfeedStore.ensureSeenBaselineForThreadView()
} else {
  newsfeedStore.snapshotSeenBeforeVisit()
}

// Fetch data if user is logged in
if (me.value) {
  if (id) {
    loadingThread.value = true
    // Force as there may be changes since we loaded what was in the store.
    newsfeedStore.fetch(id, true).then((newsfeed) => {
      // Mods can see deleted posts.
      if (!mod.value && (!newsfeed?.id || newsfeed?.deleted)) {
        error.value = true
        loadingThread.value = false
      } else if (
        newsfeed?.threadhead &&
        newsfeed?.id !== newsfeed?.threadhead
      ) {
        newsfeedStore.fetch(newsfeed.threadhead).then((fetched) => {
          if (!mod.value && (!fetched?.id || fetched?.deleted)) {
            error.value = true
          } else {
            threadhead.value = newsfeed.threadhead
          }
          loadingThread.value = false
        })
      } else {
        threadhead.value = id
        loadingThread.value = false
      }
    })
  } else {
    newsfeedStore.fetchFeed(distance.value, allNewsletters.value).then(() => {
      // Fetch the first few threads in parallel so that they are in the store.
      const feed = newsfeedStore.feed

      if (feed?.length) {
        const firstThreads = feed.slice(0, 5)
        firstThreads.forEach((thread) => {
          newsfeedStore.fetch(thread.id)
        })
      }
    })
  }
}
</script>
<style scoped lang="scss">
@import 'bootstrap/scss/functions';
@import 'bootstrap/scss/variables';
@import 'bootstrap/scss/mixins/_breakpoints';
@import 'assets/css/sticky-banner.scss';
@import 'assets/css/_color-vars.scss';
@import 'assets/css/navbar.scss';

.chitchat-page {
  background: $color-gray--lighter;
  min-height: 100vh;
  padding-bottom: $page-bottom-padding;
}

// Composer section
.composer-section {
  padding: 0.5rem 0.75rem;

  @include media-breakpoint-up(md) {
    padding: 0.75rem 1rem;
  }

  @include media-breakpoint-up(lg) {
    padding: 1rem 0;
  }
}

.composer-card {
  background: white;
  border-radius: var(--radius-sm, 0.375rem);
  box-shadow: var(--shadow-md);
  overflow: hidden;
}

.composer-header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.625rem 1rem;
  border-bottom: 1px solid rgba(0, 0, 0, 0.05);

  .header-icon {
    color: $color-success;
    font-size: 1.1rem;
  }

  .header-title {
    font-weight: 600;
    font-size: 1rem;
    color: $color-success;
  }
}

.composer-content {
  padding: 1rem;
}

.composer-textarea {
  border: 1px solid $color-gray-4;
  border-radius: var(--radius-sm, 0.375rem);
  padding: 0.875rem;
  font-size: 1rem;
  resize: none;
  transition:
    border-color var(--transition-normal),
    box-shadow var(--transition-normal);

  &:focus {
    border-color: $color-green-background;
    box-shadow: 0 0 0 2px rgba($color-green-background, 0.1);
    outline: none;
  }
}

.uploaded-preview {
  border-radius: var(--radius-sm, 0.375rem);
}

.composer-actions {
  display: flex;
  gap: 0.75rem;
  margin-top: 1rem;
}

.action-btn {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.625rem 1rem;
  border-radius: var(--radius-sm, 0.375rem);
  font-weight: 500;
  font-size: 0.9rem;
  cursor: pointer;
  transition: all var(--transition-normal);
  border: none;

  span {
    @media (max-width: 360px) {
      display: none;
    }
  }
}

.photo-btn {
  background: var(--color-gray-200);
  border: 1px solid var(--color-gray-300);
  color: var(--color-gray-900);

  &:hover {
    background: var(--color-gray-300);
  }
}

.post-btn {
  background: $color-green-background;
  color: white;
  margin-left: auto;

  &:hover:not(:disabled) {
    background: darken($color-green-background, 8%);
  }

  &:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }
}

.composer-hint {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  margin: 0.75rem 0 0 0;
  font-size: 0.8rem;
  color: var(--color-gray-600);

  .hint-icon {
    font-size: 0.75rem;
  }
}

// The one-line post box on a phone. The buttons are nested under their row on
// purpose: global.scss rounds every plain button with a selector that outranks
// a lone scoped class, so a single-class rule here loses its border-radius.
.composer-collapsed {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.5rem 0.75rem;
}

.composer-collapsed .composer-prompt {
  flex: 1;
  min-width: 0;
  text-align: left;
  background: white;
  border: 1px solid $color-gray-4;
  border-radius: 1.5rem;
  padding: 0.5rem 0.875rem;
  font-size: 1rem;
  color: var(--color-gray-600);
  cursor: text;
}

.composer-collapsed .composer-camera {
  flex: 0 0 auto;
  width: 2.5rem;
  height: 2.5rem;
  border-radius: 50%;
  border: none;
  background: var(--color-gray-200);
  color: var(--color-gray-900);
}

// Filter section
.filter-chips {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem;
  background: white;
  padding: 0.375rem 0.75rem;
  box-shadow: var(--shadow-sm);
  border-top: 1px solid rgba(0, 0, 0, 0.05);
}

.filter-chips .filter-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  background: white;
  border: 1px solid $color-gray-4;
  border-radius: 1rem;
  padding: 0.25rem 0.75rem;
  font-size: 0.875rem;
  color: $color-gray--darker;
  white-space: nowrap;

  &__icon {
    color: $color-success;
  }

  &__caret {
    font-size: 0.75rem;
  }

  &--on {
    background: $color-success;
    border-color: $color-success;
    color: white;

    .filter-chip__icon {
      color: white;
    }
  }
}

.markallread-row {
  display: flex;
  justify-content: flex-end;
  margin-bottom: 0.5rem;
}

.markallread-btn {
  background: none;
  border: none;
  padding: 0.25rem 0.5rem;
  font-size: 0.875rem;
  color: $primary;
  cursor: pointer;

  &:hover,
  &:focus-visible {
    text-decoration: underline;
  }
}

.filter-section {
  margin-top: 0;
  background: white;
  padding: 0.5rem 1rem;
  box-shadow: var(--shadow-sm);
  border-top: 1px solid rgba(0, 0, 0, 0.05);
}

.filter-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
}

.filter-slider {
  /* A fixed track width: the towns hint under the slider loads a beat after
     first paint, and without this the row grew to fit it - a visible width
     jump on every page load. The hint text wraps within this width instead. */
  width: min(26rem, 100%);
}

.filter-select {
  flex: 1;
  min-width: 150px;
  border-radius: var(--radius-sm, 0.375rem);
  border-color: $color-gray-4;
  font-size: 0.9rem;

  &:focus {
    border-color: $color-green-background;
    box-shadow: 0 0 0 2px rgba($color-green-background, 0.1);
  }
}

/* Moderator-only, so it must not squeeze the distance filter - it keeps its
   natural width and wraps to its own line when the row runs out of room. */
.filter-newsletters {
  flex: 0 0 auto;
  font-size: 0.9rem;
  color: $color-gray--darker;
  white-space: nowrap;
}

// On a phone the composer and the distance filter took most of the first screen
// before any post showed, so tighten their padding and gaps there.
@include media-breakpoint-down(md) {
  .composer-header {
    padding: 0.5rem 0.75rem;
  }

  .composer-content {
    padding: 0.5rem 0.75rem 0.625rem;
  }

  .composer-textarea {
    padding: 0.5rem 0.75rem;
  }

  .composer-actions {
    margin-top: 0.5rem;
  }

  .action-btn {
    padding: 0.4rem 0.875rem;
  }

  .composer-hint {
    margin-top: 0.375rem;
  }

  .filter-section {
    padding: 0.375rem 0.75rem 0.5rem;
  }

  .filter-row {
    row-gap: 0.125rem;
  }
}

// Events section
.events-section {
  margin: 0.5rem 0.75rem;
  overflow: hidden;

  @include media-breakpoint-up(md) {
    margin: 0.75rem 1rem;
  }
}

// Posts feed
.posts-feed {
  padding: 0 0.5rem;

  @include media-breakpoint-up(md) {
    padding: 0 1rem;
  }

  @include media-breakpoint-up(lg) {
    padding: 0;
  }

  // Modernize post cards on mobile.
  //
  // No overflow:hidden. The thread's ... menu is absolutely positioned inside
  // this card, so clipping the card clipped the menu to the card's height: a
  // moderator saw the first few entries and had to scroll inside the dropdown
  // to reach Hide, Delete or Mute. Card children sit inside .card-body, which
  // is padded, so nothing reaches the rounded corners for the clip to tidy up.
  :deep(.card) {
    border-radius: var(--radius-sm, 0.375rem);
    border: none;
    box-shadow: var(--shadow-sm);
    margin-bottom: 0.75rem;
  }

  :deep(.card-body) {
    padding: 0.875rem;
  }

  :deep(.card-footer) {
    background: transparent;
    border-top: 1px solid rgba(0, 0, 0, 0.05);
    padding: 0.75rem;
  }

  // Clean up user intro section
  :deep(.media-body) {
    .text-success {
      font-size: 0.95rem;
    }

    .text-muted.small {
      font-size: 0.8rem;
    }
  }

  // Action buttons
  :deep(.btn-link) {
    font-size: 0.85rem;
    padding: 0.25rem 0.5rem;

    &:hover {
      text-decoration: none;
    }
  }

  // Clean up reply input area
  :deep(.input-group) {
    border-radius: var(--radius-sm, 0.375rem);
    overflow: hidden;

    .form-control {
      border-radius: var(--radius-sm, 0.375rem);
      border: 1px solid $color-gray-4;
      font-size: 0.9rem;

      &:focus {
        border-color: $color-green-background;
        box-shadow: none;
      }
    }

    .input-group-text {
      background: transparent;
      border: none;
    }
  }

  // Better spacing for nested replies
  :deep(.ms-2),
  :deep(.ms-2) {
    margin-left: 0.75rem !important;
  }
}

// Legacy support
:deep(.post__button) {
  @include media-breakpoint-up(sm) {
    width: 40%;
  }
}

.tab-content,
.tab-pane {
  background-color: $color-white;
}

.image__uploaded {
  width: 100px;
}

.up-to-date-card {
  margin: 0.5rem 0;
  border-radius: var(--radius-sm, 0.375rem);
  box-shadow: var(--shadow-sm);
}
</style>
