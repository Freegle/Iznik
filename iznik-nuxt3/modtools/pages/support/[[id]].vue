<template>
  <div>
    <div v-if="supportOrAdmin">
      <div>
        <b-tabs v-model="activeTab" content-class="mt-3" card>
          <!-- User Tab -->
          <b-tab>
            <template #title>
              <h2 class="ms-2 me-2">User</h2>
            </template>
            <ModSupportFindUser :id="id" />
          </b-tab>

          <!-- Community Tab with sub-tabs -->
          <b-tab @click="onCommunityTab">
            <template #title>
              <h2 class="ms-2 me-2">Community</h2>
            </template>
            <div class="subtabs-wrapper">
              <b-tabs
                v-model="communitySubTab"
                content-class="mt-3"
                class="subtabs"
              >
                <b-tab @click="onFindCommunityTab">
                  <template #title>
                    <span class="subtab-title">Find</span>
                  </template>
                  <ModSupportFindGroup ref="findGroupComponent" />
                </b-tab>
                <b-tab @click="onListCommunitiesTab">
                  <template #title>
                    <span class="subtab-title">List</span>
                  </template>
                  <ModSupportListGroups ref="listGroupsComponent" />
                </b-tab>
                <b-tab>
                  <template #title>
                    <span class="subtab-title">Contact</span>
                  </template>
                  <ModSupportContactGroup />
                </b-tab>
                <b-tab>
                  <template #title>
                    <span class="subtab-title">Add</span>
                  </template>
                  <ModSupportAddGroup />
                </b-tab>
                <b-tab>
                  <template #title>
                    <span class="subtab-title">Check Volunteers</span>
                  </template>
                  <ModSupportCheckVolunteers />
                </b-tab>
              </b-tabs>
            </div>
          </b-tab>

          <!-- Message Tab -->
          <b-tab>
            <template #title>
              <h2 class="ms-2 me-2">Message</h2>
            </template>
            <p>
              You can search for message by id, or by subject. This will only
              return the first few results, so the more specific, the better.
            </p>
            <ModFindMessage
              :message-term="messageTerm"
              @searched="searchedMessage"
              @changed="changedMessageTerm"
            />
            <div v-if="messages" class="mt-2">
              <ModMessage
                v-for="message in messages"
                :key="'message-' + message.id"
                :messageid="message.id"
                noactions
              />
            </div>
            <NoticeMessage v-if="error" class="mt-2" variant="warning">
              Couldn't fetch that message. Almost always this is because the
              message doesn't exist (or has been very deleted).
            </NoticeMessage>
          </b-tab>

          <!-- AI Support Helper Tab -->
          <b-tab @click="onAITab">
            <template #title>
              <h2 class="ms-2 me-2">AI Support Helper</h2>
            </template>
            <NoticeMessage variant="warning" class="mb-2">
              This is the AI Support Helper. It can help diagnose problems using
              screen size, browser, and a detailed trace. Please report bugs or
              usability issues to
              <ExternalLink href="mailto:geeks@ilovefreegle.org">
                geeks@ilovefreegle.org</ExternalLink
              >.
            </NoticeMessage>
            <ModSupportAIAssistant
              v-if="showAIAssistant"
              :key="'aiassistant-' + aiAssistantBump"
              :question="aiQuestion"
            />
          </b-tab>

          <!-- Spam Tab -->
          <b-tab>
            <template #title>
              <h2 class="ms-2 me-2">Spam</h2>
            </template>
            <ModSupportConcernKeywords />
          </b-tab>

          <!-- Discourse: the Discourse helper's suggested replies. Mounted on first open. -->
          <b-tab @click="onForumTab">
            <template #title>
              <h2 class="ms-2 me-2">
                Discourse
                <b-badge
                  v-if="forumPending"
                  variant="info"
                  class="ms-1"
                  data-testid="forum-tab-count"
                >
                  {{ forumPending }}
                </b-badge>
              </h2>
            </template>
            <ModSupportForumReplies
              v-if="showForum"
              @count="forumPending = $event"
              @ask="askAIAssistant"
            />
          </b-tab>

          <!-- Lockdown Tab: in red - see plans/active/2026-09-27-lockdown-switch.md
               section 11.11. Support opens on it only while a lockdown is on. -->
          <b-tab>
            <template #title>
              <h2
                class="ms-2 me-2 text-danger fw-bold"
                data-testid="lockdown-tab-title"
              >
                Lockdown
              </h2>
            </template>
            <ModSupportLockdown />
          </b-tab>
        </b-tabs>
      </div>
    </div>
    <NoticeMessage v-else variant="warning">
      You don't have access to Support Tools.
    </NoticeMessage>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, nextTick } from 'vue'
import { useRoute } from '#imports'
import { useChatStore } from '~/stores/chat'
import { useMessageStore } from '~/stores/message'
import { useLockdownStore } from '~/stores/lockdown'
import { useMe } from '~/composables/useMe'
import api from '~/api'

// Stores
const chatStore = useChatStore()
const messageStore = useMessageStore()
const lockdownStore = useLockdownStore()

// Composables
const { supportOrAdmin } = useMe()

// Route
const route = useRoute()

// Template refs
const findGroupComponent = ref(null)
const listGroupsComponent = ref(null)

// Local state (formerly data())
const error = ref(false)
const messageTerm = ref(null)
const id = ref('id' in route.params ? parseInt(route.params.id) : 0)
const showAIAssistant = ref(false)
const aiAssistantBump = ref(0)
const communitySubTab = ref(0)
const apiInstance = api(useRuntimeConfig())
const showForum = ref(false)
const forumPending = ref(0)
// A question handed over from Discourse. A new object each time, so asking the same thing twice works.
const aiQuestion = ref(null)

// Tab name to index mapping
const topTabMap = {
  user: 0,
  community: 1,
  message: 2,
  ai: 3,
  spam: 4,
  discourse: 5,
  // The tab's first name, in links already sent.
  forum: 5,
  lockdown: 6,
}

// Support Tools opens on Lockdown while a lockdown is on, or when the link asks for it
// (?tab=lockdown). Otherwise on User.
function initialTab() {
  if (route.query.tab === 'lockdown' || lockdownStore.active) {
    return topTabMap.lockdown
  }
  return topTabMap.user
}
const activeTab = ref(initialTab())

const communitySubTabMap = {
  find: 0,
  list: 1,
  contact: 2,
  add: 3,
  volunteers: 4,
}

// Computed properties
const messages = computed(() => {
  return messageStore.all
})

// Initialize (formerly created hook)
chatStore.list = [] // chatStore.clear()
messageStore.clear()

// Lifecycle
onMounted(() => {
  fetchForumCount()

  // Handle tab query parameter after component is mounted.
  const tabParam = route.query.tab
  const subTabParam = route.query.subtab

  if (tabParam && topTabMap[tabParam] !== undefined) {
    nextTick(() => {
      activeTab.value = topTabMap[tabParam]

      // Handle sub-tabs.
      if (tabParam === 'community') {
        onCommunityTab()
        if (subTabParam && communitySubTabMap[subTabParam] !== undefined) {
          communitySubTab.value = communitySubTabMap[subTabParam]
          if (subTabParam === 'find') {
            onFindCommunityTab()
          } else if (subTabParam === 'list') {
            onListCommunitiesTab()
          }
        }
      } else if (tabParam === 'ai') {
        onAITab()
      } else if (tabParam === 'spam') {
        onSpamTab()
      } else if (tabParam === 'discourse' || tabParam === 'forum') {
        onForumTab()
      }
    })
  }
})

// Methods
function changedMessageTerm(term) {
  messageTerm.value = term.trim()
}

async function searchedMessage() {
  const term = messageTerm.value
  await messageStore.clearContext()
  await messageStore.clear()

  if (term) {
    if (!isNaN(term)) {
      // This is a raw message id
      await searchById(term)
    } else if (term.substring(0, 1) === '#' && !isNaN(term.substring(1))) {
      // This is a #id
      await searchById(term.substring(1))
    } else {
      await searchBySubject(term)
    }
  }
}

async function searchById(msgId) {
  error.value = false

  try {
    const message = await messageStore.fetchMT(
      {
        id: msgId,
      },
      false
    )
    if (message) messageStore.list[msgId] = message
  } catch (e) {
    console.log("Couldn't fetch", e)
    error.value = true
  }
}

async function searchBySubject(subj) {
  error.value = false
  await messageStore.searchMT({ term: subj, groupid: undefined })
}

function onCommunityTab() {
  // Initialize community tab - load find communities by default.
  nextTick(() => {
    onFindCommunityTab()
  })
}

async function onFindCommunityTab() {
  // Load communities when tab is selected
  if (findGroupComponent.value) {
    await findGroupComponent.value.loadCommunities()
  }
}

async function onListCommunitiesTab() {
  // Fetch communities when tab is selected
  if (listGroupsComponent.value) {
    await listGroupsComponent.value.fetchCommunities()
  }
}

function onAITab() {
  // Initialize AI Support Helper tab.
  nextTick(() => {
    onAIAssistantTab()
  })
}

function onAIAssistantTab() {
  // Mount the assistant on first open and then LEAVE it mounted. Bumping the
  // :key here (as it used to) remounted the component on every tab click, which
  // wiped the whole conversation, the Claude session id and the device panel.
  showAIAssistant.value = true
}

function onSpamTab() {}

function onForumTab() {
  // Mount on first open and leave it mounted.
  showForum.value = true
}

function askAIAssistant(text) {
  aiQuestion.value = { text }
  activeTab.value = topTabMap.ai
  onAITab()
}

// The number waiting, for the badge on the tab. No badge if it cannot be had.
async function fetchForumCount() {
  try {
    const ret = await apiInstance.forumreply.count()
    if (typeof ret?.pending === 'number') forumPending.value = ret.pending
  } catch (e) {
    // Leave the badge off.
  }
}
</script>

<style scoped>
.max {
  max-width: 300px;
}

/* Subtab container - visually distinct grouped panel */
:deep(.subtabs) {
  background-color: #f8f9fa;
  border: 1px solid #dee2e6;
  padding: 0.75rem;
  margin-bottom: 1rem;
}

/* Subtab navigation - segmented control style */
:deep(.subtabs .nav-tabs) {
  border: 1px solid #adb5bd !important;
  background-color: #e9ecef !important;
  padding: 3px !important;
  display: inline-flex !important;
  gap: 0 !important;
}

:deep(.subtabs .nav-item) {
  margin-bottom: 0 !important;
}

:deep(.subtabs .nav-link) {
  border: none !important;
  border-right: 1px solid #adb5bd !important;
  border-radius: 0 !important;
  padding: 0.5rem 1rem !important;
  color: #495057 !important;
  font-weight: 500 !important;
  background-color: transparent !important;
  transition: all 0.15s ease-in-out !important;
}

:deep(.subtabs .nav-item:last-child .nav-link) {
  border-right: none !important;
}

:deep(.subtabs .nav-link:hover) {
  color: #28a745 !important;
  background-color: rgba(255, 255, 255, 0.5) !important;
}

:deep(.subtabs .nav-link.active) {
  color: #fff !important;
  background-color: #28a745 !important;
  font-weight: 600 !important;
}

/* Subtab content area */
:deep(.subtabs .tab-content) {
  background-color: #fff;
  border: 1px solid #dee2e6;
  padding: 1rem;
  margin-top: 0.75rem;
}

.subtab-title {
  font-size: 0.9rem;
  letter-spacing: 0.01em;
}
</style>
