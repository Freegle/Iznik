<template>
  <b-card v-if="pair" no-body>
    <b-card-body>
      <b-row>
        <b-col cols="12" md="6">
          <ModMember :membershipid="pair.user1" />
        </b-col>
        <b-col cols="12" md="6">
          <ModMember :membershipid="pair.user2" />
        </b-col>
      </b-row>
      <b-alert variant="info" :model-value="true" class="mt-2 mb-0">
        <v-icon icon="info-circle" /> {{ whyRelated }}
      </b-alert>
      <b-alert
        v-if="pair.offer"
        variant="warning"
        :model-value="true"
        class="mt-2 mb-0"
      >
        We asked them whether they are the same person. {{ saidYes }} says yes,
        but we can't email the other account to check<span
          v-if="pair.offer.maycombine"
          >, so please decide. If you combine them, we keep {{ kept }} and close
          the other</span
        >.
      </b-alert>
      <div class="d-flex flex-wrap justify-content-start pills mt-2">
        <b-button v-if="whichposted === 'Both'" variant="warning" class="me-1">
          Posted: {{ whichposted }}
        </b-button>
        <b-button v-else variant="white" class="me-1">
          Posted: {{ whichposted }}
        </b-button>
        <b-button variant="white" class="me-1">
          Joined a group: {{ whichjoined }}
        </b-button>
        <b-button v-if="activeSameDay" variant="secondary" class="me-1">
          Active same day
        </b-button>
        <b-button v-if="similarNameOrEmail" variant="secondary" class="me-1">
          Similar name/email
        </b-button>
        <b-button v-if="groupsInCommon" variant="secondary" class="me-1">
          Groups in common
        </b-button>
        <b-button v-if="probablySame" variant="primary" class="me-1">
          Probably the same
        </b-button>
      </div>
    </b-card-body>
    <b-card-footer>
      <b-alert
        v-if="heldError || decideError"
        variant="danger"
        :model-value="true"
        class="mb-2"
      >
        {{ heldError || decideError }}
      </b-alert>
      <div v-if="pair.offer" class="mt-2">
        <p v-if="!pair.offer.maycombine" class="mb-2">
          <template v-if="pair.offer.whynot">
            {{ pair.offer.whynot }} You can keep them separate.
          </template>
          <template v-else>
            You can't combine these two yourself, because one of them is yours.
            Ask Support to do it, or keep them separate.
          </template>
        </p>
        <b-button
          v-if="pair.offer.maycombine"
          variant="white"
          :disabled="deciding"
          class="me-1"
          @click="confirming = true"
        >
          Combine them
        </b-button>
        <b-button variant="white" :disabled="deciding" @click="decide(false)">
          Keep them separate
        </b-button>
      </div>
      <div v-else class="mt-2">
        <p v-if="pair.mayask === false" class="mb-2">
          {{ pair.whynot }}
        </p>
        <b-button v-else variant="secondary" @click="ask">
          Ask member what they want
        </b-button>
        <b-button variant="white" @click="ignore"> Ignore </b-button>
      </div>
    </b-card-footer>
    <ConfirmModal
      v-if="confirming"
      title="Combine these two accounts?"
      confirm-label="Combine them"
      @confirm="decide(true)"
      @hidden="confirming = false"
    >
      <p>
        Please be sure that they are the same person. We will keep
        <strong>{{ kept }}</strong> and close the other account.
      </p>
      <p>
        We can't easily undo it, and whoever uses either account will be able to
        use the combined one.
      </p>
    </ConfirmModal>
  </b-card>
</template>
<script setup>
import { ref, computed } from 'vue'
import dayjs from 'dayjs'
import { useMemberStore } from '~/stores/member'
import { useUserStore } from '~/stores/user'
import { getPreferredEmail } from '~/modtools/composables/usePreferredEmail'
import { useHeldNotice } from '~/composables/useHeldNotice'

const LONG_THRESHOLD = 4

const props = defineProps({
  memberid: {
    type: Number,
    required: true,
  },
})

const emit = defineEmits(['processed'])

const memberStore = useMemberStore()
const userStore = useUserStore()

// If the server refuses (a merge this moderator may not make), say why on the card and leave
// the pair where it is, rather than a generic error that only gives the status code.
const { heldError, guardHold } = useHeldNotice()

// The pair {id, user1, user2, reason} from the member store.
const pair = computed(() => memberStore.get(props.memberid))

// Why these two were put in front of the mod. Detectors that can explain themselves save
// their explanation on the row; the original browser-session detector predates that column
// and always means the same thing, so it is worded here rather than backfilled.
const whyRelated = computed(
  () =>
    pair.value?.reason ||
    'Both accounts were signed in from the same browser, which usually means one person with two accounts.'
)

// Full user data from the user store (fetched by ModMember on mount).
const userData1 = computed(() => userStore.list[pair.value?.user1])
const userData2 = computed(() => userStore.list[pair.value?.user2])

// pair.offer is there when one account said yes to combining them and the other can't be emailed.
// saidyes is 0 when the member used an old link, which did not say which account it was.
const saidYes = computed(
  () => userStore.list[pair.value?.offer?.saidyes]?.displayname || 'One of them'
)

// Order by lastaccess (most recent first), matching V1 behaviour.
const user1 = computed(() => {
  if (!userData1.value || !userData2.value) return userData1.value
  const m1 = new Date(userData1.value.lastaccess)
  const m2 = new Date(userData2.value.lastaccess)
  return m1 > m2 ? userData1.value : userData2.value
})

const user2 = computed(() => {
  if (!userData1.value || !userData2.value) return userData2.value
  const m1 = new Date(userData1.value.lastaccess)
  const m2 = new Date(userData2.value.lastaccess)
  return m1 <= m2 ? userData1.value : userData2.value
})

function posted(user) {
  return user?.messagehistory && user.messagehistory.length
}

function isMember(user) {
  return user?.memberships && user.memberships.length
}

function count(l, r) {
  if (l && r) {
    return 'Both'
  } else if (l) {
    return 'First only'
  } else if (r) {
    return 'Second only'
  } else {
    return 'Neither'
  }
}

function getEmail(user) {
  return getPreferredEmail(user)
}

function findLongest(str1, str2) {
  // From https://codereview.stackexchange.com/questions/210940/find-longest-common-string-subsequence
  const s1 = str1 + ''
  const s2 = str2 + ''

  const removeDistinct = (a, b) =>
    a
      .split('')

      .filter((c) => {
        ;(b + '').includes(c)
      })
      .join('')
  const findFirstSeq = (a, b) => {
    let seq = ''
    let i
    let j = 0
    for (i = 0; i < a.length; i++) {
      const c = a[i]
      while (j++ < b.length) {
        if (seq.length + (b.length - j - 2) < max) {
          return ''
        }
        if (c === b[j - 1]) {
          seq += c
          break
        }
      }
    }
    return seq
  }
  const findSubseq = (a, b) => {
    if (b.length <= max || a.length <= max) {
      return maxSeq
    }
    while (a.length && a.length > max) {
      const seq = findFirstSeq(a, b)
      if (seq.length > max) {
        max = seq.length
        a = a.slice(max)
        maxSeq = seq
      } else {
        a = a.slice(1)
      }
    }
    return maxSeq
  }

  let max = 0
  let maxSeq
  if (s1 === s2) {
    return s1.length
  }
  const s1D = removeDistinct(s1, s2)
  const s2D = removeDistinct(s2, s1)
  if (s1D && s2D) {
    if (s1D === s2D) {
      return s1D.length
    }

    findSubseq(s1D, s2D)
    const ret = findSubseq(s2D, s1D)
    return ret ? ret.length : 0
  } else {
    return 0
  }
}

const posted1 = computed(() => posted(user1.value))
const posted2 = computed(() => posted(user2.value))
const whichposted = computed(() => count(posted1.value, posted2.value))

const joined1 = computed(() => isMember(user1.value))
const joined2 = computed(() => isMember(user2.value))
const whichjoined = computed(() => count(joined1.value, joined2.value))

const activeSameDay = computed(() => {
  if (!user1.value?.lastaccess || !user2.value?.lastaccess) return false
  return dayjs(user1.value.lastaccess).isSame(
    dayjs(user2.value.lastaccess),
    'day'
  )
})

const groupsInCommon = computed(() => {
  if (!user1.value?.memberships || !user2.value?.memberships) return false
  const common = user1.value.memberships.filter((group) => {
    const gid = group.id
    let found = false

    user2.value.memberships.forEach((group2) => {
      if (group2.id === gid) {
        found = true
      }
    })

    return found
  })

  return common && common.length
})

const similarNameOrEmail = computed(() => {
  if (!user1.value || !user2.value) return false
  let ret = false
  let e1 = getEmail(user1.value)
  let e2 = getEmail(user2.value)

  if (e1 && e2) {
    e1 = e1.substring(e1, e1.indexOf('@'))
    e2 = e2.substring(e2, e2.indexOf('@'))

    if (e1 && e2 && findLongest(e1, e2) >= LONG_THRESHOLD) {
      ret = true
    }
  }

  const n1 = user1.value.displayname
  const n2 = user2.value.displayname

  if (n1 && n2 && findLongest(n1, n2) >= LONG_THRESHOLD) {
    ret = true
  }

  return ret
})

const probablySame = computed(() => {
  return (
    similarNameOrEmail.value && (groupsInCommon.value || activeSameDay.value)
  )
})

function updateWork() {
  emit('processed')
}

async function ask() {
  await guardHold(async () => {
    await memberStore.askMerge(props.memberid, {
      user1: pair.value.user1,
      user2: pair.value.user2,
    })

    updateWork()
  })
}

// The member chose which account to keep. Both may have the same name, so give the number too.
const kept = computed(() => {
  const id = pair.value?.offer?.keep
  const name = userStore.list[id]?.displayname
  return name ? `${name} (member ${id})` : `member ${id}`
})

const confirming = ref(false)
const deciding = ref(false)
const decideError = ref(null)

async function decide(combine) {
  deciding.value = true
  decideError.value = null

  try {
    await memberStore.decideMerge(props.memberid, pair.value.offer.id, combine)
    updateWork()
  } catch (e) {
    // Somebody else may have answered first, or the accounts can't be combined: say so here.
    const status = e?.response?.status
    const message = e?.response?.data?.message

    if (status >= 400 && status < 500 && message) {
      decideError.value = message
    } else {
      throw e
    }
  } finally {
    deciding.value = false
  }
}

async function ignore() {
  await guardHold(async () => {
    await memberStore.ignoreMerge(props.memberid, {
      user1: pair.value.user1,
      user2: pair.value.user2,
    })

    updateWork()
  })
}
</script>
<style scoped>
.pills .btn {
  border-radius: 20px;
}

.pills .btn:hover {
  color: black !important;
  background-color: white !important;
}
</style>
