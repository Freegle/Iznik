<template>
  <div id="microvolunteering">
    <client-only v-if="me">
      <b-modal
        v-model="showInvite"
        scrollable
        variant="info"
        size="lg"
        no-stacking
        no-fade
      >
        <template #header>
          <h1 class="w-100">Help keep Freegle running smoothly</h1>
        </template>
        <template #default>
          <b-card-text>
            <p v-if="mod" class="text-muted small">
              (This is something members see. You're seeing it too even though
              you're a mod, so you can see what it looks like to them.)
            </p>
            <p>
              <strong
                >Would you like to keep freegling smooth and safe for people?
                You can help!</strong
              >
            </p>
            <p>
              If you're up for it, we can show you the occasional thing on
              Freegle that needs checking over to make sure it's ok.
            </p>
            <p>
              It'll only take a few seconds, and you'll be helping out other
              people in the Freegle community. Plus you'll get a little
              "Supporter" badge, which other people can see, to say thank you.
            </p>
            <p>
              We'll also keep in touch by email about what's happening in
              Freegle and other ways you can support Freegle in future.
            </p>
          </b-card-text>
        </template>
        <template #footer>
          <div class="d-flex justify-content-between w-100 flex-wrap">
            <b-button
              variant="primary"
              class="mb-1"
              @click="inviteResponse(true)"
            >
              Yes, I'm happy to do that
            </b-button>
            <b-button
              variant="secondary"
              class="mb-1"
              @click="inviteResponse(false)"
            >
              No, that's not my thing
            </b-button>
          </div>
        </template>
      </b-modal>
      <b-modal
        v-model="showTask"
        scrollable
        variant="info"
        size="lg"
        :no-close-on-backdrop="force && !gate"
        :hide-header-close="force && !gate"
        :no-close-on-esc="force && !gate"
        :hide-footer="gate"
        :modal-class="gate ? 'reply-gate-modal' : undefined"
        :header-class="isUx ? 'py-2' : undefined"
        :body-class="isUx ? 'py-1' : undefined"
        :footer-class="isUx ? 'py-1 px-2' : undefined"
        no-fade
        @hidden="taskHidden"
      >
        <template #header>
          <div class="d-flex flex-column w-100">
            <div v-if="task">
              <h1
                class="w-100"
                :class="isUx ? 'header--size4 mb-0' : 'header--size3'"
              >
                <span v-if="!isUx" class="float-end">
                  <span class="small d-inline-flex justify-content-start">
                    <v-icon
                      v-for="i in done"
                      :key="'hearta-' + i"
                      class="me-1 text-danger"
                      icon="heart"
                    />
                    <v-icon
                      v-for="i in todo"
                      :key="'heartb-' + i"
                      class="me-1 text-faded"
                      icon="heart"
                    />
                  </span>
                </span>
                <span v-if="gate"> Before you send more replies today </span>
                <span v-else-if="task.type === 'CheckMessage'">
                  Does this post look OK?
                </span>
                <span v-else-if="task.type === 'PhotoRotate'">
                  Photo Rotate
                </span>
                <span v-else-if="task.type === 'AIImageReview'">
                  AI Image Review
                </span>
                <span v-else-if="task.type === 'EEELabel'">
                  Help train Freegle's photo recognition
                </span>
                <span v-else-if="isUx">A question about Freegle</span>
              </h1>
              <div v-if="gate" class="fw-bold">
                You've replied to a lot of posts today. Please check one post
                for us first.
              </div>
              <div v-else-if="!isUx" class="fw-bold">
                These little things help Freegle run smoothly. Thank you!
              </div>
            </div>
          </div>
        </template>
        <template #default>
          <b-card-text>
            <p v-if="mod && !isUx" class="text-muted small">
              (This is something members see. You're seeing it too even though
              you're a mod, so you can see what it looks like to them.)
            </p>
            <div v-if="task" :key="bump">
              <NoticeMessage
                v-if="gate && gateWrong"
                variant="warning"
                class="mb-2"
                data-testid="gate-wrong"
              >
                That's not what other freeglers said about that post. Have
                another look at a different one.
              </NoticeMessage>
              <div v-if="task.type === 'CheckMessage'">
                <MicroVolunteeringCheckMessage
                  :id="task.msgid"
                  :gate="gate"
                  @next="considerNext"
                />
              </div>
              <div v-else-if="task.type === 'Facebook'">
                <MicroVolunteeringFacebook
                  :id="task.facebook.postid"
                  @next="considerNext"
                />
              </div>
              <div v-else-if="task.type === 'PhotoRotate'">
                <MicroVolunteeringPhotosRotate
                  :photos="task.photos"
                  @done="considerNext"
                />
              </div>
              <div v-else-if="task.type === 'Survey2'">
                <MicroVolunteeringSurvey :url="task.url" @done="considerNext" />
              </div>
              <div v-else-if="task.type === 'AIImageReview'">
                <MicroVolunteeringAIImageReview
                  :aiimage="task.aiimage"
                  @next="considerNext"
                />
              </div>
              <div v-else-if="task.type === 'EEELabel'">
                <MicroVolunteeringEeeLabel
                  :item="task.eeelabel"
                  @next="considerNext"
                />
              </div>
              <div v-else-if="task.type === 'UxPrompt'">
                <MicroVolunteeringUxPrompt
                  :prompt="task.uxprompt"
                  @skipped="uxSkipped"
                  @next="considerNext"
                />
              </div>
              <div v-else-if="task.type === 'Invite'">
                <MicroVolunteeringInvite @next="considerNext" />
              </div>
              <div v-else>Unknown task {{ task }}</div>
              <!--              <p>You can also:</p>-->
              <!--              <TrustPilot />-->
            </div>
          </b-card-text>
        </template>
        <template v-if="!force && !gate" #footer>
          <div class="d-flex justify-content-between flex-wrap w-100">
            <b-button
              v-if="inviteAccepted && !force"
              variant="link"
              :size="isUx ? 'sm' : undefined"
              :class="isUx ? 'px-1' : 'mb-1'"
              @click="stopIt"
            >
              Don't ask me again
            </b-button>
            <b-button
              variant="secondary"
              :size="isUx ? 'sm' : undefined"
              :class="isUx ? 'px-1' : 'mb-1'"
              @click="doneForNow"
            >
              Ask again tomorrow
            </b-button>
          </div>
        </template>
      </b-modal>
    </client-only>
  </div>
</template>
<script setup>
import { defineAsyncComponent, ref, computed, onMounted } from 'vue'
import dayjs from 'dayjs'
import { useMicroVolunteeringStore } from '~/stores/microvolunteering'
import { useMiscStore } from '~/stores/misc'
import { useAuthStore } from '~/stores/auth'
import { useMe } from '~/composables/useMe'
import { useClientLog } from '~/composables/useClientLog'
import NoticeMessage from '~/components/NoticeMessage'

const MicroVolunteeringFacebook = defineAsyncComponent(
  () => import('./MicroVolunteeringFacebook')
)
const MicroVolunteeringPhotosRotate = defineAsyncComponent(
  () => import('./MicroVolunteeringPhotosRotate')
)
const MicroVolunteeringCheckMessage = defineAsyncComponent(
  () => import('./MicroVolunteeringCheckMessage')
)
const MicroVolunteeringSurvey = defineAsyncComponent(
  () => import('./MicroVolunteeringSurvey')
)
const MicroVolunteeringInvite = defineAsyncComponent(
  () => import('./MicroVolunteeringInvite')
)
const MicroVolunteeringAIImageReview = defineAsyncComponent(
  () => import('./MicroVolunteeringAIImageReview')
)
const MicroVolunteeringEeeLabel = defineAsyncComponent(
  () => import('./MicroVolunteeringEeeLabel')
)
const MicroVolunteeringUxPrompt = defineAsyncComponent(
  () => import('./MicroVolunteeringUxPrompt')
)

const props = defineProps({
  force: {
    type: Boolean,
    required: false,
    default: false,
  },
  // Experiment: the reply gate. One graded task, whose answer other members have already
  // settled; the gate opens on a right answer (verified) and gives up after three wrong
  // ones (failed). Implies force.
  gate: {
    type: Boolean,
    required: false,
    default: false,
  },
})

const emit = defineEmits(['verified', 'failed', 'dismissed'])

const gateWrong = ref(false)
const gateAttempts = ref(0)
const GATE_MAX_ATTEMPTS = 3

const microVolunteeringStore = useMicroVolunteeringStore()
const miscStore = useMiscStore()
const authStore = useAuthStore()
const clientLog = useClientLog()
// Use both fetchMe and me from useMe composable for consistency
const { fetchMe, me } = useMe()
const debug = false

if (debug) {
  miscStore.set({
    key: 'microvolunteeringlastask',
    value: null,
  })
}

const showInvite = ref(false)
const fetchTask = ref(false)
const maybeShow = ref(false)
const showTask = ref(false)
const task = ref(null)
const todo = ref(5)
const done = ref(0)
const types = ref([
  'CheckMessage',
  'PhotoRotate',
  'Survey2',
  'Invite',
  'AIImageReview',
  'EEELabel',
  'UxPrompt',
])
const bump = ref(1)

const inviteAccepted = computed(() => {
  return me.value?.trustlevel && me.value.trustlevel !== 'Declined'
})

const mod = computed(() => {
  return me.value?.isModerator || me.value?.isAdmin
})

// A question about the site is drawn small: its own heading and no hearts or second heading line, a
// tighter frame and no moderator note, so the whole card fits one phone screen. A moderator sees the
// same card as a member. docs/developers/reference/ux-member-surveys.md.
const isUx = computed(() => task.value?.type === 'UxPrompt')

if (me.value && !miscStore.modtools) {
  // MT
  const now = dayjs()
  const daysago = now.diff(dayjs(me.value.added), 'days')

  // Ask no more than once per hour. Only want to ask if we're logged in, because otherwise a) we don't know if we've
  // already declined and b) we couldn't save a decline.
  const lastAsk = miscStore.get('microvolunteeringlastask')
  const askDue =
    !lastAsk ||
    Date.now() - new Date(lastAsk).getTime() > 60 * 60 * 1000 ||
    debug

  // Microvolunteering used to be gated per-community (only groups with
  // microvolunteeringallowed set could ask). There's one national community now, so this is
  // a hardcoded constant rather than a check against the member's groups.
  const allowed = true

  console.log(
    'Ask due',
    askDue,
    props.force,
    allowed,
    daysago,
    me.value?.trustlevel
  )

  let gateOutcome
  if (props.gate) {
    gateOutcome = 'reply_gate'
    // The reply gate: nothing about opt-in or timing applies. Fetch a graded task.
    todo.value = 1
    fetchTask.value = true
  } else if (!askDue) {
    gateOutcome = 'ask_too_recent'
    // Challenged recently, so return verified. That's true even for if it's forced - we don't want to bombard
    // people.
    emit('verified')
  } else if (props.force) {
    gateOutcome = 'forced_will_fetch'
    // Forced. Get task in mounted().
    fetchTask.value = true
  } else if (daysago > 7 || debug) {
    // They're not a new member. We might want to ask them.
    if (me.value?.trustlevel === 'Declined' && !debug) {
      gateOutcome = 'declined'
      // We're not forced to do this, and they've said they don't want to.
      emit('verified')
    } else if (inviteAccepted.value || debug) {
      gateOutcome = 'accepted_will_fetch'
      // They're up for this. Get a task in onMounted().
      fetchTask.value = true
    } else {
      gateOutcome = 'show_invite'
      // We don't know if they want to. Ask.
      showInvite.value = true
    }
  } else {
    gateOutcome = 'too_new'
  }

  clientLog.info('Microvolunteering gate evaluated', {
    event_type: 'microvolunteering',
    gate_outcome: gateOutcome,
    allowed,
    ask_due: askDue,
    daysago,
    trustlevel: me.value?.trustlevel || null,
    invite_accepted: inviteAccepted.value,
    forced: props.force,
  })
}

async function getTask() {
  // Try to get a task.
  task.value = await microVolunteeringStore.challenge(
    props.gate ? { types: ['CheckMessage'], graded: 1 } : { types: types.value }
  )

  if (task.value) {
    clientLog.info('Microvolunteering challenge received', {
      event_type: 'microvolunteering',
      challenge_type: task.value.type,
      prompt_id: task.value.uxprompt?.id,
      prompt_kind: task.value.uxprompt?.kind,
    })

    miscStore.set({
      key: 'microvolunteeringlastask',
      value: Date.now(),
    })

    if (
      task.value.type === 'CheckMessage' ||
      task.value.type === 'Facebook' ||
      task.value.type === 'PhotoRotate' ||
      task.value.type === 'Survey2' ||
      task.value.type === 'AIImageReview' ||
      task.value.type === 'EEELabel' ||
      task.value.type === 'UxPrompt' ||
      task.value.type === 'Invite'
    ) {
      showTask.value = true
    } else {
      considerNext()
    }

    console.log('Show?', showTask.value)
  } else {
    clientLog.info('Microvolunteering no challenge available', {
      event_type: 'microvolunteering',
      challenge_type: 'none',
    })
    // Nothing to do.
    if (props.gate) {
      // Nothing settled to ask about, so there is nothing to mark. Open.
      showTask.value = false
      emit('verified')
      return
    }
    doneForNow()
  }

  bump.value++
}

async function stopIt() {
  miscStore.set({
    key: 'microvolunteeringinviterejected',
    value: Date.now(),
  })

  await authStore.saveMicrovolunteering('Declined')

  doneForNow()
}

// A member who skipped a question about the site is not asked another one this visit, as well as
// the server not offering the same one again.
function uxSkipped() {
  types.value = types.value.filter((t) => t !== 'UxPrompt')
}

// In gate mode, closing the task without an answer (the close button, Escape or a tap outside)
// counts as not answered.
let gateSettled = false

function taskHidden() {
  if (props.gate && !gateSettled) {
    gateSettled = true
    emit('dismissed')
  }
}

function considerNext(graded) {
  if (props.gate) {
    // A wrong answer, or a post that could not be marked at all, gets another post.
    if (graded !== true) {
      gateAttempts.value++
      gateWrong.value = graded === false
      if (gateAttempts.value >= GATE_MAX_ATTEMPTS) {
        gateSettled = true
        showTask.value = false
        emit('failed')
        return
      }
      getTask()
      return
    }
    // Right: open.
    gateSettled = true
    showTask.value = false
    emit('verified')
    return
  }

  todo.value--
  done.value++

  if (todo.value <= 0) {
    doneForNow()
  } else {
    getTask()
  }
}

async function inviteResponse(response) {
  if (response) {
    miscStore.set({
      key: 'microvolunteeringinviteaccepted',
      value: Date.now(),
    })

    await authStore.saveMicrovolunteering('Basic')

    // The wording in here covers us for marketing consent.
    await authStore.saveAndGet({
      marketingconsent: 1,
    })

    await getTask()
  } else {
    miscStore.set({
      key: 'microvolunteeringinviterejected',
      value: Date.now(),
    })

    await authStore.saveMicrovolunteering('Declined')
  }

  await fetchMe(true)

  showInvite.value = false
}

function doneForNow() {
  showTask.value = false
  emit('verified')

  // Snooze this until tomorrow.
  const tomorrow = new Date()
  tomorrow.setDate(tomorrow.getDate() + 1)
  tomorrow.setHours(0)
  tomorrow.setMinutes(0)

  miscStore.set({
    key: 'microvolunteeringlastask',
    value: tomorrow.getTime(),
  })
}

onMounted(async () => {
  if (fetchTask.value) {
    await getTask()
  }

  maybeShow.value = showInvite.value
})
</script>
<style scoped lang="scss">
@import 'assets/css/_color-vars.scss';

:deep(label) {
  font-weight: bold;
}

:deep(.modal-header) {
  background: $color-success;
  color: $color-white;

  h1 {
    color: $color-white;
    font-size: 1.25rem;
    margin: 0;
  }
}

:deep(.modal-footer) {
  background: $color-gray--lighter;
}

/* Heart icons styling */
.text-faded {
  opacity: 0.3;
}

.text-danger {
  color: $color-red;
}
</style>
<style lang="scss">
/* The reply composer is a full-screen overlay at z-index 9999, above where a modal
   normally sits. The gate opens on top of that composer, so it goes higher still. */
.reply-gate-modal {
  /* Bootstrap sets the modal's own z-index inline from --bs-modal-zindex, so both
     the variable and the property need overriding. */
  --bs-modal-zindex: 10001;
  z-index: 10001 !important;
}
</style>
