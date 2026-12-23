<template>
  <b-modal
    ref="modal"
    scrollable
    size="lg"
    no-stacking
    dialog-class="maxWidth"
    @hidden="onHide"
  >
    <template #title>
      <h3 class="d-flex justify-content-between">
        {{ message.subject }}
        <div>
          <MessageAvailability
            :availablenow="message.availablenow"
            :partgone="message.partgone"
            :availableinitially="message.availableinitially"
            :bulkcount="message.bulkcount"
            badge-class="lg ms-2"
          />
        </div>
      </h3>
    </template>
    <template #default>
      <NoticeMessage v-if="type === 'Withdrawn'" variant="info">
        <p>
          If everything worked out OK, then use
          <strong
            >Mark as <span v-if="message.type === 'Offer'">TAKEN</span
            ><span v-else>RECEIVED</span></strong
          >
          to let us know.
        </p>
        <div v-if="message.type === 'Offer'">
          <p>
            Only use <strong>Withdraw</strong> if you didn't manage to pass on
            this item on Freegle, and it's no longer available.
          </p>
        </div>
        <div v-else>
          <p>
            Only use <strong>Withdraw</strong> if you are no longer looking for
            this item.
          </p>
        </div>
      </NoticeMessage>
      <div v-if="type === 'Taken'" ref="takenSection">
        <OutcomeBy
          :availablenow="
            typeof message.availablenow === 'number' ? message.availablenow : 1
          "
          :type="type"
          :msgid="message.id"
          :left="left"
          :taken-by="takenBy"
          :choose-error="chooseError"
          :invalid="submittedWithNoSelectedUser"
          @took-users="took"
        />
        <div v-if="showSplitChoice" class="mt-3">
          <div class="strong">Is that everything?</div>
          <!-- Two clear choices, the chosen one ticked. The old pair differed
               only in shade, so a member tapped the one already chosen, saw
               nothing change, then tapped the other and left the post up
               without knowing (Discourse 10284). -->
          <div class="split-choice mt-1" role="radiogroup">
            <b-button
              :variant="allGone ? 'primary' : 'outline-secondary'"
              :pressed="allGone"
              role="radio"
              :aria-checked="allGone"
              class="all-gone"
              @click="allGone = true"
            >
              <v-icon :icon="allGone ? 'check-circle' : 'circle'" />
              Yes, it's all gone
            </b-button>
            <b-button
              :variant="allGone ? 'outline-secondary' : 'primary'"
              :pressed="!allGone"
              role="radio"
              :aria-checked="!allGone"
              class="some-left"
              @click="allGone = false"
            >
              <v-icon :icon="allGone ? 'circle' : 'check-circle'" />
              No, some are left
            </b-button>
          </div>
          <NoticeMessage v-if="!allGone" variant="warning" class="mt-2">
            Your post will stay up so people can ask for the rest. When it's all
            gone, mark it TAKEN again and choose "Yes, it's all gone".
          </NoticeMessage>
        </div>
      </div>
      <div v-if="showCompletion">
        <div
          v-if="type === 'Taken' && tookUsers?.length && otherRepliers?.length"
        >
          <label :for="`${formId}-message-for-other-people`" class="strong">
            Message for other people who replied (optional):
          </label>
          <b-form-textarea
            :id="`${formId}-message-for-other-people`"
            v-model="completionMessage"
            :rows="3"
            :max-rows="6"
            class="mt-1"
            placeholder="e.g. Thanks for the interest. Sorry, this went to someone else."
          />
          <p class="mt-1 text-muted small">
            <v-icon icon="lock" /> We'll send this same message privately in
            Chat to each other freegler who replied to your post.
          </p>
        </div>
        <hr class="mb-0" />
        <div>
          <div class="mt-3 strong">
            How do you feel about freegling just now?
          </div>
          <b-button-group class="d-none d-md-block mt-1">
            <b-button
              :pressed="happiness === 'Happy'"
              :variant="happiness === 'Happy' ? 'info' : 'primary'"
              size="lg"
              class="shadow-none"
              @click="happiness = 'Happy'"
            >
              <v-icon icon="smile" scale="2" /> Happy
            </b-button>
            <b-button
              :pressed="happiness === 'Fine'"
              :variant="happiness === 'Fine' ? 'info' : 'white'"
              size="lg"
              class="shadow-none"
              @click="happiness = 'Fine'"
            >
              <v-icon icon="meh" scale="2" color="grey" /> Fine
            </b-button>
            <b-button
              :pressed="happiness === 'Unhappy'"
              :variant="happiness === 'Unhappy' ? 'info' : 'danger'"
              size="lg"
              class="shadow-none"
              @click="happiness = 'Unhappy'"
            >
              <v-icon icon="frown" scale="2" /> Sad
            </b-button>
          </b-button-group>
          <b-button-group class="d-block d-md-none">
            <b-button
              :pressed="happiness === 'Happy'"
              :variant="happiness === 'Happy' ? 'info' : 'primary'"
              size="md"
              class="shadow-none"
              @click="happiness = 'Happy'"
            >
              <v-icon icon="smile" scale="2" /> Happy
            </b-button>
            <b-button
              :pressed="happiness === 'Fine'"
              :variant="happiness === 'Fine' ? 'info' : 'white'"
              size="md"
              class="shadow-none"
              @click="happiness = 'Fine'"
            >
              <v-icon icon="meh" scale="2" color="grey" /> Fine
            </b-button>
            <b-button
              :pressed="happiness === 'Unhappy'"
              :variant="happiness === 'Unhappy' ? 'info' : 'danger'"
              size="md"
              class="shadow-none"
              @click="happiness = 'Unhappy'"
            >
              <v-icon icon="frown" scale="2" /> Sad
            </b-button>
          </b-button-group>
        </div>
        <NoticeMessage
          v-if="happiness !== null && type === 'Taken'"
          class="mt-2"
        >
          You can use the thumbs up/down buttons above to say how things went
          with other freeglers.
        </NoticeMessage>
        <div>
          <label
            :for="`${formId}-it-went-well-badly-becau`"
            class="mt-4 strong"
          >
            It went well/badly because:
          </label>
          <b-form-textarea
            :id="`${formId}-it-went-well-badly-becau`"
            v-model="comments"
            rows="3"
            max-rows="6"
            class="border-primary mt-1"
          />
          <div class="text-muted small mt-2">
            <span
              v-if="
                happiness === null ||
                happiness === 'Happy' ||
                happiness === 'Fine'
              "
            >
              <v-icon icon="globe-europe" /> Your comments may be public
            </span>
            <span v-if="happiness === 'Unhappy'">
              <v-icon icon="lock" /> Your comments will only go to our
              volunteers
            </span>
          </div>
        </div>
      </div>
      <NoticeMessage
        v-if="isBulk && message.availableinitially > 1 && left > 0"
        variant="warning"
      >
        There will still be some left. If you're giving them all away now,
        please adjust the numbers above.
      </NoticeMessage>
    </template>
    <template #footer>
      <div>
        <div class="d-flex flex-wrap justify-content-end">
          <b-button variant="secondary" @click="cancel"> Cancel </b-button>
          <SpinButton
            variant="primary"
            icon-name="save"
            :label="buttonLabel"
            class="ms-2"
            @handle="submit"
          />
        </div>
      </div>
    </template>
  </b-modal>
</template>
<script setup>
import { ref, computed, nextTick, useId } from 'vue'
import OutcomeBy from './OutcomeBy'
import MessageAvailability from './MessageAvailability'
import SpinButton from './SpinButton'
import { useMessageStore } from '~/stores/message'
import { useAuthStore } from '~/stores/auth'
import NoticeMessage from '~/components/NoticeMessage'
import { useOurModal } from '~/composables/useOurModal'
import { FlowName, useFlowTelemetry } from '~/composables/useFlowTelemetry'
import { isAutoSplit, isClearance } from '~/composables/useAutoSplit'
import { focusProblem } from '~/composables/useFocusProblem'

// Unique per instance so label/for pairs never clash when the component renders twice.
const formId = useId()

const props = defineProps({
  id: {
    type: Number,
    required: true,
  },
  takenBy: {
    type: Object,
    required: false,
    default: null,
  },
  type: {
    type: String,
    required: false,
    default: null,
  },
})

const emit = defineEmits(['hidden'])

const messageStore = useMessageStore()
const authStore = useAuthStore()
const { modal, hide } = useOurModal()

// Flow telemetry: the modal opens as soon as it mounts, so that is where the flow starts.
const flow = useFlowTelemetry(FlowName.CHAT_OUTCOME)
flow.start(props.type || 'unknown')
flow.enterStep('choose')

const { $bus } = useNuxtApp()

const happiness = ref(null)
const comments = ref(null)
const tookUsers = ref([])
const chooseError = ref(false)
const submittedWithNoSelectedUser = ref(false)
const completionMessage = ref(null)
const takenSection = ref(null)

// Marking a post TAKEN usually means it has all gone, so that is where this
// starts; the choice below is how you say otherwise.
const allGone = ref(true)

const message = computed(() => {
  return messageStore?.byId(props.id)
})

// Bulk clearance offers still count items out one by one. Ordinary posts do
// not: we ask who took some and whether any are left, and never make the
// member reconcile numbers.
const isBulk = computed(() => isClearance(message.value))

// An automatically split post is marked taken like an ordinary one, but is not asked
// whether any are left: its items are marked TAKEN one by one in My Posts.
const showSplitChoice = computed(
  () =>
    props.type === 'Taken' &&
    !isBulk.value &&
    !isAutoSplit(message.value) &&
    message.value.availableinitially > 1
)

const left = computed(() => {
  let leftVal = message.value.availablenow ? message.value.availablenow : 1

  for (const u of tookUsers.value) {
    if (u.userid >= 0) {
      leftVal -= u.count || 0
    }
  }

  return leftVal
})

const showCompletion = computed(() => {
  // We ask how it went once the post is finished with: on withdrawal, on a
  // single item, when a bulk offer has counted down to nothing, and on an
  // ordinary post when the member says everything has gone.
  if (props.type === 'Withdrawn' || message.value.availableinitially === 1) {
    return true
  }

  return isBulk.value ? left.value === 0 : allGone.value
})

const otherRepliers = computed(() => {
  const ret = []

  if (message.value?.replies) {
    message.value.replies.forEach((u) => {
      if (u.userid > 0) {
        let found = false

        for (const t of tookUsers.value) {
          if (t.userid === u.userid) {
            found = true
            break
          }
        }

        if (!found) {
          ret.push({
            userid: u.userid,
            displayname: u.displayname,
          })
        }
      }
    })
  }

  return ret
})

const submitDisabled = computed(() => {
  // Only meaningful while counts exist: it catches a bulk single-item post
  // where nobody has actually been given anything. On an ordinary post the
  // empty-selection check in submit() does that job.
  const ret =
    isBulk.value &&
    props.type === 'Taken' &&
    message.value.availableinitially === 1 &&
    left.value === 1
  return ret
})

// Outcomes themselves are global (a physical item is taken everywhere), but
// the donation-ask modal that listens to the `outcome` bus event needs ONE
// group to render its fundraising context. Pick the message group the user
// is also a member of, preferring most-recent arrival; fall back to the
// message's first group when there's no overlap.
const groupid = computed(() => {
  const groups = message.value?.groups || []
  if (!groups.length) return null
  const myGroupIds = new Set(
    (authStore.groups || []).map((g) => Number.parseInt(g.groupid))
  )
  const shared = groups
    .filter((g) => myGroupIds.has(Number.parseInt(g.groupid)))
    .sort((a, b) => new Date(b.arrival || 0) - new Date(a.arrival || 0))
  return (shared[0] || groups[0]).groupid
})

const buttonLabel = computed(() => {
  if (!props.type) {
    return 'Submit'
  } else if (props.type === 'Withdrawn') {
    return 'Withdraw'
  } else if (showSplitChoice.value && !allGone.value) {
    // Saving with some left does not mark the post TAKEN, so the button must
    // not say it does.
    return 'Save, keep my post up'
  } else {
    return 'Mark as ' + props.type.toUpperCase()
  }
})

function took(users) {
  tookUsers.value = users
}

async function submit(callback) {
  if (props.type === 'Taken' && !tookUsers.value.length) {
    flow.validationFailed('taker', 'missing')
    chooseError.value = true
    submittedWithNoSelectedUser.value = true
    callback()

    // The question is at the top and the button is at the bottom, so on a phone the message
    // appears off the top of the screen. OutcomeBy has a list for each width: use the one shown.
    await nextTick()
    focusProblem(
      [...(takenSection.value?.querySelectorAll('select') || [])].find(
        (el) => el.offsetParent !== null
      )
    )
    return
  } else {
    chooseError.value = false
    submittedWithNoSelectedUser.value = false
  }

  let complete = false

  if (submitDisabled.value) {
    flow.validationFailed('form', 'incomplete')
    chooseError.value = true
    callback()
  } else {
    flow.submit()

    try {
      if (props.type === 'Withdrawn' || props.type === 'Received') {
        complete = true
      } else {
        complete = isBulk.value ? left.value === 0 : allGone.value

        for (const u of tookUsers.value) {
          const userid = u.userid > 0 ? u.userid : null

          if (!isBulk.value) {
            // No count: the server records one against the taker, which is all
            // the "part gone" badge needs to know.
            await messageStore.addBy(message.value.id, userid)
          } else if (u.count > 0) {
            await messageStore.addBy(message.value.id, userid, u.count)
          } else {
            await messageStore.removeBy(message.value.id, userid)
          }
        }
      }

      if (complete) {
        // The post is being taken/received.
        await messageStore.update({
          action: 'Outcome',
          id: props.id,
          outcome: props.type,
          happiness: happiness.value,
          comment: comments.value,
          message: completionMessage.value,
        })

        // Refetch the message to ensure the outcome is reflected in the store
        // For withdrawn messages that were pending, the fetch may fail as they get deleted
        try {
          await messageStore.fetch(props.id)
        } catch (error) {
          if (props.type === 'Withdrawn') {
            // Suppress fetch errors for withdrawn messages as they may have been deleted
            console.log(
              'Suppressed fetch error for withdrawn message:',
              error.message
            )
          } else {
            throw error
          }
        }
      } else {
        // Some are left, so the post stays up. Fetch it again so the card
        // shows "Part gone" at once: without that nothing on the page changed,
        // and the member could not tell the save had done anything.
        await messageStore.fetch(props.id, true)
      }
    } catch (e) {
      flow.submitResult(false, e?.response?.status ?? null, 'error')
      throw e
    }

    flow.submitResult(true, 200, null)
    flow.completeStep()
    flow.complete()

    callback()
    hide()
  }
}

function onHide() {
  flow.abandon('closed')

  // We're having trouble capturing events from this modal, so use root as a bus.
  $bus.$emit('outcome', {
    groupid: groupid.value,
    outcome: props.type,
  })

  tookUsers.value = []
  happiness.value = null
  allGone.value = true
  emit('hidden')
}

function cancel() {
  tookUsers.value = []
  happiness.value = null
  allGone.value = true
  hide()
}
</script>
<style scoped lang="scss">
@import 'bootstrap/scss/functions';
@import 'bootstrap/scss/variables';
@import 'bootstrap/scss/mixins/_breakpoints';

@include media-breakpoint-down(md) {
  :deep(.maxWidth) {
    max-width: calc(100vw - 16px);
  }
}

:deep(.btn-group .btn) {
  border: 1px solid black;
}

.split-choice {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;

  .btn {
    flex: 1 1 12rem;
    text-align: start;
  }
}
</style>
