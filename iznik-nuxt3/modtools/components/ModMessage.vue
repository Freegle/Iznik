<template>
  <div v-if="message">
    <div ref="top" style="position: relative; top: -66px" />
    <b-card bg-variant="white" no-body>
      <b-card-header class="p-1 p-md-2">
        <div class="d-flex justify-content-between">
          <div class="flex-grow-1" style="min-width: 0">
            <NoticeMessage
              v-if="editing && !message.lat && !message.lng"
              variant="danger"
              class="mb-2 me-2"
            >
              This message needs editing so that we know where it is. Please put
              in a postcode (it doesn't have to be exactly right - do your best
              based on the subject).
              <b-input-group>
                <PostCode
                  class="mt-2"
                  value=""
                  :find="false"
                  @selected="postcodeSelect"
                />
              </b-input-group>
            </NoticeMessage>
            <NoticeMessage
              v-if="
                editing &&
                editmessage &&
                message.groups &&
                message.groups.length > 1
              "
              variant="warning"
              class="w-100 mb-2"
            >
              This edit will apply to the post on all
              {{ message.groups.length }} groups it appears on.
            </NoticeMessage>
            <div v-if="editing && editmessage" class="d-flex flex-wrap">
              <ModGroupSelect
                v-model="editgroup"
                modonly
                class="me-1"
                size="lg"
                :disabled-except-for="memberGroupIds"
                :disabled="fromUser?.tnuserid"
              />
              <div
                v-if="editmessage.item && editmessage.location"
                class="d-flex flex-wrap flex-grow-1"
              >
                <b-form-select
                  v-model="editmessage.type"
                  :options="typeOptions"
                  class="type me-1"
                  size="lg"
                />
                <b-form-input
                  v-model="editmessage.item.name"
                  size="lg"
                  class="me-1 flex-grow-1 item-name-input"
                />
              </div>
              <div v-if="editmessage.item && editmessage.location">
                <b-input-group>
                  <PostCode
                    :value="editmessage.location.name"
                    :find="false"
                    @selected="postcodeSelect"
                  />
                </b-input-group>
              </div>
              <div
                v-else
                class="flex-grow-1 ps-0 ps-md-2 pe-0 pe-md-2 fullsubject"
              >
                <label :for="`${formId}-subject`" class="me-2">Subject:</label>
                <b-form-input
                  :id="`${formId}-subject`"
                  v-model="editmessage.subject"
                  size="lg"
                />
                <label :for="`${formId}-post-type`" class="me-2"
                  >Post type:</label
                >
                <b-form-select
                  :id="`${formId}-post-type`"
                  v-model="editmessage.type"
                  :options="typeOptions"
                  class="type me-1"
                  size="lg"
                />
              </div>
            </div>
            <ModDiff
              v-else-if="editreview && oldSubject && newSubject"
              :old="oldSubject"
              :new="newSubject"
              class="fw-bold"
            />
            <div v-else :class="subjectClass + ' fw-bold'">
              <span
                v-if="message.matchedon && message.matchedon.type === 'Vector'"
                class="highlight"
                >{{ eSubject }}</span
              >
              <Highlighter
                v-else-if="message.matchedon"
                :search-words="[String(message.matchedon.word)]"
                :text-to-highlight="eSubject"
                highlight-class-name="highlight"
                auto-escape
              />
              <span v-else>
                {{ eSubject }}
              </span>
              <span v-if="message.location" class="text-muted small ms-1">{{
                message.location.name
              }}</span>
              <span
                v-if="
                  message.availableinitially && message.availableinitially > 1
                "
                class="small text-info ms-1"
              >
                <b-badge
                  v-if="message.availableinitially === message.availablenow"
                  variant="info"
                >
                  {{ message.availablenow }} available
                </b-badge>
                <b-badge v-else variant="info">
                  {{ message.availableinitially }} available initially,
                  {{ message.availablenow ? message.availablenow : 0 }} now
                </b-badge>
              </span>
            </div>
            <span
              v-if="pending && (editreview || review)"
              class="badge bg-warning text-dark ms-1"
            >
              Pending
            </span>
            <span
              v-if="pending && countdownLabel"
              data-testid="autoapprove-countdown"
              role="timer"
              class="ms-2"
              :class="countdownLabel.cls"
              :title="countdownLabel.title"
            >
              {{ countdownLabel.text }}
            </span>
            <ModAutomodLine
              :message="message"
              :groupid="automodGroupid"
              :pending="automodPending"
            />
            <!-- Approved-by is shown by MessageHistory with resolved name -->
            <div v-if="message.deadline" class="text-danger small">
              Deadline: end {{ dateonly(message.deadline) }}
            </div>
            <div v-if="message.deliverypossible" class="text-info small">
              Delivery possible
            </div>
            <MessageHistory
              :id="message.id"
              :message="message"
              modinfo
              display-message-link
              :only-groupid="currentGroupid"
            />
            <div
              v-if="homegroup && !alreadyOnHomeGroup"
              class="small text-danger"
            >
              Possibly should be on {{ homegroup }}
              <span v-if="!homegroupontn"> but group not on TN </span>
            </div>
            <div v-if="otherGroups.length > 0" class="small text-muted">
              May also be shown to some members in
              <ShowMore
                :items="otherGroups"
                :limit="3"
                inline
                keyfield="groupid"
              >
                <template #item="{ item }">{{
                  groupStore.get(item.groupid)?.namedisplay ||
                  'Group ' + item.groupid
                }}</template>
              </ShowMore>
            </div>
            <NoticeMessage
              v-if="pendingOnSeveral"
              variant="info"
              class="mt-1 mb-2"
              data-test="multi-group-pending"
            >
              Pending on
              <strong>{{ pendingCopies.all.length }} of your communities</strong
              >:
              <ShowMore
                :items="pendingCopies.all"
                :limit="3"
                inline
                keyfield="groupid"
              >
                <template #item="{ item }">{{ copyName(item) }}</template>
              </ShowMore>
              <div
                v-if="pendingCopies.held.length"
                class="mt-1"
                data-test="multi-group-held"
              >
                Held by another volunteer on
                {{ copyNames(pendingCopies.held) }} - that's left for them.
              </div>
              <div
                v-if="pendingCopies.locked.length"
                class="mt-1"
                data-test="multi-group-locked"
              >
                Waiting for its home community on
                {{ copyNames(pendingCopies.locked) }} - that's left until they
                approve it.
              </div>
              <div v-if="severalActionable" class="mt-1">
                <b-form-checkbox
                  v-model="actOnAll"
                  switch
                  data-test="multi-group-act-on-all"
                >
                  <span v-if="actOnAll">
                    Approve, Reject and Delete act on all
                    {{ pendingCopies.actionable.length }}.
                  </span>
                  <span v-else>
                    Approve, Reject and Delete act on
                    <strong>{{ currentGroupName || 'this group' }}</strong>
                    only.
                  </span>
                </b-form-checkbox>
              </div>
            </NoticeMessage>
            <NoticeMessage
              v-if="
                (onMultipleOfMyGroups && !actingOnSeveral) ||
                isRippledInToContextGroup
              "
              variant="info"
              class="mt-1 mb-2"
              data-test="multi-group-mod-warning"
            >
              <span v-if="onMultipleOfMyGroups && !actingOnSeveral">
                This post is on several of your communities. You're moderating
                for <strong>{{ currentGroupName || 'this group' }}</strong> -
                approving or rejecting here affects
                <strong>{{ currentGroupName || 'this group' }}</strong> only.
              </span>
              <span v-if="isRippledInToContextGroup">
                <span
                  v-if="pending"
                  data-test="ripple-out-of-area-reject-warning"
                >
                  This post has rippled in from a neighbouring community -
                  that's expected, so
                  <strong class="text-danger"
                    >please don't reject it just for being "out of area"</strong
                  >
                  (only reject for the usual reasons: spam, breaks the rules,
                  wrong sort of thing).
                </span>
                <span v-else>
                  This post was
                  <strong>rippled in</strong> from a neighbouring community and
                  automatically approved onto
                  <strong>{{ currentGroupName || 'this group' }}</strong> to
                  keep moderation load low. You don't need to do anything; you
                  can still reject it for the usual reasons (spam, breaks the
                  rules), just not for being "out of area".
                </span>
                <span
                  v-if="canMessagePoster"
                  class="d-block mt-1"
                  data-test="ripple-poster-is-member-note"
                >
                  The poster has since become one of your members, so you can
                  write to them about this post.
                  <template v-if="pending">
                    Reject sends them your usual message;
                  </template>
                  Delete takes it off here without telling them.
                </span>
                <span
                  v-if="rippleProximity"
                  class="d-block mt-1"
                  data-test="ripple-proximity-note"
                >
                  This post is quicker to get to for Freeglers in
                  {{ rippleProximity.p }} than {{ rippleProximity.p }} is to
                  {{ rippleProximity.q }}.
                </span>
                <a href="#" @click.prevent="ripplingExplanationModal?.show()">
                  Learn more
                </a>
              </span>
            </NoticeMessage>
            <!-- The post's home community sent it back to pending. This copy
                 rippled in and cannot be approved until they approve theirs; the
                 server refuses it too (locked_by_home is the effective lock). -->
            <NoticeMessage
              v-if="lockedByHome"
              variant="warning"
              class="mt-1 mb-2"
              data-test="locked-by-home-notice"
            >
              The home community is reviewing this post, so it can't be approved
              here until they approve it. Nothing for you to do for now.
            </NoticeMessage>
            <ModMessageTnNotice
              :mod-messaging-allowed="modMessagingAllowed"
              :live="contextCopyIsLive"
              :editreview="editreview"
              :group-name="currentGroupName"
            />
            <ModMessageDuplicate
              v-for="(duplicate, index) in duplicates"
              :key="'duplicate-' + duplicate.id + '-' + index"
              :messageid="duplicate.id"
            />
            <ModMessageCrosspost
              v-for="crosspost in crossposts"
              :key="'crosspost-' + crosspost.id"
              :messageid="crosspost.id"
            />
            <div v-if="expanded">
              <ModMessageRelated
                v-for="related in message.related"
                :key="'related-' + related.id"
                :messageid="related.id"
              />
            </div>
          </div>
          <div class="d-flex flex-shrink-0">
            <div
              v-if="summary && message && fromUser"
              class="text-info fw-bold me-2 text-truncate d-inline-block"
              style="max-width: 8rem"
            >
              {{ fromUser.displayname }}
              <span v-if="fromUser.deleted" class="badge bg-danger ms-1">
                Account deleted
              </span>
            </div>
            <span
              v-else-if="fromUser && fromUser.deleted"
              class="badge bg-danger me-2 align-self-center"
            >
              Account deleted
            </span>
            <div v-if="expanded" class="d-flex">
              <div class="d-flex flex-column align-content-end">
                <b-button
                  v-if="!editing && modMessagingAllowed"
                  variant="white"
                  @click="startEdit"
                >
                  <v-icon icon="pen" /><span class="d-none d-sm-inline">
                    Edit</span
                  >
                </b-button>
                <b-button
                  v-if="message.source === 'Email'"
                  variant="white"
                  class="mt-2"
                  @click="showEmailSourceModal = true"
                >
                  <v-icon icon="book-open" /><span class="d-none d-sm-inline">
                    View Email Source</span
                  >
                </b-button>
                <SpinButton
                  v-if="contextGroup?.collection === 'Approved'"
                  class="mt-2"
                  variant="white"
                  icon-name="reply"
                  confirm
                  @handle="backToPending"
                  ><span class="d-none d-sm-inline"
                    >Back to Pending</span
                  ></SpinButton
                >
              </div>
              <div class="ms-2">
                <b-button
                  v-if="summary"
                  variant="white"
                  @click="expanded = !expanded"
                >
                  <v-icon icon="caret-up" />
                </b-button>
              </div>
            </div>
            <div v-else>
              <b-button variant="white" @click="expanded = !expanded">
                <v-icon icon="caret-down" />
              </b-button>
            </div>
          </div>
        </div>
      </b-card-header>
      <b-card-body v-if="expanded" class="p-1 p-md-2">
        <b-row>
          <b-col cols="12" lg="5">
            <NoticeMessage
              v-if="message.type === 'Other'"
              variant="danger"
              class="mb-2"
            >
              This message needs editing so that we know what kind of post it
              is.
            </NoticeMessage>
            <div v-if="expanded">
              <NoticeMessage
                v-if="message.outcomes && message.outcomes.length"
                variant="info"
                class="mb-2"
              >
                {{ message.outcomes[0].outcome.toUpperCase() }}
                at
                {{ datetimeshort(message.outcomes[0].timestamp) }}
              </NoticeMessage>
              <div v-if="contextGroup?.heldby">
                <NoticeMessage variant="warning" class="mb-2">
                  <p v-if="me.id === heldbyId">
                    You held this. Other people will see a warning to check with
                    you before releasing it. If you release it, it will stay in
                    Pending.
                  </p>
                  <p v-else>
                    Held by <strong>{{ heldbyName }}</strong
                    >. Please check with them before releasing it.
                  </p>
                  <ModMessageButton
                    :messageid="message.id"
                    :groupid="currentGroupid"
                    variant="warning"
                    icon="play"
                    release
                    label="Release"
                  />
                </NoticeMessage>
              </div>
            </div>
            <div v-if="!fromUser && fromUserId" class="mb-2">
              <Spinner :size="20" />
            </div>
            <div v-if="fromUser">
              <NoticeMessage
                v-if="fromUser.deleted"
                variant="danger"
                class="mb-2"
              >
                This user has deleted their account. You may wish to handle this
                message accordingly as they will not be able to respond.
              </NoticeMessage>
              <ModComments
                :userid="fromUserId"
                @update-comments="updateComments"
              />
              <ModSpammer v-if="fromUser.spammer" :userid="fromUserId" />
              <NoticeMessage
                v-if="fromUser.activedistance > 50"
                variant="warning"
                class="mb-2"
              >
                This freegler recently active on groups
                {{ fromUser.activedistance }} miles apart.
              </NoticeMessage>
            </div>
            <NoticeMessage
              v-if="noLocation && !editing"
              variant="danger"
              class="mb-2"
            >
              We couldn't work out where this post is (often an emailed post
              whose subject has no recognised place name). Please click
              <strong>Edit</strong> and add a postcode (it doesn't have to be
              exactly right - do your best) so members can find it.
            </NoticeMessage>
            <NoticeMessage v-if="outsideUK" variant="warning" class="mb-2">
              This message may be from outside the UK ({{ position.lat }},
              {{ position.lng }}), which means it might be a scam. Please check
              carefully.
            </NoticeMessage>
            <!-- Plan 10.6/10.12: posts held by the lockdown switch are labelled in the
                 queue so a mod can tell them apart from a post held for the group's own
                 reasons. Confirmed live via GET /message/:id -> message.lockdownheld. -->
            <NoticeMessage
              v-if="message.lockdownheld"
              variant="warning"
              class="mb-2"
            >
              Held by lockdown during a security incident. Approve if genuine.
            </NoticeMessage>
            <NoticeMessage
              v-if="message.spamreason"
              variant="warning"
              class="mb-2"
            >
              {{ message.spamreason }}
            </NoticeMessage>
            <!-- When a post is back in Pending because a moderator moved it there (e.g. a
                 "Back to Pending" on any community pulls every copy back for per-group
                 review), the reason is stored on THIS group's copy (contextGroup.spamreason),
                 not the message-level spamreason. Surface it so a mod who approved the post
                 understands why it has reappeared and isn't left clicking Approve with no
                 explanation. -->
            <NoticeMessage
              v-if="
                contextGroup &&
                contextGroup.collection === 'Pending' &&
                contextGroup.spamreason &&
                contextGroup.spamreason !== message.spamreason
              "
              variant="info"
              class="mb-2"
            >
              {{ contextGroup.spamreason }}
            </NoticeMessage>
            <NoticeMessage
              v-if="
                pending &&
                membership &&
                membership.ourpostingstatus === 'MODERATED'
              "
              variant="info"
              class="mb-2"
            >
              This member is <strong>Moderated</strong> — their posts need
              approval before going live.
            </NoticeMessage>
            <div
              v-if="
                message.microvolunteering && message.microvolunteering.length
              "
            >
              <ModMessageMicroVolunteering
                v-for="m in message.microvolunteering"
                :key="'microvolunteering-' + m.id"
                :messageid="message.id"
                :microvolunteeringid="m.id"
                class="mb-1"
              />
              <b-button
                v-if="pending"
                v-b-tooltip.html
                variant="white"
                size="sm"
                title="<p>We ask members to review messages as part of microvolunteering.  When members have proven that they are reliable at microvolunteering, they may be shown Pending messages, so you may see their views here.  This can also show for Pending messages for reposts. <p>You can control whether specific members can do microvolunteering - click on their user id.</p>"
              >
                <v-icon icon="info-circle" /> What's this?
              </b-button>
              <b-button
                v-else
                v-b-tooltip.html
                variant="white"
                size="sm"
                title="<p>We ask members to review messages as part of microvolunteering.  Messages will be sent for review if a couple of members think they shouldn't be on Freegle.</p><p>Consider whether you (or the original poster) can edit the message to improve it.</p><p>You can control whether specific members can do microvolunteering - click on their user id.</p>"
              >
                <v-icon icon="info-circle" /> What's this?
              </b-button>
              <p class="text-muted small" />
            </div>
            <ModMessageWorry
              v-if="
                message.worry?.length ||
                message.groups?.some(
                  (g) => g.contentcheck_reasons && g.contentcheck_reasons.length
                )
              "
              :messageid="message.id"
              :groupid="currentGroupid"
              :covered="explainedElsewhere"
            />
            <div v-if="expanded">
              <!-- eslint-disable-next-line -->
              <b-form-textarea
                v-if="editing"
                v-model="editmessage.textbody"
                rows="8"
                class="mb-3"
              />
              <div v-else-if="editreview">
                <template v-if="oldBody || newBody">
                  <h4>Differences:</h4>
                  <ModDiff
                    class="mb-3 rounded border border-warning p-2 preline forcebreak fw-bold"
                    :old="oldBody"
                    :new="newBody"
                  />
                  <h4>New version:</h4>
                  <div
                    class="mb-3 rounded border border-success p-2 preline forcebreak fw-bold"
                  >
                    {{ newBody }}
                  </div>
                </template>
                <p v-else class="text-muted">
                  Subject changed (see above). No body text changes.
                </p>
              </div>
              <div
                v-else-if="!eBody"
                class="mb-3 rounded border p-2 preline forcebreak fw-bold"
              >
                <em>This message is blank.</em>
              </div>
              <div
                v-else
                class="mb-3 rounded border p-2 preline forcebreak fw-bold"
              >
                <span
                  v-if="
                    message.matchedon && message.matchedon.type === 'Vector'
                  "
                  class="highlight"
                  >{{ eBody }}</span
                >
                <Highlighter
                  v-else-if="message.matchedon"
                  :search-words="[String(message.matchedon.word)]"
                  :text-to-highlight="eBody"
                  highlight-class-name="highlight"
                  auto-escape
                />
                <span v-else>
                  {{ eBody }}
                </span>
              </div>
              <NoticeMessage v-if="isBulk" variant="info" class="mb-2">
                <strong v-if="isSplit" data-testid="autosplit-banner">
                  <v-icon icon="list" /> Split automatically into
                  {{ message.bulkcount }} items.
                </strong>
                <strong v-else>
                  <v-icon icon="boxes-stacked" /> Bulk clearance —
                  {{ message.bulkcount }} item{{
                    message.bulkcount === 1 ? '' : 's'
                  }}.
                </strong>
                <template v-if="isSplit">
                  The member posted these as one post and Freegle listed them
                  separately, so people can say which they want. The member can
                  undo it.
                </template>
                <template v-else>
                  This is a single post on the group, but when a member opens it
                  they can see each item and turn on the ones they'd like (and
                  how many).
                </template>
                <b-button
                  variant="link"
                  class="p-0 ms-1 align-baseline"
                  data-testid="bulk-preview-btn"
                  @click="showBulkPreview = true"
                >
                  See how members see it
                </b-button>
              </NoticeMessage>
              <div v-if="attachments?.length" class="w-100 d-flex flex-wrap">
                <div
                  v-for="attachment in attachments"
                  :key="'attachment-' + attachment.id"
                  :class="{
                    'd-inline': true,
                    'pe-1': true,
                    addedImage: imageAdded(attachment.id),
                    removeImage: imageRemoved(attachment.id),
                  }"
                >
                  <div class="addedMessage ps-2 fw-bold text-success">
                    Added
                  </div>
                  <div class="removedMessage ps-2 fw-bold text-warning">
                    Removed
                  </div>
                  <ModPhoto
                    :messageid="messageid"
                    :attachmentid="attachment.id"
                  />
                </div>
              </div>
              <MessageReplyInfo
                v-if="!pending || (message.replies && message.replies.length)"
                :message="message"
                class="d-inline"
              />
            </div>
          </b-col>
          <b-col cols="12" lg="3">
            <MessageMap
              v-if="group && position"
              :centerat="{ lat: group.lat, lng: group.lng }"
              :position="{ lat: position.lat, lng: position.lng }"
              locked
              :boundary="group.poly || group.polyofficial"
              :height="150"
            />
            <b-button
              v-if="canShowReach"
              variant="white"
              size="sm"
              class="mt-2 w-100"
              @click="reachMapModal?.show()"
            >
              <v-icon icon="map-marker-alt" /> View rippling reach
            </b-button>
          </b-col>
          <b-col cols="12" lg="3">
            <div
              class="rounded border border-info p-2 d-flex justify-content-between flex-wrap"
            >
              <ModMessageUserInfo
                v-if="fromUser && message.groups && message.groups.length"
                :message="message"
                :userid="fromUserId"
                modinfo
                :groupid="currentGroupid"
              />
              <div v-else-if="fromUserId && !fromUser">
                <Spinner :size="20" />
              </div>
              <div v-else>
                <NoticeMessage
                  v-if="
                    message.myrole === 'Non-member' ||
                    message.myrole === ROLE_MEMBER
                  "
                  variant="danger"
                  class="mb-2"
                >
                  Sender only available to mods.
                </NoticeMessage>
                <NoticeMessage v-else variant="danger" class="mb-2">
                  Can't identify sender. Could have been purged but perhaps a
                  bug.
                </NoticeMessage>
              </div>
            </div>
            <div class="d-flex justify-content-between flex-wrap">
              <b-button
                v-if="fromUser && !fromUser.ljuserid && !fromUser.tnuserid"
                variant="link"
                @click="toggleMail"
              >
                <span v-if="showMailSettings">
                  <v-icon icon="cog" />
                  <span class="d-inline d-sm-none"> Hide </span>
                  <span class="d-none d-sm-inline"> Hide mail settings </span>
                </span>
                <span v-else>
                  <v-icon icon="cog" />
                  <span class="d-inline d-sm-none"> Settings </span>
                  <span class="d-none d-sm-inline"> Show mail settings </span>
                </span>
              </b-button>
              <b-button
                v-if="fromUser && fromUser.emails && fromUser.emails.length"
                variant="link"
                @click="showEmails = !showEmails"
              >
                <span v-if="showEmails">
                  <span class="d-inline d-sm-none"> Hide </span>
                  <span class="d-none d-sm-inline">
                    Hide
                    {{ pluralise('email', fromUser.emails.length, true) }}
                  </span>
                </span>
                <span v-else>
                  <span class="d-inline d-sm-none">
                    <v-icon icon="envelope" />
                    {{ pluralise('email', fromUser.emails.length, true) }}
                  </span>
                  <span class="d-none d-sm-inline">
                    Show
                    {{ pluralise('email', fromUser.emails.length, true) }}
                  </span>
                </span>
              </b-button>
              <b-button variant="link" @click="showActions = !showActions">
                <v-icon icon="hammer" />
                <span v-if="showActions">
                  <span class="d-inline d-sm-none"> Hide </span>
                  <span class="d-none d-sm-inline"> Hide actions </span>
                </span>
                <span v-else>
                  <span class="d-inline d-sm-none"> Actions </span>
                  <span class="d-none d-sm-inline"> Show actions </span>
                </span>
              </b-button>
            </div>
            <SettingsGroup
              v-if="
                showMailSettings &&
                membership &&
                message.groups &&
                message.groups.length
              "
              :emailfrequency="membership.emailfrequency"
              :membership-m-t="membership"
              class="border border-info mt-2 p-1"
              :userid="fromUserId"
              @update:emailfrequency="settingsChange('emailfrequency', $event)"
              @update:eventsallowed="settingsChange('eventsallowed', $event)"
              @update:volunteeringallowed="
                settingsChange('volunteeringallowed', $event)
              "
            />
            <div v-if="showEmails && fromUser">
              <div v-for="email in fromUser.emails" :key="email.id">
                {{ email.email }} <v-icon v-if="email.preferred" icon="star" />
              </div>
            </div>
            <ModMemberActions
              v-if="showActions && message.groups && message.groups.length"
              :userid="fromUserId"
              :groupid="currentGroupid"
              @commentadded="updateComments"
            />
          </b-col>
        </b-row>
        <div
          v-if="review && message.groups && message.groups.length"
          class="mt-1"
        >
          <b-alert
            v-if="contextGroup?.collection === 'Pending'"
            variant="info"
            :model-value="true"
          >
            <v-icon icon="info-circle" /> Post now in <em>Pending</em>.
          </b-alert>
          <b-alert
            v-if="contextGroup?.collection === 'Approved'"
            variant="info"
            :model-value="true"
          >
            <v-icon icon="info-circle" /> Post now in <em>Approved</em>.
          </b-alert>
        </div>
        <b-row v-if="uploading" class="bg-white">
          <b-col class="p-0">
            <OurUploader v-model="attachments" type="Message" multiple />
          </b-col>
        </b-row>
      </b-card-body>
      <b-card-footer v-if="!noactions && expanded">
        <div v-if="contextGroup?.heldby && heldbyId !== myid">
          This message is held by someone else. The buttons are hidden so you
          don't click them by accident. Please check with them before releasing
          the message.
        </div>
        <div
          v-if="
            pending && (!contextGroup?.heldby || heldbyId === myid) && !editing
          "
          class="text-end mb-1"
        >
          <b-button variant="danger" @click="spamReport">
            <v-icon icon="ban" /> Report Spammer
          </b-button>
        </div>
        <ModMessageButtons
          v-if="(!contextGroup?.heldby || heldbyId === myid) && !editing"
          :messageid="message.id"
          :groupid="currentGroupid"
          :groupids="scopeGroupids"
          :modconfigid="configid"
          :editreview="editreview"
          :cantpost="membership && membership.ourpostingstatus === 'PROHIBITED'"
          :is-home-group="isHomeGroup"
          :can-message-poster="canMessagePoster"
          :mod-messaging-allowed="modMessagingAllowed"
          :oversight="oversight"
          :check-groupid="contextGroupid ? parseInt(contextGroupid) : 0"
        />
        <b-button
          v-if="editing"
          variant="secondary"
          class="me-auto"
          @click="photoAdd"
        >
          <v-icon icon="camera" />&nbsp;Add photo
        </b-button>
        <b-button v-if="editing" variant="white" @click="cancelEdit">
          <v-icon icon="times" /> Cancel
        </b-button>
        <b-button v-if="editing" variant="primary" @click="save">
          <v-icon v-if="saving" icon="sync" class="text-success fa-spin" />
          <v-icon v-else-if="saved" icon="check" class="text-success" />
          <v-icon v-else icon="save" />
          Save
        </b-button>
      </b-card-footer>
    </b-card>
    <ModMessageEmailModal
      v-if="showEmailSourceModal && message.source === 'Email'"
      :id="message.id"
      @hidden="showEmailSourceModal = false"
    />
    <ModSpammerReport
      v-if="showSpamModal"
      ref="spamConfirm"
      :userid="fromUserId"
      :safelist="false"
    />
    <RipplingExplanationModal ref="ripplingExplanationModal" />
    <ModMessageReachMap
      v-if="message && message.id"
      ref="reachMapModal"
      :messageid="message.id"
      :lat="position?.lat"
      :lng="position?.lng"
      :arrival="reachArrival"
    />
    <ModBulkPreviewModal
      v-if="showBulkPreview"
      :messageid="message.id"
      @hidden="showBulkPreview = false"
    />
    <div ref="bottom" />
  </div>
</template>

<script setup>
import {
  ref,
  reactive,
  computed,
  watch,
  onMounted,
  onBeforeUnmount,
  unref,
  useId,
} from 'vue'
import Highlighter from 'vue-highlight-words'
import ShowMore from '~/components/ShowMore.vue'

import { useAuthStore } from '~/stores/auth'
import { useGroupStore } from '~/stores/group'
import { useLocationStore } from '~/stores/location'
import { useMessageStore } from '~/stores/message'
import { useUserStore } from '~/stores/user'

import { setupKeywords } from '~/composables/useKeywords'
import { useMemberStore } from '~/stores/member'
import { useModConfigStore } from '~/stores/modconfig'
import { useMiscStore } from '~/stores/misc'
import { ROLE_MEMBER, SUBJECT_REGEX } from '~/constants'
import { useMe } from '~/composables/useMe'
import { useModMe } from '~/composables/useModMe'
import {
  useAutoapproveTrial,
  useAutomod,
} from '~/modtools/composables/useAutoapproveTrial'
import { buildKeywordRegex } from '~/composables/useKeywordRegex'

import { useModGroupStore } from '@/stores/modgroup'

import { twem } from '~/composables/useTwem'
import { hasItemList, isAutoSplit } from '~/composables/useAutoSplit'
import {
  isRippledInToContextGroup as isRippledIn,
  isHomeGroupRow,
  canMessagePosterRow,
  earliestArrivalGroupId,
  homeGroupId,
} from '~/composables/rippleStatus'
import {
  splitPendingCopies,
  actionGroupids,
} from '~/modtools/composables/multiGroupModeration'

// Unique per instance so label/for pairs never clash when the component renders twice.
const formId = useId()

const props = defineProps({
  messageid: {
    type: Number,
    required: true,
  },
  editreview: {
    type: Boolean,
    required: false,
    default: false,
  },
  noactions: {
    type: Boolean,
    required: false,
    default: false,
  },
  summary: {
    type: Boolean,
    required: false,
    default: false,
  },
  review: {
    type: Boolean,
    required: false,
    default: false,
  },
  search: {
    type: String,
    required: false,
    default: null,
  },
  next: {
    type: Number,
    required: false,
    default: null,
  },
  nextAfterRemoved: {
    type: Number,
    required: false,
    default: null,
  },
  contextGroupid: {
    type: Number,
    required: false,
    default: null,
  },
  /* The messages_groups.collection this listing is browsing (Approved, Pending, ...).
     Used only to pick which group copy currentGroupid falls back to when there is no
     explicit contextGroupid - see currentGroupid below. */
  collection: {
    type: String,
    required: false,
    default: null,
  },
  // Passed down from the Check oversight page to unlock the per-message Reject button
  // in ModMessageButtons. Not set on any other page.
  oversight: {
    type: Boolean,
    required: false,
    default: false,
  },
})

const emit = defineEmits(['destroy'])

const authStore = useAuthStore()
const groupStore = useGroupStore()
const locationStore = useLocationStore()
const memberStore = useMemberStore()
const messageStore = useMessageStore()
const miscStore = useMiscStore()
const modconfigStore = useModConfigStore()
const modGroupStore = useModGroupStore()
const userStore = useUserStore()

const message = computed(() => messageStore.byId(props.messageid))

// --- Auto-approve countdown (A5) ---
// `now` ticks every second (see onMounted) so the countdown label recomputes live.
const now = ref(Date.now())
let countdownInterval = null

watch(
  () => props.messageid,
  async (id) => {
    if (id && !messageStore.byId(id)) {
      await messageStore.fetch(id)
    }
  },
  { immediate: true }
)

// V2 API returns fromuser as a numeric ID. Resolve from user store reactively.
const fromUserId = computed(() => {
  if (!message.value) return null
  const fu = message.value.fromuser
  if (!fu) return null
  return typeof fu === 'number' ? fu : fu.id
})

// Trigger a fetch if the user isn't in the store yet.
watch(
  fromUserId,
  (uid) => {
    if (uid && !userStore.byId(uid)) {
      userStore.fetch(uid)
    }
  },
  { immediate: true }
)

const fromUser = computed(() => {
  if (!fromUserId.value) return null
  return userStore.byId(fromUserId.value) || null
})
const { typeOptions } = setupKeywords()
const { me, myid } = useMe()
const { myModGroups, myModGroup, amAModOn } = useModMe()
const { isTrialGroup } = useAutoapproveTrial()
const { isAutomodGroup } = useAutomod()

const top = ref(null)
const bottom = ref(null)
const spamConfirm = ref(null)
const ripplingExplanationModal = ref(null)
const reachMapModal = ref(null)

const saving = ref(false)
const saved = ref(false)
const showEmailSourceModal = ref(false)
const showSpamModal = ref(false)
const showBulkPreview = ref(false)

// A bulk "clearance" offer carries a structured catalogue of items, and so does an
// ordinary post the server split into items (isSplit).
const isBulk = computed(() => hasItemList(message.value))
const isSplit = computed(() => isAutoSplit(message.value))
const showMailSettings = ref(false)
const showActions = ref(false)
const showEmails = ref(false)
const editing = ref(false)
const expanded = ref(false)
const editgroup = ref(null)
const uploading = ref(false)
const attachments = ref([])
const homegroup = ref(null)
const homegroupontn = ref(false)
const homegroupids = ref([])
const historyGroups = reactive({})
const editmessage = ref(false)

// The group this copy is being administered on. In a specific group's queue that's the
// explicit context group; in the all-communities view we pick the group I moderate that
// most needs attention - a Pending one first, then the most-recent arrival - so a Reject
// here is unambiguous and the rippled-in notice has a group to anchor to.
const currentGroupid = computed(() => {
  if (props.contextGroupid) return parseInt(props.contextGroupid)
  const mine = moderatedGroupsOnPost.value
  if (mine.length) {
    // An edit under review belongs to the post's ORIGIN group, not to a copy that
    // rippled in later. Anchor to the origin-most group I moderate (earliest arrival)
    // so the "moderating for X" banner and the Approve/Reject target the origin group
    // - otherwise a post that originated on a group I'm active on but rippled into a
    // group I only back up gets shown as "moderating for <backup group>" (Discourse 9518).
    if (props.editreview) {
      const originPick = earliestArrivalGroupId(mine)
      if (originPick != null) return originPick
    }
    // A card pulled back from Check is about the copy that is waiting for me now, the one I
    // hold when there are several. Another copy can stay live - one a neighbouring
    // community's moderator approved by hand, or one I had checked - and the Check listing
    // and the oversight pick below would take the card back to it, hiding the copy I just
    // pulled back and the buttons that act on it.
    if (messageStore.pulledBack?.[message.value?.id]) {
      const waiting = mine.filter((g) =>
        ['Pending', 'PendingOther', 'Spam'].includes(g.collection)
      )
      if (waiting.length) {
        const mineHeld = waiting.filter(
          (g) => (g.heldby?.id ?? g.heldby) === unref(myid)
        )
        const pool = mineHeld.length ? mineHeld : waiting
        const home = homeGroupId(pool)
        return home != null ? home : parseInt(pool[0].groupid)
      }
    }
    // A Check card is about the copy that published itself: Approved with no approvedby,
    // posted directly here, on a community in the trial - the same conditions as the
    // Check list. Anchoring to the generic home pick could land on a TrashNothing
    // cross-post's other direct copy, one a neighbouring community's moderator approved by
    // hand, and then Reject here would pull that copy back.
    if (props.oversight) {
      const checkRows = mine.filter(
        (g) =>
          g.collection === 'Approved' &&
          !g.approvedby &&
          !parseInt(g.rippled_in) &&
          isTrialGroup(parseInt(g.groupid))
      )
      if (checkRows.length) {
        const home = homeGroupId(checkRows)
        return home != null ? home : parseInt(checkRows[0].groupid)
      }
    }
    const pending = mine.filter((g) =>
      ['Pending', 'PendingOther', 'Spam'].includes(g.collection)
    )
    // The Approved Messages list (and any other single-collection listing) can still
    // show a post that is Pending on a DIFFERENT group I also moderate - a mod covering
    // several communities sees every post that is Approved on any one of them. Without
    // this, the pending-first fallback below anchored to that other, still-pending copy
    // even while browsing Approved Messages, so the notice above read the pending copy's
    // live setting-based hold (e.g. "this group moderates all posts") on a post that had
    // already gone out on the group actually being viewed (Discourse #10024).
    const matchingListedCollection = props.collection
      ? mine.filter((g) =>
          (props.collection === 'Pending'
            ? ['Pending', 'PendingOther', 'Spam']
            : [props.collection]
          ).includes(g.collection)
        )
      : []
    const pool = matchingListedCollection.length
      ? matchingListedCollection
      : pending.length
        ? pending
        : mine
    // Anchor to the group the post ORIGINATED on (home), not a copy that rippled in
    // later. A mod active on both the origin and a group the post rippled into should
    // act on / reply from the origin, so a Blank reply appends to the member's existing
    // chat with the origin group's volunteers rather than starting a fresh one from the
    // rippled-in group (Discourse 9808/565). rippled_in is authoritative here; arrival is
    // not, because the approve path stamps arrival=NOW() on whichever copy was approved -
    // which is exactly the just-approved rippled-in copy we must NOT pick.
    const home = homeGroupId(pool)
    if (home != null) return home
    return parseInt(pool[0].groupid)
  }
  // I moderate none of this post's groups (the Support page, or a post shown outside my
  // queues). Anchor to the origin group, not to whichever row the API returned first.
  const home = homeGroupId(message.value?.groups)
  if (home != null) return home
  // Last resort, when the post carries no origin marker at all: the first row. This is the
  // only place that reads groups[0]; every other lookup goes through currentGroupid.
  const first = message.value?.groups?.[0]?.groupid
  return first ? parseInt(first) : null
})

// One predicate for "this row belongs to the group being administered", so the lookups
// below cannot drift in how they compare ids. Rows arrive as numbers from the Go API
// today; a stringified id from any other source must match just the same.
const isCurrentGroup = (id) => parseInt(id) === currentGroupid.value

// Get the group info for the group being administered (multi-group support).
const contextGroup = computed(() => {
  if (!message.value?.groups?.length) return null
  const gid = currentGroupid.value
  return (
    message.value.groups.find((g) => parseInt(g.groupid) === gid) ||
    message.value.groups[0]
  )
})

// Hold reasons this component already explains with its own notices above, which
// use live state - the location we resolved now, the member's current posting
// status - rather than whatever the content check stored when it ran. Passing
// them to ModMessageWorry stops the same cause being stated twice, once here and
// once from the stored reason (Discourse #9989).
const explainedElsewhere = computed(() => {
  // Location is always better answered live than from the stored reason: either
  // we still can't place the post, and the notice above says so in more helpful
  // words, or a moderator has since added a postcode and the stored reason is
  // stale - it would claim we don't know where a post with a visible postcode is.
  const covered = ['NoLocation']

  // Only claim this one when the notice above is actually rendering. The member's
  // memberships may simply not have loaded, and a post held purely by a setting
  // with nothing saying so is what Discourse #9987 was about.
  if (pending.value && membership.value?.ourpostingstatus === 'MODERATED') {
    covered.push('MemberModerated')
  }

  return covered
})

// The origin group: the earliest arrival across the post's groups (shown as "First
// posted on ..."). Excluded from the "may also be shown" list so it isn't listed twice.
const originGroupid = computed(() => {
  const groups = message.value?.groups || []
  let earliest = null
  for (const g of groups) {
    if (!g.arrival) continue
    if (!earliest || new Date(g.arrival) < new Date(earliest.arrival))
      earliest = g
  }
  return earliest ? parseInt(earliest.groupid) : null
})

// Other groups this message is on (for the "may also be shown to some members in"
// indicator): everything except the group being administered (context) and the
// origin/first-posted group.
const otherGroups = computed(() => {
  if (!message.value?.groups) return []
  const gid = currentGroupid.value
  const origin = originGroupid.value
  return message.value.groups.filter((g) => {
    const id = parseInt(g.groupid)
    return id !== gid && id !== origin
  })
})

// Suppress the "Possibly should be on <homegroup>" hint when the post is ALREADY on that
// group - e.g. it's the origin/first-posted group, or the post has rippled onto it. A post
// on its home group but viewed under a different group's context (common once a post
// ripples onto several groups) would otherwise be told it "should be on" a group it's
// already a member of.
const alreadyOnHomeGroup = computed(() => {
  const homeId = homegroupids.value?.[0]
  if (!homeId) return false
  return (message.value?.groups || []).some(
    (g) => parseInt(g.groupid) === homeId
  )
})

// The groups this post is on that the current user actually moderates. When there's more
// than one, a Reject/Approve here is ambiguous unless we say which group it applies to.
// Edit review is not: an accepted or rejected edit changes the post itself, on every group.
const moderatedGroupsOnPost = computed(() =>
  (message.value?.groups || []).filter((g) => amAModOn(parseInt(g.groupid)))
)
const onMultipleOfMyGroups = computed(
  () => !props.editreview && moderatedGroupsOnPost.value.length > 1
)
// The name of the group this copy is being administered on (the context group).
const currentGroupName = computed(() => {
  const gid = contextGroup.value?.groupid
  return gid ? groupStore.get(parseInt(gid))?.namedisplay : null
})

// The post's copies still waiting for a moderator on communities I run, split into the
// ones Approve, Reject and Delete can take and the ones they leave alone (held by another
// volunteer, or locked by the home community). See multiGroupModeration.js.
const pendingCopies = computed(() => {
  if (props.editreview) {
    return { all: [], actionable: [], held: [], locked: [] }
  }
  return splitPendingCopies(message.value?.groups, amAModOn, unref(myid))
})

const pendingOnSeveral = computed(() => pendingCopies.value.all.length > 1)
const severalActionable = computed(
  () =>
    actionGroupids(currentGroupid.value, pendingCopies.value.actionable) !==
    null
)

// Whether this card's Approve, Reject and Delete act on every community the post is
// waiting on. On by default; the switch narrows it to the community being looked at.
const actOnAll = ref(true)

// The communities to act on, the one being looked at first, or null for that one alone.
const scopeGroupids = computed(() =>
  actOnAll.value
    ? actionGroupids(currentGroupid.value, pendingCopies.value.actionable)
    : null
)
const actingOnSeveral = computed(() => scopeGroupids.value !== null)

function copyName(row) {
  const id = parseInt(row.groupid)
  return groupStore.get(id)?.namedisplay || row.namedisplay || 'Group ' + id
}

function copyNames(rows) {
  return rows.map(copyName).join(', ')
}

// Whether the copy being administered is one the member posted DIRECTLY (rippled_in = 0),
// as opposed to one rippling created. Per row, not "the single earliest group": a
// TrashNothing cross-post has several direct copies and every one of them is home
// (Discourse 10115). Delete and Delete as Spam (which remove the post itself) are only
// offered here, not on a rippled-in copy, and only a home copy's removal tells the poster.
const isHomeGroup = computed(() =>
  isHomeGroupRow(message.value?.groups, currentGroupid.value)
)

// Whether this community may write to the poster: its home, or one the post rippled into
// where the poster is an ordinary member (Discourse 10239). Decides the buttons whose only
// effect is a message; outcomes and whole-post deletes still go by isHomeGroup.
const canMessagePoster = computed(() =>
  canMessagePosterRow(message.value?.groups, currentGroupid.value)
)

// Rippling-out: only OFFER/WANTED posts ripple, so only offer the reach map for those.
// The modal itself explains when a post isn't rippling yet.
const canShowReach = computed(
  () => message.value?.type === 'Offer' || message.value?.type === 'Wanted'
)

// When the post entered the rippling system: the earliest arrival across its groups
// (a repost ripples from the repost time, not the original post date). The engine uses
// MIN(messages_spatial.arrival); mirror that so the reach opens at the right point.
const reachArrival = computed(() => {
  const arrivals = (message.value?.groups || [])
    .map((g) => g.arrival)
    .filter(Boolean)
  if (arrivals.length) {
    return arrivals.reduce((a, b) => (new Date(a) <= new Date(b) ? a : b))
  }
  return message.value?.date || null
})

// False for a TN post whose poster never chose this - or any - Freegle community
// (messages_groups.mod_messaging_allowed = 0 on its origin row). They have agreed to
// nothing with the volunteers here, so the actions that talk to them or put words in their
// mouth are withdrawn: Edit, Blank Reply, standard messages and chat. Approve and Delete
// stay. Server-enforced too - see the Go modmessaging package.
const modMessagingAllowed = computed(
  () => message.value?.mod_messaging_allowed !== false
)

// Whether the copy being administered is live on the community. Only Approved is;
// Pending and Spam are both still awaiting a decision. Read off contextGroup rather
// than the message-wide `pending`, because the notice above speaks about THIS copy -
// a post can be live on one community while still pending on another, and telling a
// moderator their pending copy "is live" would be wrong.
const contextCopyIsLive = computed(
  () => contextGroup.value?.collection === 'Approved'
)

// Rippling-out (#6): the post originated on another group and has rippled in to the
// group this copy is being administered on, so it is "starting to become available" to
// that group's members. Anchored to currentGroupid (the explicit context group, or the
// group being administered in the all-communities view) so the banner shows in both.
const isRippledInToContextGroup = computed(() =>
  isRippledIn(message.value?.groups, currentGroupid.value)
)

// A moderator of the post's home community sent it back to pending, so this rippled-in
// copy waits for them. The API sends the effective lock: it is already 0 once the home
// copy is approved.
const lockedByHome = computed(
  () => parseInt(contextGroup.value?.locked_by_home) === 1
)

// Task #23: the P/Q "quicker to get to" note for the copy on currentGroupid - only present
// (both fields non-null) when the routing server said quicker=true at ripple-in time.
const rippleProximity = computed(() => {
  const gid = currentGroupid.value
  const g = (message.value?.groups || []).find(
    (row) => parseInt(row.groupid) === gid
  )
  if (g?.ripple_proximity_p && g?.ripple_proximity_q) {
    return { p: g.ripple_proximity_p, q: g.ripple_proximity_q }
  }
  return null
})

const messageHistory = computed(() => {
  return fromUser.value?.messagehistory || []
})

const group = computed(() => {
  // Use currentGroupid (the group this copy is being administered on) rather than
  // groupid/groups[0]. For a rippled post the first/unordered group may be the origin
  // group, which would draw the wrong community's boundary on the map and centre it on
  // the wrong place (Discourse 9808/305).
  if (!currentGroupid.value) return null
  return myModGroups.value.find((g) => isCurrentGroup(g.id)) || null
})

const position = computed(() => {
  let ret = null

  if (message.value) {
    if (message.value.location) {
      // This is what we put in for message submitted on FD.
      ret = message.value.location
    } else if (message.value.lat || message.value.lng) {
      // This happens for TN messages
      ret = {
        lat: message.value.lat,
        lng: message.value.lng,
      }
    }
  }

  return ret
})

// No resolved location: either the API returned no point, or the point collapsed
// to ~(0,0) - an unset/ungeocoded lat/lng (e.g. an email post whose subject location
// couldn't be geocoded, stored NULL and read back as 0). That is "location unknown",
// NOT a real foreign location, so it must not trip the outside-UK scam warning
// (Discourse #9865). UK lat is ~49-61, so a real post is never within 0.5deg of (0,0).
const noLocation = computed(() => {
  const p = position.value
  return !p || (Math.abs(p.lat) < 0.5 && Math.abs(p.lng) < 0.5)
})

const outsideUK = computed(() => {
  return (
    !noLocation.value &&
    position.value &&
    (position.value.lng < -16 ||
      position.value.lat < 49 ||
      position.value.lng > 4 ||
      position.value.lat > 64)
  )
})

const pending = computed(() => {
  return hasCollection('Pending')
})

// The soonest autoapproveat among the Pending copies this card can honestly speak for:
// the copy being administered when there is a context group, otherwise the copies on trial
// communities I moderate. The API computes autoapproveat for every trial copy of a post
// whoever is looking, so without this a moderator of a neighbouring community outside the
// trial saw a countdown on their own copy of a TrashNothing cross-post - a copy that was
// never going to publish itself.
const soonestCountdown = computed(() => {
  if (!message.value?.groups) return null
  const context = props.contextGroupid ? parseInt(props.contextGroupid) : null
  let best = null
  for (const g of message.value.groups) {
    if (g.collection !== 'Pending' || !g.autoapproveat) continue
    const gid = parseInt(g.groupid)
    if (context !== null ? gid !== context : !amAModOn(gid)) continue
    if (!isTrialGroup(gid)) continue
    const time = new Date(g.autoapproveat).getTime()
    if (Number.isNaN(time)) continue
    // A tie goes to the community the card is about, so the badge need not name another.
    if (
      best === null ||
      time < best.time ||
      (time === best.time && gid === currentGroupid.value)
    ) {
      best = { time, groupid: gid }
    }
  }
  return best
})

const soonestAutoapproveat = computed(
  () => soonestCountdown.value?.time ?? null
)

// The line under the subject is about one community's automated review. The one being
// administered, when it is in an automod list; otherwise the first copy I moderate that is,
// preferring one with a decision to show. A post can be on a trial community and on a
// neighbour outside it, and the card is anchored to whichever the arrival order picks: the
// countdown beside the line would have nothing to explain it, and "Should not have
// published" could not be reached, if the line followed the anchor alone.
const automodGroupid = computed(() => {
  const gid = currentGroupid.value
  if (gid != null && isAutomodGroup(gid)) return gid
  const mine = (message.value?.groups || []).filter(
    (g) => isAutomodGroup(parseInt(g.groupid)) && amAModOn(parseInt(g.groupid))
  )
  const pick = mine.find((g) => g.automod) || mine[0]
  return pick ? parseInt(pick.groupid) : gid
})

// Whether that copy is waiting for a moderator: the line's wording depends on it, and it is
// not always the copy the card is anchored to.
const automodPending = computed(() => {
  const row = (message.value?.groups || []).find(
    (g) => parseInt(g.groupid) === automodGroupid.value
  )
  return row ? row.collection === 'Pending' : pending.value
})

// How long "Auto-approving..." stays up. The cron publishes within a minute of the time. A
// post still Pending three minutes after it was not published for a reason the card cannot
// see (a danger signal, the review service down), and a badge saying it is being approved
// is then wrong.
const OVERDUE_MS = 3 * 60 * 1000

const HOLD_EXPLANATION =
  'Opening this list holds every post it loads for at least 10 minutes, so this goes back up each time the list reloads.'

// Live countdown label + CSS class, recomputed every second via `now`. A badge in the
// notice palette rather than coloured text: Bootstrap's yellow on white is 1.6:1.
const countdownLabel = computed(() => {
  const best = soonestCountdown.value
  if (best === null) return null
  const msLeft = best.time - now.value
  if (msLeft < -OVERDUE_MS) return null
  // Name the community when the countdown belongs to a copy the card is not about.
  const where =
    best.groupid !== currentGroupid.value
      ? ` (on ${copyName({ groupid: best.groupid })})`
      : ''
  const secsLeft = Math.floor(msLeft / 1000)
  if (secsLeft <= 0) {
    return {
      text: `Auto-approving…${where}`,
      cls: 'badge bg-info text-dark',
      title:
        'The wait is over. This publishes itself within a minute or two unless something stops it.',
    }
  }
  const title = `This post publishes itself when the timer runs out, unless you act first. ${HOLD_EXPLANATION}`
  const totalMins = Math.floor(secsLeft / 60)
  const secs = secsLeft % 60
  if (totalMins >= 60) {
    const hrs = Math.round(totalMins / 60)
    return {
      text: `Auto-approves in ~${hrs}h${where}`,
      cls: 'small text-muted',
      title,
    }
  }
  return {
    text: `Auto-approves in ${totalMins}m ${String(secs).padStart(2, '0')}s${where}`,
    cls: 'badge bg-warning text-dark',
    title,
  }
})

// Tick once a second only while there is a countdown to show. A long Pending list is one
// card per post, and most posts have no countdown, so a timer on every card is waste. The
// ticking stops when the badge has gone, too.
function stopCountdown() {
  if (countdownInterval) {
    clearInterval(countdownInterval)
    countdownInterval = null
  }
}

function tickCountdown() {
  now.value = Date.now()
  const best = soonestCountdown.value
  if (best === null || best.time + OVERDUE_MS < now.value) {
    stopCountdown()
  }
}

watch(
  soonestAutoapproveat,
  (target) => {
    if (target === null) {
      stopCountdown()
      return
    }
    now.value = Date.now()
    if (target + OVERDUE_MS < now.value) {
      stopCountdown()
      return
    }
    if (!countdownInterval) {
      countdownInterval = setInterval(tickCountdown, 1000)
    }
  },
  { immediate: true }
)

const eSubject = computed(() => {
  if (!message.value) return ''
  return twem(message.value.subject)
})

const eBody = computed(() => {
  if (!message.value) return ''
  return twem(message.value.textbody)
})

// heldby is per-group (messages_groups.heldby): a hold set by another team on a
// group this post also rippled to must not block action on the copy being
// administered here, so this reads contextGroup - the group behind currentGroupid -
// rather than any message-wide flag (Discourse 9970/2, mods with several nearby
// groups saw posts stuck "held" that were only held on a DIFFERENT one of their
// groups). Handle heldby as either numeric ID (Go API) or object (PHP API).
const heldbyId = computed(() => {
  const h = contextGroup.value?.heldby
  if (!h) return null
  return Number.isInteger(h) ? h : h.id
})

const heldbyName = computed(() => {
  const h = contextGroup.value?.heldby
  if (!h) return ''
  if (Number.isInteger(h)) {
    const user = userStore.byId(h)
    return user?.displayname || ''
  }
  return h.displayname || ''
})

const membership = computed(() => {
  let ret = null

  // Anchor to the group actually being administered, not groups[0] (messages_groups
  // has no ORDER BY, so a crosspost's direct and rippled-in copies can sort either way)
  // - same fix already applied to `group`, `configid` and `editgroup` in this file
  // (Discourse 9808/303, 9808/305, 9862/15). Otherwise the per-member posting-status
  // notice, mail settings, and cantpost gating can all reflect the wrong group's copy.
  if (currentGroupid.value && fromUser.value?.memberships) {
    ret = fromUser.value.memberships.find((g) => isCurrentGroup(g.groupid))
  }

  return ret
})

const configid = computed(() => {
  let id = null

  // Look up configid from authStore.groups (always populated from session)
  // rather than relying on modGroupStore.list[].mysettings which may not be
  // populated yet due to a race condition with fetchGroupMT().
  //
  // Anchor to currentGroupid (the group this copy is being administered on),
  // not groupid (which falls back to groups[0] - no guaranteed order). Using
  // groupid here let a rippled post's standard-message list and substitutions
  // ($groupname etc.) come from a different group's config than the one shown
  // as "moderating for" and used to send/sign the reply (Discourse 9862/15).
  if (currentGroupid.value && authStore.groups) {
    const sessionGroup = authStore.groups.find((g) => isCurrentGroup(g.groupid))
    if (sessionGroup?.configid) {
      id = sessionGroup.configid
    }
  }

  if (!id) {
    const defaultConfig = modconfigStore.configs.find(
      (config) => config.default
    )
    id = defaultConfig?.id
  }

  return id
})

const modconfig = ref(null)

watch(
  configid,
  async (id) => {
    if (id) {
      modconfig.value = await modconfigStore.fetchById(id)
    }
  },
  { immediate: true }
)

// A subject "follows the keyword convention" if it starts with a keyword this
// group recognises for any type — built from the group's own settings.keywords
// plus the standard OFFER/WANTED and common variants (OFFERED/REQUESTED/REQUEST).
const keywordRegex = computed(() =>
  buildKeywordRegex(group.value?.settings?.keywords)
)

const subjectClass = computed(() => {
  let ret = 'text-success'

  if (message.value && modconfig.value && modconfig.value.coloursubj) {
    const subj = message.value.subject
    // Green when the subject uses a recognised keyword for this group, OR matches
    // the mod's own subjreg. Previously this tested ONLY subjreg (default
    // /^(OFFER|WANTED):/i), so a Wanted post shown with a custom keyword such as
    // "REQUESTED" was wrongly coloured red even though it's a valid Wanted.
    // See Discourse https://discourse.ilovefreegle.org/t/9481/594
    const ok =
      subj?.match &&
      (subj.match(keywordRegex.value) ||
        (modconfig.value.subjreg && subj.match(modconfig.value.subjreg)))
    ret = ok ? 'text-success' : 'text-danger'
  }

  return ret
})

const oldSubject = computed(() => {
  if (!props.editreview || !message.value || !message.value.edits) {
    return null
  }

  // Edits are in descending time order.
  let oldest = null

  message.value.edits.forEach((edit) => {
    if (edit.reviewrequired && edit.oldsubject) {
      oldest = edit.oldsubject
    }
  })

  return oldest
})

const newSubject = computed(() => {
  if (!props.editreview || !message.value || !message.value.edits) {
    return null
  }

  // Find the newest and oldest texts; intermediates are just confusing.
  // Edits are in descending time order.
  let newest = null

  message.value.edits.forEach((edit) => {
    if (edit.reviewrequired) {
      if (edit.newsubject && !newest) {
        newest = edit.newsubject
      }
    }
  })

  return newest
})

const oldBody = computed(() => {
  if (!props.editreview || !message.value || !message.value.edits) {
    return null
  }

  // Edits are in descending time order.
  let oldest = null

  message.value.edits.forEach((edit) => {
    if (edit.reviewrequired && edit.oldtext) {
      oldest = edit.oldtext
    }
  })

  return oldest
})

const newBody = computed(() => {
  if (!props.editreview || !message.value || !message.value.edits) {
    return null
  }

  // Find the newest and oldest texts; intermediates are just confusing.
  // Edits are in descending time order.
  let newest = message.value.textbody

  message.value.edits.forEach((edit) => {
    if (edit.reviewrequired) {
      if (edit.newtext && !newest) {
        newest = edit.newtext
      }
    }
  })

  return newest
})

const duplicateAge = computed(() => {
  let ret = 31
  let check = false
  if (!message.value?.groups) return null

  const msgtype = message.value.type.toLowerCase()
  message.value.groups.forEach((g) => {
    const grp = myModGroup(g.groupid)
    if (!grp) return

    // V1 parity: the group's default settings (Group.php) enable duplicate
    // detection with a 14-day window. The V2 group API returns only the
    // stored settings (no default merge), so a group with no explicit
    // `duplicates` block must fall back to the default rather than silently
    // disabling duplicate highlighting. Explicit check:0 still turns it off.
    // (Discourse 9518/341)
    const dup = grp.settings?.duplicates
    const enabled = dup?.check ?? true
    if (enabled) {
      check = true
      ret = Math.min(ret, dup?.[msgtype] ?? 14)
    }
  })

  // console.log('checkHistory duplicateAge',check,ret)
  return check ? ret : null
})

const crossposts = computed(() => {
  return checkHistory(false)
})

const duplicates = computed(() => {
  return checkHistory(true)
})

const memberGroupIds = computed(() => {
  return fromUser.value?.memberships
    ? fromUser.value.memberships.map((g) => g.id)
    : []
})

watch(
  () => props.summary,
  (newVal) => {
    if (newVal && expanded.value) {
      expanded.value = false
    } else if (!newVal && !expanded.value) {
      expanded.value = true
    }
  }
)

// When expanding, force-fetch the full message to get all attachments.
// The list endpoint only returns the first image for performance.
watch(expanded, async (newVal) => {
  if (newVal && message.value?.id) {
    const fresh = await messageStore.fetch(message.value.id, true)
    if (fresh?.attachments) {
      attachments.value = fresh.attachments
    }
  }
})

watch(
  () => props.nextAfterRemoved,
  (newVal) => {
    if (message.value && newVal === message.value.id) {
      // This message is the one after one which has just been removed.  Make sure the top is visible.
      bottom.value.scrollIntoView()
      top.value.scrollIntoView(true)
    }
  }
)

watch(
  messageHistory,
  async (newVal) => {
    // We want to ensure that we have the groups for any message history, so that we can use them in canonSubj.
    // console.log('ModMessage: watch messageHistory',newVal)
    await newVal.forEach(async function (histMsg) {
      if (!historyGroups[histMsg.groupid]) {
        historyGroups[histMsg.groupid] = await modGroupStore.fetchIfNeedBeMT(
          histMsg.groupid
        )
      }
    })
  },
  { immediate: true }
)

onMounted(() => {
  expanded.value = !props.summary
  if (message.value) {
    attachments.value = Array.isArray(message.value.attachments)
      ? message.value.attachments
      : []
    findHomeGroup()

    // Fetch heldby user if the copy on the context group is held (Go API returns numeric ID).
    if (heldbyId.value && Number.isInteger(heldbyId.value)) {
      userStore.fetch(heldbyId.value)
    }
  }
})

onBeforeUnmount(() => {
  if (message.value) {
    emit('destroy', message.value.id, props.next)
  }
  stopCountdown()
})

function updateComments() {
  // fromUser is a computed from userStore.byId, so it auto-updates when the store changes.
  // Force a re-fetch to get updated comments.
  if (fromUserId.value) {
    userStore.fetch(fromUserId.value)
  }
}

function imageAdded(id) {
  let ret = false

  if (props.editreview && message.value && message.value.edits) {
    message.value.edits.forEach((edit) => {
      const n = edit.newimages ? JSON.parse(edit.newimages) : []
      const o = edit.oldimages ? JSON.parse(edit.oldimages) : []
      if (n.includes(id) && !o.includes(id)) {
        ret = true
      }
    })
  }

  return ret
}

function imageRemoved(id) {
  let ret = false

  if (props.editreview && message.value && message.value.edits) {
    message.value.edits.forEach((edit) => {
      const n = edit.newimages ? JSON.parse(edit.newimages) : []
      const o = edit.oldimages ? JSON.parse(edit.oldimages) : []
      if (!n.includes(id) && o.includes(id)) {
        ret = true
      }
    })
  }

  return ret
}

// One row per group: the copy being administered (currentGroupid) decides, not any other
// group's copy that is still waiting. Reading any row made an Approved copy render as
// Pending while a neighbour's rippled copy was still in its veto window (Discourse 10102).
// With no group in context, fall back to any row, as before.
function hasCollection(coll) {
  const groups = message.value?.groups || []
  const scoped =
    currentGroupid.value != null
      ? groups.filter((grp) => isCurrentGroup(grp.groupid))
      : groups
  return scoped.some((grp) => grp.collection === coll)
}

function postcodeSelect(pc) {
  if (editing.value && editmessage.value) {
    editmessage.value.location = pc
  } else {
    message.value.location = pc
  }
}

function startEdit() {
  // Clone so that store refetches don't overwrite the edit state.
  editmessage.value = JSON.parse(JSON.stringify(message.value))
  editing.value = true
  miscStore.modtoolsediting = true
  // Anchor the edit target to the group this copy is administered on (currentGroupid - a
  // group the mod definitely moderates). Taking the last row of the unordered groups array
  // could pick the origin group the mod does NOT moderate; ModGroupSelect (modonly) then
  // resets the selection to 0, and save()'s move() fires with groupid 0 -> 400 (the title
  // PATCH having already saved). With the right group, move() is skipped entirely. (9808/303)
  editgroup.value =
    currentGroupid.value || editmessage.value.groups[0]?.groupid || null
}

async function save() {
  saving.value = true

  try {
    const attids = []

    if (Array.isArray(attachments.value)) {
      for (const att of attachments.value) {
        attids.push(att.id)
      }
    }

    if (editmessage.value.item && editmessage.value.location) {
      // Well-structured message. Pass the selected group so the rebuilt
      // subject uses that group's keyword (e.g. a group overriding OFFER).
      await messageStore.patch({
        id: editmessage.value.id,
        groupid: editgroup.value,
        msgtype: editmessage.value.type,
        item: editmessage.value.item.name,
        location: editmessage.value.location.name,
        attachments: attids,
        textbody: editmessage.value.textbody,
      })
    } else {
      // Not well-structured
      await messageStore.patch({
        id: editmessage.value.id,
        msgtype: editmessage.value.type,
        subject: editmessage.value.subject,
        attachments: attids,
        textbody: editmessage.value.textbody,
      })
    }

    let alreadyon = false

    editmessage.value.groups.forEach((g) => {
      if (g.groupid === editgroup.value) {
        alreadyon = true
      }
    })

    if (!alreadyon) {
      await messageStore.move({
        id: editmessage.value.id,
        groupid: editgroup.value,
      })
    }

    editing.value = false
    miscStore.modtoolsediting = false
  } finally {
    saving.value = false
  }
}

function settingsChange(param, val) {
  const params = {
    userid: fromUserId.value,
    groupid: currentGroupid.value,
  }
  params[param] = val
  memberStore.update(params)
}

async function toggleMail() {
  showMailSettings.value = !showMailSettings.value

  if (showMailSettings.value && fromUserId.value) {
    // Get the user into the store for SettingsGroup.
    await userStore.fetch(fromUserId.value)
  }
}

function canonSubj(message) {
  let subj = message.subject
  if (!subj) subj = ''
  const grp = historyGroups[message.groupid]

  if (grp && grp.settings && grp.settings.keywords) {
    // TODO: MT group does not have settings
    const keyword =
      message.type === 'Offer'
        ? grp.settings.keywords.offer
        : grp.settings.keywords.wanted
    if (keyword) {
      subj = subj.replace(keyword, message.type.toUpperCase())
    }
  }

  if (subj.toLocaleLowerCase) {
    subj = subj.toLocaleLowerCase()

    // Remove any group tag
    subj = subj.replace(/^\[.*?\](.*)/, '$1')

    // Remove duplicate spaces
    subj = subj.replace(/\s+/g, ' ')

    subj = subj.trim()

    const matches = SUBJECT_REGEX.exec(subj)
    if (matches?.length > 2) {
      // Well-formed - remove the location.
      subj = matches[1] + ': ' + matches[2].toLowerCase().trim()
    }
  }

  return subj
}

function checkHistory(duplicateCheck) {
  const ret = []
  if (!message.value) return ret
  const subj = canonSubj(message.value)
  const dupids = []
  const crossids = []

  if (fromUser.value?.messagehistory) {
    fromUser.value.messagehistory.forEach((histMsg) => {
      if (
        histMsg.id !== message.value.id &&
        duplicateAge.value &&
        histMsg.daysago <= duplicateAge.value
      ) {
        // if( duplicateCheck) console.log('checkHistory check',histMsg)
        if (canonSubj(histMsg) === subj) {
          // No point displaying any group tag in the duplicate.
          histMsg.subject = histMsg.subject.replace(/\[.*\](.*)/, '$1')

          // Check whether there are groups in common.
          const groupsInCommon = message.value.groups
            .map((g) => g.groupid)
            .filter((g) => g === histMsg.groupid).length

          const key = histMsg.id + '-' + histMsg.arrival

          if (
            duplicateCheck &&
            groupsInCommon &&
            histMsg.id < message.value.id
          ) {
            // Same group, and this history message was posted before the one we're
            // rendering (message ids are auto-increment, so a lower id means earlier).
            // So the message we're rendering is the second/subsequent copy and IS a
            // duplicate of this earlier one. We deliberately do NOT flag the first
            // (original) post: when rendering it, every same-subject match in its
            // history has a higher id, so checkHistory returns empty and it stays
            // unflagged. This keeps the duplicate badge on the 2nd+ copies only - which
            // matters now that Pending messages appear in messagehistory (PR #805), as
            // otherwise both copies of a duplicated Pending post would be flagged.
            if (!dupids[key]) {
              dupids[key] = true
              ret.push(histMsg)
            }
          } else if (!duplicateCheck && !groupsInCommon) {
            // Different group - so this is a crosspost.
            if (!crossids[key]) {
              crossids[key] = true
              ret.push(histMsg)
            }
          }
        }
      }
    })
  }
  // if( duplicateCheck) console.log('checkHistory duplicateCheck',ret)
  return ret
}

function photoAdd() {
  // Flag that we're uploading.  This will trigger the render of the filepond instance and subsequently the
  // init callback below.
  uploading.value = true
}

async function findHomeGroup() {
  if (!message.value) return

  // Prefer nearby groups from the message API (computed from original unblurred coords).
  const msgGroups = message.value.location?.groupsnear
  if (msgGroups && msgGroups.length) {
    homegroup.value = msgGroups[0].namedisplay
    homegroupontn.value = msgGroups[0].ontn
    homegroupids.value = msgGroups.map((g) => parseInt(g.id))
    return
  }

  // Fallback: look up from (blurred) lat/lng via location API.
  if (message.value.lat && message.value.lng) {
    const loc = await locationStore.fetch({
      lat: message.value.lat,
      lng: message.value.lng,
    })

    if (loc && loc.groupsnear && loc.groupsnear.length) {
      homegroup.value = loc.groupsnear[0].namedisplay
      homegroupontn.value = loc.groupsnear[0].ontn
      homegroupids.value = loc.groupsnear.map((g) => parseInt(g.id))
    }
  }
}

function cancelEdit() {
  editing.value = false
  miscStore.modtoolsediting = false

  // Fetch the message again to revert any changes.
  messageStore.fetch(message.value.id)
}

async function backToPending(callback) {
  await messageStore.backToPending(message.value.id, currentGroupid.value)
  callback()
}

function spamReport() {
  showSpamModal.value = true
  spamConfirm.value?.show()
}
</script>

<style scoped lang="scss">
@import 'bootstrap/scss/functions';
@import 'bootstrap/scss/variables';
@import 'bootstrap/scss/mixins/_breakpoints';
//@import 'color-vars';

.type {
  max-width: 150px;
}

.location {
  max-width: 250px;
}

.item-name-input {
  /* Cap growth on wide desktop so the field doesn't stretch the whole row.
     flex-grow-1 keeps it filling available space up to this cap. */
  max-width: 500px;
}

.fullsubject {
  display: grid;
  grid-template-columns: 200px 1fr;

  grid-column: 2 / 3;

  label {
    grid-column: 1 / 2;
  }

  @include media-breakpoint-down(md) {
    grid-template-columns: 1fr;
  }
}

.addedMessage,
.removedMessage {
  display: none;
}

.addedImage {
  border: 1px solid $color-green--dark !important;

  .addedMessage {
    display: block !important;
  }
}

.removedImage {
  border: 1px solid $color-red--dark !important;

  .removedMessage {
    display: block !important;
  }
}
</style>
