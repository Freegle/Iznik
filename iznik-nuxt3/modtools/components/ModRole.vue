<template>
  <b-form-select v-model="therole" :disabled="!mayChange" @change="change">
    <option :value="ROLE_MEMBER">Member</option>
    <option :value="ROLE_MODERATOR">Moderator</option>
    <option :value="ROLE_OWNER">Owner</option>
  </b-form-select>
</template>
<script setup>
import { ref, computed, onMounted } from 'vue'
import { useMemberStore } from '~/stores/member'
import { useMe } from '~/composables/useMe'
import { ROLE_MEMBER, ROLE_MODERATOR, ROLE_OWNER } from '~/constants'

const props = defineProps({
  userid: {
    type: Number,
    required: true,
  },
  groupid: {
    type: Number,
    required: true,
  },
  role: {
    type: String,
    required: true,
  },
})

const memberStore = useMemberStore()
const { supportOrAdmin, myGroup } = useMe()
const therole = ref(null)

// Only an Owner, Support or Admin may change an Owner's role. The server refuses it too.
const mayChange = computed(
  () =>
    props.role !== ROLE_OWNER ||
    supportOrAdmin.value ||
    myGroup(props.groupid)?.role === ROLE_OWNER
)

onMounted(() => {
  therole.value = props.role
})

async function change() {
  const params = {
    userid: props.userid,
    groupid: props.groupid,
    role: therole.value,
  }

  await memberStore.update(params)
}
</script>
<style scoped>
select {
  max-width: 150px;
}
</style>
