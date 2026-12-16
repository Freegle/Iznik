<template>
  <!-- One line: a phone screen has no room for a card listing titles above the
       first post. Each count links to its own list. -->
  <div
    v-if="communityEvents.length || volunteerOpportunities.length"
    class="summary-line"
  >
    <v-icon icon="calendar-alt" class="summary-icon" />
    <NuxtLink
      v-if="communityEvents.length"
      to="/communityevents"
      class="summary-link"
    >
      {{ eventsLabel }}
    </NuxtLink>
    <span
      v-if="communityEvents.length && volunteerOpportunities.length"
      class="summary-sep"
      aria-hidden="true"
    >
      ·
    </span>
    <NuxtLink
      v-if="volunteerOpportunities.length"
      to="/volunteerings"
      class="summary-link"
    >
      {{ volunteeringLabel }}
    </NuxtLink>
  </div>
</template>
<script setup>
import { computed } from 'vue'
import { useCommunityEventStore } from '~/stores/communityevent'
import { useVolunteeringStore } from '~/stores/volunteering'

const communityEventStore = useCommunityEventStore()
const volunteeringStore = useVolunteeringStore()

await Promise.all([
  communityEventStore.fetchList(),
  volunteeringStore.fetchList(),
])

const communityEvents = communityEventStore.forUser
const volunteerOpportunities = volunteeringStore.forUser

const eventsLabel = computed(() =>
  communityEvents.length === 1 ? '1 event' : `${communityEvents.length} events`
)

const volunteeringLabel = computed(() =>
  volunteerOpportunities.length === 1
    ? '1 volunteer role'
    : `${volunteerOpportunities.length} volunteer roles`
)
</script>
<style scoped lang="scss">
.summary-line {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  background: white;
  padding: 0.5rem 0.75rem;
  box-shadow: var(--shadow-sm);
  font-size: 0.9rem;
}

.summary-icon {
  color: var(--color-link);
}

.summary-link {
  color: var(--color-link);
  text-decoration: none;
  white-space: nowrap;

  &:hover,
  &:focus-visible {
    text-decoration: underline;
  }
}

.summary-sep {
  color: var(--color-gray-500);
}
</style>
