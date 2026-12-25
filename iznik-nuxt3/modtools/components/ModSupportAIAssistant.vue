<template>
  <div class="log-analysis-container">
    <!-- Privacy notice. Unlike the old pseudonymising version, this helper works
         on real, de-anonymised member data, so the notice explains the legal basis
         (DPIA) and the responsibilities rather than any anonymisation measures. -->
    <b-modal
      v-model="showPrivacyModal"
      title="Privacy notice"
      ok-only
      ok-title="I understand"
      centered
    >
      <p>
        This tool uses AI to help you investigate support issues. It shows, and
        sends to the AI (Claude),
        <strong>real, non-anonymised member data</strong>
        - names, email addresses and chat content. There is no pseudonymisation:
        the AI sees the real values.
      </p>
      <ul class="mb-2">
        <li>
          Access is restricted to <strong>Support and Admin</strong> volunteers.
        </li>
        <li>
          This de-anonymised processing is covered by Freegle's
          <strong>Data Protection Impact Assessment (DPIA)</strong>.
        </li>
        <li>
          Use it only for genuine support, look at the minimum you need, and
          don't share what you see outside the support team.
        </li>
      </ul>
    </b-modal>

    <!-- Refer to geeks. The referral text is required, not optional: without it
         the geeks get a transcript and no idea what the volunteer wants doing
         about it. -->
    <b-modal
      v-model="showReferralModal"
      title="Refer to geeks"
      :ok-disabled="!referralNote.trim() || referring"
      ok-variant="warning"
      :ok-title="referring ? 'Sending...' : 'Send to geeks'"
      cancel-title="Cancel"
      centered
      @ok.prevent="sendReferral"
    >
      <p class="small text-muted">
        This sends everything on screen to
        <strong>geeks@ilovefreegle.org</strong>: the member, their recent
        devices, and every question and answer in this investigation, with any
        screenshots you attached. Replies come back to the support mailbox.
      </p>
      <p v-if="conversationScreenshots.length" class="small">
        <v-icon icon="camera" />
        {{ conversationScreenshots.length }}
        screenshot{{ conversationScreenshots.length === 1 ? '' : 's' }} will be
        attached.
      </p>
      <b-form-group
        label="Why are you referring this?"
        label-for="referral-note"
      >
        <b-form-textarea
          id="referral-note"
          v-model="referralNote"
          rows="4"
          max-rows="10"
          :disabled="referring"
          placeholder="e.g. 'The diagnosis looks right but the badge showing to the sender keeps generating support mail - can we stop showing it to them?'"
        />
      </b-form-group>
      <NoticeMessage v-if="referralError" variant="danger" class="mt-2">
        {{ referralError }}
      </NoticeMessage>
    </b-modal>

    <!-- Header -->
    <div class="log-analysis-header">
      <div
        class="d-flex align-items-center justify-content-between flex-wrap gap-2"
      >
        <div class="d-flex align-items-center flex-wrap">
          <strong>AI Support Helper</strong>
          <!-- On a Claude subscription nothing is billed per query, so the
               server reports a cost of 0 and no money is shown. The token
               counts are still worth having, so they no longer hang off the
               cost being non-zero. -->
          <span
            v-if="
              totalCost > 0 ||
              totalTokens.inputTokens ||
              totalTokens.outputTokens
            "
            class="session-cost ms-2"
          >
            <template v-if="totalCost > 0">
              Session: ${{ totalCost.toFixed(4) }}
            </template>
            <template
              v-if="totalTokens.inputTokens || totalTokens.outputTokens"
            >
              <template v-if="totalCost > 0">&middot; </template>
              {{ formatTokenCounts(totalTokens) }}
            </template>
          </span>
          <div
            v-if="selectedUser"
            class="selected-user-chip d-flex align-items-center ms-3"
          >
            <span class="d-inline-flex align-items-baseline flex-wrap">
              <strong>{{ selectedUser.displayname || 'User' }}</strong>
              <small class="text-muted ms-1">(ID: {{ selectedUser.id }})</small>
              <span class="text-muted ms-1">{{ selectedUser.email }}</span>
            </span>
            <b-button
              variant="outline-secondary"
              size="sm"
              class="ms-2"
              @click="changeUser"
            >
              Change
            </b-button>
          </div>
        </div>
        <div class="d-flex align-items-center">
          <b-form-checkbox v-model="debugMode" switch size="sm" class="me-2">
            <small>Debug</small>
          </b-form-checkbox>
          <b-button
            variant="link"
            size="sm"
            class="p-0 text-info"
            @click="showPrivacyModal = true"
          >
            <span aria-hidden="true">&#9432;</span> Privacy
          </b-button>
        </div>
      </div>
    </div>

    <NoticeMessage
      v-if="forumQuestion"
      variant="info"
      class="m-3 mb-0"
      data-testid="ai-forum-question"
    >
      <template v-if="selectedUser">
        The question from Forum replies is in the box. Check that this is the
        right member before you ask it.
      </template>
      <template v-else>
        The question from Forum replies is ready. Choose the member it is about,
        or whoever reported it.
      </template>
    </NoticeMessage>

    <!-- Member selection (mandatory) -->
    <div v-if="!selectedUser" class="log-analysis-step p-3">
      <h6>Select a member to investigate</h6>
      <p class="text-muted small mb-2">
        Choose the member you want to investigate. The chat is unlocked once a
        member is selected.
      </p>
      <b-input-group class="mb-2">
        <b-form-input
          v-model="userSearch"
          placeholder="Search by email, name, or user ID"
          :disabled="searchingUser"
          autocapitalize="none"
          autocomplete="off"
          @keyup.enter.exact="searchUsers"
        />
        <b-button
          variant="primary"
          :disabled="searchingUser"
          @click="searchUsers"
        >
          <v-icon v-if="searchingUser" icon="sync" class="fa-spin" />
          <v-icon v-else icon="search" /> Search
        </b-button>
      </b-input-group>

      <div v-if="searchResults.length > 0" class="user-results mt-2">
        <div
          v-for="user in searchResults"
          :key="user.id"
          class="user-result-item p-2"
          @click="selectUser(user)"
        >
          <div class="d-flex align-items-center">
            <div class="flex-grow-1">
              <strong>{{ user.displayname || 'No name' }}</strong>
              <span class="text-muted ms-2">{{ user.email }}</span>
              <br />
              <small class="text-muted">
                ID: {{ user.id }}
                <span v-if="user.lastaccess">
                  | Last active: {{ formatDate(user.lastaccess) }}
                </span>
              </small>
            </div>
            <v-icon icon="chevron-right" />
          </div>
        </div>
      </div>

      <NoticeMessage v-if="noResults" class="mt-2">
        No users found matching "{{ userSearch }}".
      </NoticeMessage>
    </div>

    <!-- Chat area (only once a member has been selected) -->
    <template v-else>
      <!-- Debug Panel -->
      <div v-if="debugMode && debugLog.length > 0" class="debug-panel p-3">
        <h6 class="d-flex align-items-center justify-content-between">
          <span>Debug: Data Flow</span>
          <b-button variant="link" size="sm" @click="debugLog = []"
            >Clear</b-button
          >
        </h6>
        <div class="debug-entries">
          <div
            v-for="(entry, idx) in debugLog"
            :key="idx"
            class="debug-entry mb-2 p-2"
            :class="'debug-' + entry.type"
          >
            <div class="debug-header d-flex justify-content-between">
              <strong>{{ entry.label }}</strong>
              <small class="text-muted">{{ entry.timestamp }}</small>
            </div>
            <pre v-if="entry.data" class="debug-data mt-1 mb-0">{{
              formatDebugData(entry.data)
            }}</pre>
          </div>
        </div>
      </div>

      <!-- Device summary (recent devices) — kept visible during the whole
           conversation as reference context, not just before it starts. -->
      <div
        v-if="deviceSummary || loadingDevices || deviceError"
        class="device-summary log-analysis-step p-3"
      >
        <div class="d-flex align-items-center justify-content-between mb-2">
          <h6 class="mb-0">
            Recent devices
            <small class="text-muted fw-normal">(last 7 days)</small>
          </h6>
          <small v-if="deviceSummary?.lastaccess" class="text-muted">
            Last active: {{ formatLastSeen(deviceSummary.lastaccess) }}
          </small>
        </div>

        <div v-if="loadingDevices" class="text-muted small">
          <b-spinner small class="me-1" /> Loading devices&hellip;
        </div>
        <NoticeMessage
          v-else-if="deviceError"
          variant="warning"
          class="mb-0 small"
        >
          {{ deviceError }}
        </NoticeMessage>
        <div
          v-else-if="!deviceSummary?.devices?.length"
          class="text-muted small"
        >
          <template v-if="deviceSummary?.lastApiActivity">
            Active on the server side
            {{ formatLastSeen(deviceSummary.lastApiActivity) }}, but their
            device sends no telemetry &mdash; usually an ad/tracker blocker, or
            an app from before client logging. Device details aren't available
            for this member.
          </template>
          <template v-else>
            No device sessions found in the last 7 days.
          </template>
        </div>
        <div v-else class="device-cards d-flex flex-wrap gap-2">
          <div
            v-for="(dev, i) in deviceSummary.devices"
            :key="i"
            class="device-card p-2"
          >
            <!-- Identity: browser/app + version, then OS, then up-to-date badge. -->
            <div class="d-flex align-items-center flex-wrap gap-1 mb-1">
              <v-icon
                v-if="!dev.isApp && dev.browserIcon"
                :icon="['fab', dev.browserIcon]"
                class="device-browser-icon"
                :title="dev.browser"
              />
              <v-icon
                :icon="dev.formIcon"
                class="text-secondary"
                :title="dev.isApp ? dev.formFactor + ' app' : dev.formFactor"
              />
              <!-- Keep the name and OS on a shared text baseline (they differ in
                   size), so the OS doesn't sit off-line from the browser name. -->
              <span class="d-inline-flex align-items-baseline gap-1 ms-1">
                <strong>{{ primaryLabel(dev) }}</strong>
                <span class="text-muted small">{{ dev.os }}</span>
              </span>
              <b-badge
                v-if="freshnessBadge(dev)"
                :variant="freshnessBadge(dev).variant"
                class="ms-1"
                :title="freshnessBadge(dev).title"
              >
                {{ freshnessBadge(dev).text }}
              </b-badge>
            </div>
            <!-- Window sizes used, on the (fixed) screen size. -->
            <div
              v-if="dev.windows?.length"
              class="device-pills d-flex flex-wrap align-items-center gap-1 mb-1"
            >
              <span
                v-for="(win, wi) in dev.windows"
                :key="wi"
                class="device-pill"
                :title="windowTitle(win)"
              >
                {{ win.w }}&times;{{ win.h }}
              </span>
              <span v-if="dev.screen" class="text-muted small ms-1">
                on {{ dev.screen.w }}&times;{{ dev.screen.h }}
              </span>
            </div>
            <div class="device-meta text-muted">
              {{ dev.sessions }} session{{ dev.sessions === 1 ? '' : 's' }}
              <span v-if="dev.lastSeen">
                &middot; seen {{ formatLastSeen(dev.lastSeen) }}</span
              >
            </div>
          </div>
        </div>
      </div>

      <!-- Initial query (before conversation starts) -->
      <div v-if="messages.length === 0" class="log-analysis-step p-3">
        <h6>What would you like to investigate?</h6>
        <b-form @submit.prevent="submitQuery">
          <b-form-textarea
            v-model="query"
            rows="3"
            max-rows="6"
            placeholder="e.g., 'Why are they getting errors?' or 'Show their recent login activity'"
            :disabled="isProcessing"
            @keydown.enter.exact.prevent="submitQuery"
            @paste="onPaste"
          />
          <ModSupportScreenshotStrip
            class="mt-2"
            :screenshots="screenshots"
            :error="screenshotError"
            :disabled="isProcessing"
            :max="MAX_SCREENSHOTS"
            @add="addFiles"
            @remove="removeScreenshot"
          />
          <div class="d-flex justify-content-between align-items-center mt-2">
            <small v-if="query" class="text-muted">
              Press Enter to submit, Shift+Enter for new line
            </small>
            <b-button
              type="submit"
              variant="primary"
              :disabled="!query.trim() || isProcessing"
            >
              <b-spinner v-if="isProcessing" small />
              <span v-else>Analyze</span>
            </b-button>
          </div>
        </b-form>
      </div>

      <!-- Chat interface (after conversation starts) -->
      <template v-else>
        <!-- Chat messages -->
        <div ref="messagesContainer" class="log-analysis-messages p-3">
          <div
            v-for="(msg, idx) in messages"
            :key="idx"
            class="message-item mb-3"
            :class="{
              'message-user': msg.role === 'user',
              'message-assistant': msg.role === 'assistant',
            }"
          >
            <div class="message-header small text-muted mb-1">
              {{ msg.role === 'user' ? 'You' : 'AI Assistant' }}
            </div>
            <div class="message-content" v-html="formatMessageContent(msg)" />
            <div
              v-if="msg.images && msg.images.length"
              class="d-flex flex-wrap gap-2 mt-2"
            >
              <img
                v-for="(img, i) in msg.images"
                :key="i"
                :src="img.preview"
                :alt="img.name"
                class="message-screenshot"
              />
            </div>
            <div
              v-if="msg.role === 'assistant' && (msg.costUsd || msg.usage)"
              class="message-cost"
            >
              <span v-if="msg.costUsd">
                Cost: ${{ msg.costUsd.toFixed(4) }}
              </span>
              <span
                v-if="
                  msg.usage && (msg.usage.inputTokens || msg.usage.outputTokens)
                "
                class="ms-2"
              >
                {{ formatTokenCounts(msg.usage) }}
              </span>
            </div>
            <ModSupportAIRating
              v-if="msg.role === 'assistant' && msg.runId"
              :run-id="msg.runId"
            />
          </div>

          <!-- Processing transcript -->
          <div v-if="isProcessing" class="message-item message-assistant mb-3">
            <div
              class="message-header small text-muted mb-1 d-flex align-items-center"
            >
              <b-spinner small class="me-2" />
              <span>AI Assistant</span>
            </div>
            <div class="message-content">
              <ol v-if="transcript.length > 0" class="transcript-list mb-2">
                <li
                  v-for="(step, stepIdx) in transcript"
                  :key="stepIdx"
                  class="transcript-step"
                  :class="'transcript-' + step.type"
                >
                  {{ step.text }}
                </li>
              </ol>
              <p v-else class="text-muted mb-2">
                Starting investigation&hellip;
              </p>
              <!-- What is being checked right now, in the volunteer's words.
                   The raw tool calls (file reads, greps, SQL) are not listed:
                   there are so many that the conclusions above scrolled away
                   before anyone could read them. One line, replaced each
                   time, keeps the "still working" signal without the noise.
                   The snapshot progress bar below says it better while it
                   is showing, so this yields to it. -->
              <p
                v-if="activity && !toolProgress"
                class="transcript-activity small mb-2"
                data-testid="transcript-activity"
              >
                {{ activity }}&hellip;
              </p>
              <!-- Live progress for a long tool run (the member snapshot can
                   take minutes on a big account) - a moving bar with elapsed
                   time is the difference between "working" and "broken". -->
              <div
                v-if="toolProgress"
                class="dump-progress mb-2"
                data-testid="dump-progress"
              >
                <div class="small text-muted mb-1">
                  Building member snapshot:
                  {{ toolProgress.section || 'starting' }} ({{
                    toolProgress.percent
                  }}%<span v-if="toolProgress.etaMs"
                    >, ~{{ Math.round(toolProgress.etaMs / 1000) }}s left</span
                  ><span v-else-if="toolProgress.elapsedMs"
                    >, {{ Math.round(toolProgress.elapsedMs / 1000) }}s
                    elapsed</span
                  >)
                </div>
                <b-progress
                  :value="toolProgress.percent"
                  :max="100"
                  height="0.5rem"
                  :animated="toolProgress.percent < 100"
                />
              </div>
              <b-button variant="outline-danger" size="sm" @click="cancelQuery">
                Cancel
              </b-button>
            </div>
          </div>
        </div>

        <!-- Refer to geeks. Prominent once there is something to refer: the
             point of the tool is that a volunteer gets as far as they can and
             then hands over cleanly, rather than retyping the story into an
             email. Hidden while the assistant is still working - "not solved?"
             is premature (and distracting) mid-investigation. -->
        <div
          v-if="!isProcessing"
          class="referral-bar p-3 d-flex flex-wrap align-items-center justify-content-between gap-2"
        >
          <div class="small">
            <strong>Not solved, or found a bug?</strong>
            Send this whole investigation to the geeks.
          </div>
          <b-button
            variant="warning"
            :disabled="isProcessing || referring"
            @click="openReferral"
          >
            <v-icon icon="paper-plane" />
            Refer to geeks
          </b-button>
        </div>

        <!-- Hidden while the assistant is busy, like the referral bar: a
             stale "Sent to the geeks" notice sitting under a running
             investigation reads as if the new question was referred too. -->
        <NoticeMessage
          v-if="referralResult && !isProcessing"
          :variant="referralResult.ok ? 'success' : 'danger'"
          class="m-3"
        >
          <template v-if="referralResult.ok">
            Sent to the geeks. Your reference is
            <strong>{{ referralResult.ref }}</strong> - quote it if you need to
            chase this up.
          </template>
          <template v-else>
            {{ referralResult.message }}
          </template>
        </NoticeMessage>

        <!-- Follow-up input -->
        <div class="chat-input-area p-3">
          <ModSupportScreenshotStrip
            class="mb-2"
            :screenshots="screenshots"
            :error="screenshotError"
            :disabled="isProcessing"
            :max="MAX_SCREENSHOTS"
            @add="addFiles"
            @remove="removeScreenshot"
          />
          <b-form class="d-flex gap-2" @submit.prevent="submitQuery">
            <b-form-input
              v-model="query"
              placeholder="Ask a follow-up question..."
              :disabled="isProcessing"
              class="flex-grow-1"
              @keydown.enter.exact.prevent="submitQuery"
              @paste="onPaste"
            />
            <b-button
              type="submit"
              variant="primary"
              :disabled="!query.trim() || isProcessing"
            >
              <b-spinner v-if="isProcessing" small />
              <span v-else>Send</span>
            </b-button>
          </b-form>
        </div>
      </template>
    </template>
  </div>
</template>

<script setup>
import { ref, computed, nextTick, watch } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'isomorphic-dompurify'
import { useUserStore } from '~/stores/user'
import { useAuthStore } from '~/stores/auth'
import ModSupportScreenshotStrip from '~/modtools/components/ModSupportScreenshotStrip.vue'
import {
  useSupportScreenshots,
  forHelper,
  MAX_SCREENSHOTS,
} from '~/modtools/composables/useSupportScreenshots'

const props = defineProps({
  // {text}: a question to put in the box, ready to ask once a member is chosen.
  question: {
    type: Object,
    default: null,
  },
})

// AI support helper for Claude integration. Talks directly to the log
// analysis endpoint - the backend has its own moderator/admin auth and
// runs with real (non-anonymised) data since it is only reachable by
// authenticated support/mod staff.
// Local dev reaches the helper via traefik at ai-support-helper.localhost; a
// deployed build sets config AI_SUPPORT_URL to the public HTTPS URL.
const AI_SUPPORT_URL =
  useRuntimeConfig()?.public?.AI_SUPPORT_URL ||
  'http://ai-support-helper.localhost'

// A *.localhost helper is only reachable when the page itself is on localhost.
// From a public (https) page the browser blocks it as a private-network request
// ("trying to access other services"), so treat the tool as unavailable rather
// than firing a request that will fail. A deployed build must point
// AI_SUPPORT_URL at a real public endpoint to enable it.
function aiHelperReachable() {
  if (!AI_SUPPORT_URL) return false
  if (typeof window === 'undefined') return false
  try {
    const host = new URL(AI_SUPPORT_URL, window.location.href).hostname
    const helperIsLocal = host === 'localhost' || host.endsWith('.localhost')
    const pageIsLocal =
      window.location.hostname === 'localhost' ||
      window.location.hostname.endsWith('.localhost')
    return !(helperIsLocal && !pageIsLocal)
  } catch (e) {
    return false
  }
}

// UI state
const debugMode = ref(false)
const showPrivacyModal = ref(false)

// User search
const userSearch = ref('')
const searchingUser = ref(false)
const searchResults = ref([])
const noResults = ref(false)
const selectedUser = ref(null)

// Device summary (recent devices for the selected member)
const deviceSummary = ref(null)
const loadingDevices = ref(false)
const deviceError = ref('')

// Query input
const query = ref('')
// A question handed over from Forum replies that has not been asked yet. It goes in the box, and the
// member and any conversation stay as they are.
const forumQuestion = ref('')
watch(
  () => props.question,
  (q) => {
    if (!q?.text) return
    forumQuestion.value = q.text
    query.value = q.text
  },
  { immediate: true }
)
const {
  screenshots,
  screenshotError,
  addFiles,
  onPaste,
  removeScreenshot,
  takeScreenshots,
} = useSupportScreenshots()

// Processing
const isProcessing = ref(false)
const claudeSessionId = ref(null) // For Claude Code conversation continuity
const transcript = ref([]) // Running transcript: status line + conclusions (thinking steps)
// Live progress of a long-running tool (the member snapshot): {percent,
// section, etaMs, elapsedMs} from 'progress' SSE events, null when idle.
const toolProgress = ref(null)
// What the helper is checking right now, in plain words (see describeTool).
// null between checks and while it is composing.
const activity = ref(null)

// Conversation
const messages = ref([])
const debugLog = ref([])

// Refer to geeks
const showReferralModal = ref(false)
const referralNote = ref('')
const referring = ref(false)
const referralError = ref('')
const referralResult = ref(null)
// References of the referrals already sent about this member, so a later one threads under them.
const referralRefs = ref([])

// Every screenshot attached so far in this investigation, newest last. A referral carries up to
// REFERRAL_SCREENSHOTS of them; the most recent ones win.
const REFERRAL_SCREENSHOTS = 10
const conversationScreenshots = computed(() =>
  messages.value.flatMap((m) => m.images || []).slice(-REFERRAL_SCREENSHOTS)
)

// Template refs
const messagesContainer = ref(null)

const totalCost = computed(() => {
  return messages.value
    .filter((m) => m.role === 'assistant' && m.costUsd)
    .reduce((sum, m) => sum + m.costUsd, 0)
})

const totalTokens = computed(() => {
  return messages.value
    .filter((m) => m.role === 'assistant' && m.usage)
    .reduce(
      (acc, m) => {
        acc.inputTokens += m.usage.inputTokens || 0
        acc.outputTokens += m.usage.outputTokens || 0
        return acc
      },
      { inputTokens: 0, outputTokens: 0 }
    )
})

async function searchUsers() {
  if (!userSearch.value.trim()) return

  searchingUser.value = true
  searchResults.value = []
  noResults.value = false

  try {
    const userStore = useUserStore()
    userStore.clear()

    await userStore.searchUsers(userSearch.value.trim())

    // Get results and sort by last access
    searchResults.value = Object.values(userStore.list)
      .sort((a, b) => {
        return (
          new Date(b.lastaccess).getTime() - new Date(a.lastaccess).getTime()
        )
      })
      .slice(0, 10) // Limit to 10 results

    // Auto-select if only one result
    if (searchResults.value.length === 1) {
      selectUser(searchResults.value[0])
      return
    }

    noResults.value = searchResults.value.length === 0
  } catch (error) {
    console.error('User search error:', error)
    noResults.value = true
  } finally {
    searchingUser.value = false
  }
}

function selectUser(user) {
  selectedUser.value = user
  searchResults.value = []
  userSearch.value = ''
  // Fetch the device summary up front so support sees what the member is on.
  loadDeviceSummary(user.id)
  prefetchDump(user.id)
  // Focus the query input after Vue updates the DOM
  nextTick(() => {
    const textarea = document.querySelector('.log-analysis-container textarea')
    if (textarea) {
      textarea.focus()
    }
  })
}

function changeUser() {
  // Go back to member selection - clears the selected member, the
  // conversation, and any session/debug state tied to it.
  selectedUser.value = null
  messages.value = []
  query.value = forumQuestion.value
  claudeSessionId.value = null
  transcript.value = []
  activity.value = null
  debugLog.value = []
  searchResults.value = []
  userSearch.value = ''
  deviceSummary.value = null
  deviceError.value = ''
  referralNote.value = ''
  referralError.value = ''
  referralResult.value = null
  referralRefs.value = []
  takeScreenshots()
  showReferralModal.value = false
}

// Ask the helper to start fetching the member's snapshot now. Nearly every
// investigation starts with it and a big member's takes minutes, so it can
// download while the question is typed. Best effort: if this fails, the
// helper fetches it during the investigation as before.
function prefetchDump(userId) {
  if (!userId || !aiHelperReachable()) return
  const jwt = useAuthStore().auth?.jwt
  fetch(`${AI_SUPPORT_URL}/api/prefetch-dump`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      ...(jwt ? { Authorization: `Bearer ${jwt}` } : {}),
    },
    body: JSON.stringify({ userId }),
  }).catch(() => {})
}

// Fetch the recent-device summary for a member from the AI support helper.
// This is a deterministic (no-AI) endpoint, so it runs on select without cost.
async function loadDeviceSummary(userId) {
  deviceSummary.value = null
  deviceError.value = ''
  if (!userId) return
  if (!aiHelperReachable()) {
    deviceError.value =
      'The AI support helper is not available on this site (no reachable backend configured).'
    return
  }
  loadingDevices.value = true
  try {
    const authStore = useAuthStore()
    const jwt = authStore.auth?.jwt
    const res = await fetch(
      `${AI_SUPPORT_URL}/api/device-summary?userId=${encodeURIComponent(
        userId
      )}`,
      { headers: { ...(jwt ? { Authorization: `Bearer ${jwt}` } : {}) } }
    )
    if (!res.ok) {
      deviceError.value =
        res.status === 403
          ? 'Not authorised to view device data.'
          : `Could not load devices (${res.status}).`
      return
    }
    deviceSummary.value = await res.json()
  } catch (e) {
    deviceError.value = 'Device summary service is not available.'
  } finally {
    loadingDevices.value = false
  }
}

// "Chrome 150" / "Safari 17" — browser name with its major version when known.
function browserLabel(dev) {
  return dev.browserVersion
    ? `${dev.browser} ${dev.browserVersion}`
    : dev.browser
}

// The bold identity: a web browser shows "Chrome 150"; the app shows
// "App 3.2.28" (or just "App" until the app reports its version), so the app
// reads the same way as a browser — the thing, then its version, then the OS.
function primaryLabel(dev) {
  if (!dev.isApp) return browserLabel(dev)
  return dev.appVersion ? `App ${dev.appVersion}` : 'App'
}

// Tooltip for a window-size pill.
function windowTitle(win) {
  const s = `${win.sessions} session${win.sessions === 1 ? '' : 's'}`
  return `Window ${win.w}×${win.h} — ${s}`
}

// "Are they up to date?" badge, or null to show nothing. We can only judge the
// APP by version (needs an old app updating), WEB by build-date age (needs a
// refresh). `dev.freshness` is computed server-side; 'unknown' shows nothing
// rather than a misleading badge (e.g. before the frontend logs version/build).
function freshnessBadge(dev) {
  if (dev.freshness === 'current') {
    return {
      variant: 'success',
      text: 'up to date',
      title: dev.isApp
        ? 'Running the current app version.'
        : 'Loaded a recent web build.',
    }
  }
  if (dev.freshness === 'stale') {
    if (dev.isApp) {
      const cur = deviceSummary.value?.currentVersion
      return {
        variant: 'warning',
        text: 'update the app',
        title: `On v${dev.appVersion || '?'}${
          cur ? `; current is v${cur}` : ''
        } — they need to update the app.`,
      }
    }
    return {
      variant: 'warning',
      text: 'out of date',
      title: 'Running an old web build — a page refresh will update them.',
    }
  }
  return null
}

// Human "x ago" for an ISO timestamp (session_start ts or DB lastaccess).
function formatLastSeen(ts) {
  if (!ts) return ''
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return ''
  const mins = Math.round((Date.now() - d.getTime()) / 60000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins}m ago`
  const hrs = Math.round(mins / 60)
  if (hrs < 24) return `${hrs}h ago`
  const days = Math.round(hrs / 24)
  if (days < 7) return `${days}d ago`
  return d.toLocaleDateString()
}

function scrollToBottom() {
  nextTick(() => {
    const container = messagesContainer.value
    if (container) {
      container.scrollTop = container.scrollHeight
    }
  })
}

// A tool event names the tool and its raw arguments: a file path, a grep
// pattern, SQL. The volunteer is not reading code, so say what kind of check
// it is in their words. Anything unknown gets the generic label rather than
// an internal name leaking onto the screen.
const TOOL_ACTIVITY = {
  Read: 'Reading the code',
  Grep: 'Reading the code',
  Glob: 'Reading the code',
  identify_user: 'Identifying the member',
  get_user_dump: 'Building the member snapshot',
  query_dump: 'Querying the member snapshot',
  db_query: 'Querying the database',
  loki_search: 'Searching the logs',
  sentry_search: 'Checking Sentry for errors',
  discourse_search: 'Searching the Discourse forum',
  code_history_search: 'Checking the code history',
  git_fixed_already: 'Checking the code history',
}

function describeTool(message) {
  const name = String(message || '').split(' ')[0]
  return TOOL_ACTIVITY[name] || 'Checking'
}

function addDebugEntry(type, label, data) {
  if (debugMode.value) {
    debugLog.value.push({
      type,
      label,
      data,
      timestamp: new Date().toLocaleTimeString(),
    })
  }
}

async function submitQuery() {
  if (!query.value.trim() || isProcessing.value || !selectedUser.value) return

  const queryText = query.value
  query.value = ''
  forumQuestion.value = ''
  const attached = takeScreenshots()

  messages.value.push({
    role: 'user',
    content: queryText,
    images: attached,
  })
  scrollToBottom()

  isProcessing.value = true
  transcript.value = []
  toolProgress.value = null
  activity.value = null

  try {
    const result = await queryLogsForUser(queryText, attached)

    messages.value.push({
      role: 'assistant',
      content: result.analysis,
      costUsd: result.costUsd,
      usage: result.usage,
      runId: result.runId,
    })
    scrollToBottom()
  } catch (error) {
    console.error('Query error:', error)
    addDebugEntry('error', 'Query Error', { message: error.message })
    messages.value.push({
      role: 'assistant',
      content: `Error: ${error.message}`,
    })
    scrollToBottom()
  } finally {
    isProcessing.value = false
    transcript.value = []
    toolProgress.value = null
    activity.value = null
  }
}

async function queryLogsForUser(userQuery, attached = []) {
  if (!aiHelperReachable()) {
    return {
      analysis:
        '**AI Support Helper unavailable**\n\nThis tool has no reachable backend on this site. It runs against a support backend that is only wired up in the internal/dev environment.',
      costUsd: 0,
    }
  }
  try {
    const requestBody = {
      query: userQuery,
      userId: selectedUser.value?.id || 0,
    }
    if (attached.length) requestBody.images = forHelper(attached)

    // Include Claude session ID for conversation continuity
    if (claudeSessionId.value) {
      requestBody.claudeSessionId = claudeSessionId.value
    }

    addDebugEntry('request', 'Log Analysis Request', {
      ...requestBody,
      images: attached.map((a) => a.name),
    })

    // Forward the moderator's JWT so the helper can verify they are an
    // authenticated mod/support before running any log analysis.
    const authStore = useAuthStore()
    const jwt = authStore.auth?.jwt

    // Use SSE for streaming progress updates
    const response = await fetch(`${AI_SUPPORT_URL}/api/log-analysis`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'text/event-stream',
        ...(jwt ? { Authorization: `Bearer ${jwt}` } : {}),
      },
      body: JSON.stringify(requestBody),
    })

    if (!response.ok) {
      if (response.status === 404) {
        return {
          analysis:
            '**Log Analysis Service**\n\nThe AI-powered log analysis service is not yet available.',
          costUsd: 0,
        }
      }
      const errorData = await response.json().catch(() => ({}))
      if (response.status === 410 || errorData.error === 'SESSION_EXPIRED') {
        claudeSessionId.value = null
        return {
          analysis:
            '**Session Expired**\n\nPlease ask your question again to start a new session.',
          costUsd: null,
        }
      }
      throw new Error(errorData.message || 'Failed to query logs')
    }

    // Read SSE stream for progress updates
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    let resultData = null

    while (true) {
      const { done, value } = await reader.read()
      if (done) break

      buffer += decoder.decode(value, { stream: true })
      const lines = buffer.split('\n')
      buffer = lines.pop() // Keep incomplete line in buffer

      for (const line of lines) {
        if (line.startsWith('data: ')) {
          try {
            const event = JSON.parse(line.slice(6))
            if (event.type === 'result') {
              resultData = event
              // The transcript is only for "while we're working" - once we
              // have the final answer it's replaced by the assistant message.
              transcript.value = []
            } else if (event.type === 'error') {
              throw new Error(event.message)
            } else if (event.type === 'progress') {
              // Structured tool progress (the member snapshot) - drives the
              // progress bar rather than the transcript.
              toolProgress.value =
                event.message && !event.message.done ? event.message : null
            } else if (event.type === 'tool') {
              // Not listed in the transcript - see the activity line in the
              // template. The raw call is still wanted when something goes
              // wrong (which SQL, which file), so Debug keeps it.
              activity.value = describeTool(event.message)
              addDebugEntry('tool', 'Tool call', event.message)
              scrollToBottom()
            } else if (event.type === 'thinking' || event.type === 'status') {
              transcript.value.push({ type: event.type, text: event.message })
              // A conclusion means the last check has finished.
              if (event.type === 'thinking') activity.value = null
              scrollToBottom()
            }
          } catch (e) {
            if (e.message !== 'Unexpected end of JSON input') {
              throw e
            }
          }
        }
      }
    }

    if (!resultData) {
      return {
        analysis: 'No response received from analysis service.',
        costUsd: 0,
      }
    }

    // Save Claude session ID for conversation continuity
    if (resultData.claudeSessionId) {
      claudeSessionId.value = resultData.claudeSessionId
    }

    addDebugEntry('response', 'Log Analysis Response', {
      analysisLength: resultData.analysis?.length || 0,
      costUsd: resultData.costUsd,
      usage: resultData.usage,
      claudeSessionId: resultData.claudeSessionId,
      isNewSession: resultData.isNewSession,
    })

    return {
      analysis: resultData.analysis || 'No analysis available.',
      costUsd: resultData.costUsd,
      usage: resultData.usage,
      // The recorded run, so the volunteer can rate the answer.
      runId: resultData.runId || null,
    }
  } catch (error) {
    if (error.message.includes('fetch')) {
      const userInfo = selectedUser.value
        ? `\n\nUser ID for manual search: **${selectedUser.value.id}**`
        : ''
      return {
        analysis: `**Log Analysis Service**\n\nThe AI log analysis service is not currently running.${userInfo}`,
        costUsd: null,
      }
    }
    return {
      analysis: `Unable to query logs: ${error.message}`,
      costUsd: null,
    }
  }
}

function openReferral() {
  referralError.value = ''
  referralResult.value = null
  showReferralModal.value = true
}

// Hand the whole investigation to the geeks by email.
//
// The message bodies are sent as the HTML this component already rendered -
// the same DOMPurify.sanitize(marked(...)) output that is on screen - so the
// email is a faithful copy of what the volunteer was looking at rather than a
// second, subtly different rendering. The server strips active content again
// before it goes anywhere near an inbox.
async function sendReferral() {
  const note = referralNote.value.trim()
  if (!note || referring.value) return

  referring.value = true
  referralError.value = ''

  try {
    const authStore = useAuthStore()
    const jwt = authStore.auth?.jwt

    const res = await fetch(`${AI_SUPPORT_URL}/api/refer-to-geeks`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        ...(jwt ? { Authorization: `Bearer ${jwt}` } : {}),
      },
      body: JSON.stringify({
        note,
        member: {
          id: selectedUser.value?.id,
          displayname: selectedUser.value?.displayname,
          email: selectedUser.value?.email,
        },
        deviceSummary: deviceSummary.value,
        // Tokens, not money: the helper runs on a Claude subscription, so a
        // per-query dollar figure is a notional list price nobody is charged
        // and has no business in a referral email.
        messages: messages.value.map((m) => ({
          role: m.role,
          content: m.content,
          html: formatMessageContent(m),
          usage: m.usage,
        })),
        totals: {
          inputTokens: totalTokens.value.inputTokens,
          outputTokens: totalTokens.value.outputTokens,
        },
        modToolsUrl: window.location.origin,
        screenshots: forHelper(conversationScreenshots.value),
        earlierRefs: referralRefs.value,
      }),
    })

    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      referralError.value =
        data.message || `Could not send the referral (${res.status}).`
      return
    }

    referralResult.value = { ok: true, ref: data.ref }
    referralRefs.value = [...referralRefs.value, data.ref]
    showReferralModal.value = false
    referralNote.value = ''
  } catch (e) {
    referralError.value = `Could not reach the support helper: ${e.message}`
  } finally {
    referring.value = false
  }
}

function formatMessageContent(msg) {
  if (!msg.content) return ''
  // The answer is Claude's markdown, but it can quote member-supplied data
  // (chat text, display names, post bodies) verbatim. Sanitise the rendered
  // HTML so a member cannot plant <script>/<img onerror> to run in a support
  // volunteer's browser and steal their JWT.
  return DOMPurify.sanitize(marked(msg.content))
}

function formatTokenCounts(usage) {
  if (!usage) return ''
  const input = usage.inputTokens || 0
  const output = usage.outputTokens || 0
  if (!input && !output) return ''
  return `${input.toLocaleString('en-US')} in / ${output.toLocaleString(
    'en-US'
  )} out tokens`
}

function formatDebugData(data) {
  if (typeof data === 'string') return data
  return JSON.stringify(data, null, 2)
}

function cancelQuery() {
  isProcessing.value = false
  transcript.value = []
  toolProgress.value = null
  activity.value = null
}

function formatDate(dateStr) {
  if (!dateStr) return ''
  const date = new Date(dateStr)
  return date.toLocaleDateString() + ' ' + date.toLocaleTimeString()
}
</script>

<style scoped lang="scss">
.log-analysis-container {
  border: 1px solid #dee2e6;
  background: #f8f9fa;
}

.log-analysis-header {
  padding: 0.75rem 1rem;
  background: #ffffff;
  border-bottom: 1px solid #dee2e6;
}

.session-cost {
  font-size: 0.8rem;
  color: #757575;
  font-weight: normal;
}

.session-tokens {
  color: #9e9e9e;
}

.selected-user-chip {
  font-size: 0.85rem;
  padding: 0.15rem 0.5rem;
  background: #e9ecef;
  border-radius: 1rem;
}

.log-analysis-step {
  background: #ffffff;
  border-bottom: 1px solid #dee2e6;
}

.user-results {
  max-height: 300px;
  overflow-y: auto;
}

.user-result-item {
  border: 1px solid #dee2e6;
  cursor: pointer;
  transition: background-color 0.15s;

  &:hover {
    background-color: #e9ecef;
  }
}

.log-analysis-messages {
  background: #f5f5f5;
  min-height: 200px;
  max-height: 500px;
  overflow-y: auto;
  flex: 1;
}

.message-item {
  padding: 0.75rem 1rem;
  border-radius: 0.5rem;
  max-width: 85%;
  background: #ffffff;
}

.message-user {
  margin-left: auto;
  border: 2px solid #28a745;
  border-bottom-right-radius: 0.125rem;
}

.message-user .message-header {
  color: #28a745;
}

.message-assistant {
  margin-right: auto;
  border: 2px solid #007bff;
  border-bottom-left-radius: 0.125rem;
}

.message-assistant .message-header {
  color: #007bff;
}

.message-cost {
  margin-top: 0.5rem;
  font-size: 0.7rem;
  color: #9e9e9e;
  text-align: right;
}

.chat-input-area {
  background: #ffffff;
  border-top: 1px solid #dee2e6;
}

/* Referral bar - deliberately stands out from the chat so handing over is an
   obvious next step rather than a hidden one. */
.message-screenshot {
  width: 96px;
  height: 96px;
  object-fit: cover;
  border: 1px solid #ccc;
  border-radius: 4px;
}

.referral-bar {
  background: #fff3cd;
  border-top: 1px solid #dee2e6;
  border-bottom: 1px solid #ffe69c;
}

.message-content {
  :deep(p) {
    margin-bottom: 0.5rem;

    &:last-child {
      margin-bottom: 0;
    }
  }

  :deep(ul),
  :deep(ol) {
    margin-bottom: 0.5rem;
  }

  :deep(code) {
    background: #e9ecef;
    padding: 0.1rem 0.3rem;
    font-size: 0.85em;
  }
}

/* Running transcript ("thinking" steps while processing) */
.transcript-list {
  margin: 0;
  padding-left: 1.25rem;
  font-size: 0.85em;
  color: #495057;
}

.transcript-step {
  padding: 0.1rem 0;
}

/* The one-line "what is being checked" indicator under the conclusions */
.transcript-activity {
  color: #6f42c1;
}

.transcript-step.transcript-thinking {
  color: #495057;
  font-style: italic;
}

.transcript-step.transcript-status {
  color: #6c757d;
}

/* Debug panel styles */
.debug-panel {
  background: #263238;
  color: #eceff1;
  border-bottom: 1px solid #dee2e6;
  max-height: 300px;
  overflow-y: auto;

  h6 {
    color: #80cbc4;
    margin-bottom: 0.5rem;
  }
}

.debug-entries {
  font-family: monospace;
  font-size: 0.85em;
}

.debug-entry {
  border-radius: 4px;

  &.debug-request {
    background: #1b5e20;
    border-left: 3px solid #4caf50;
  }

  &.debug-response {
    background: #0d47a1;
    border-left: 3px solid #2196f3;
  }

  &.debug-error {
    background: #b71c1c;
    border-left: 3px solid #f44336;
  }
}

.debug-header {
  font-size: 0.9em;
}

.debug-data {
  background: rgba(0, 0, 0, 0.2);
  padding: 0.5rem;
  border-radius: 3px;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 150px;
  overflow-y: auto;
  color: #b0bec5;
}

/* Device summary panel */
.device-summary h6 {
  font-size: 0.95rem;
}

.device-card {
  border: 1px solid #dee2e6;
  border-radius: 0.5rem;
  background: #ffffff;
  min-width: 210px;
  font-size: 0.85rem;
}

.device-browser-icon {
  font-size: 1.05rem;
  color: #495057;
}

.device-screen {
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.device-pill {
  display: inline-block;
  padding: 0.1rem 0.45rem;
  border-radius: 1rem;
  background: #e7f1ff;
  color: #0d6efd;
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.device-meta {
  font-size: 0.75rem;
}

.device-unavailable {
  border-top: 1px dashed #dee2e6;
  padding-top: 0.4rem;
}

.gap-1 {
  gap: 0.25rem;
}

.gap-2 {
  gap: 0.5rem;
}

.gap-3 {
  gap: 1rem;
}
</style>
