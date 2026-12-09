<?php

namespace Tests\Unit\Services;

use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\Message;
use App\Models\User;
use App\Services\PushNotificationService;
use Illuminate\Support\Facades\DB;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

/**
 * Tests for PushNotificationService::getBadgeCount().
 *
 * Each test creates its own national moderator and only queries that moderator's count.
 * Test isolation is provided by DatabaseTransactions in the base TestCase (each test
 * rolls back all DB changes). No shared state between tests.
 */
class PushNotificationServiceTest extends TestCase
{
    protected PushNotificationService $service;

    protected function setUp(): void
    {
        parent::setUp();
        $this->service = new PushNotificationService;

        // Moderation work is counted sitewide, so fixture work (pending and spam posts, pending
        // volunteering ops) is set aside and each test counts only what it creates.
        DB::table('messages')->whereIn('collection', ['Pending', 'Spam'])->update(['deleted' => now()]);
        DB::table('volunteering')->update(['pending' => 0]);
        // Moderators are national too, so fixture moderators would be push recipients.
        DB::table('users')->whereIn('systemrole', [User::SYSTEMROLE_MODERATOR, User::SYSTEMROLE_SUPPORT, User::SYSTEMROLE_ADMIN])->update(['systemrole' => User::SYSTEMROLE_USER]);
    }

    /**
     * Held pending messages must NOT count towards the badge.
     *
     * Regression for Discourse #9547: mods reported a badge count of 1 but no
     * actionable work. Root cause: held pending messages were counted in the
     * badge but session.go's work total excludes heldby IS NOT NULL messages.
     */
    public function test_held_pending_messages_do_not_count_towards_badge(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $sender = $this->createTestUser();
        $message = Message::create([
            'fromuser' => $sender->id,
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: Test (Location)',
            'textbody' => 'Test',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_PENDING,
            'heldby' => $mod->id,  // held — must not count
        ]);

        $count = $this->service->getBadgeCount($mod->id);

        $this->assertEquals(0, $count, 'Held pending messages must not inflate badge count');
    }

    /**
     * Unheld pending messages DO count towards the badge.
     */
    public function test_unheld_pending_messages_count_towards_badge(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $sender = $this->createTestUser();
        $message = Message::create([
            'fromuser' => $sender->id,
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: Test (Location)',
            'textbody' => 'Test',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_PENDING,
            'heldby' => null,  // not held — must count
        ]);

        $count = $this->service->getBadgeCount($mod->id);

        $this->assertEquals(1, $count, 'Unheld pending messages must count towards badge');
    }

    /**
     * Spam collection messages count towards the badge.
     *
     * Session.go uses COLLECTION_SPAM, not spamtype in Pending.
     */
    public function test_spam_collection_messages_count_towards_badge(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $sender = $this->createTestUser();
        $message = Message::create([
            'fromuser' => $sender->id,
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: Spam (Location)',
            'textbody' => 'Spam',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_SPAM,
            'heldby' => null,
        ]);

        $count = $this->service->getBadgeCount($mod->id);

        $this->assertEquals(1, $count, 'Spam collection messages must count towards badge');
    }

    /**
     * Deleted pending messages must NOT count towards the badge.
     */
    public function test_deleted_pending_messages_do_not_count_towards_badge(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $sender = $this->createTestUser();
        $message = Message::create([
            'fromuser' => $sender->id,
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: Deleted (Location)',
            'textbody' => 'Deleted',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_PENDING,
            'heldby' => null,
            'deleted' => now(),  // deleted — must not count
        ]);

        $count = $this->service->getBadgeCount($mod->id);

        $this->assertEquals(0, $count, 'Deleted messages must not inflate badge count');
    }

    /**
     * Messages with null fromuser must NOT count towards the badge.
     */
    public function test_null_fromuser_messages_do_not_count_towards_badge(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $message = Message::create([
            'fromuser' => null,  // no sender — must not count
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: System (Location)',
            'textbody' => 'System',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_PENDING,
        ]);

        $count = $this->service->getBadgeCount($mod->id);

        $this->assertEquals(0, $count, 'Messages with null fromuser must not inflate badge count');
    }

    /**
     * Pending messages from DELETED users must NOT count towards the badge.
     *
     * Regression for Discourse #9654/12: mods reported the ModTools badge stuck at
     * +1 after clearing all visible tasks. Root cause: getBadgeCount() counted
     * pending messages whose author had been deleted (fromuser set, but
     * users.deleted IS NOT NULL), while the app menu (session.go) filters them via
     * INNER JOIN users ... u.deleted IS NULL. The phantom message is in the badge
     * but not the menu, so the mod can never clear it. Live data at diagnosis time:
     * 32 such messages nationally.
     */
    public function test_pending_message_from_deleted_user_does_not_count_towards_badge(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $sender = $this->createTestUser(['deleted' => now()]);  // author deleted
        $message = Message::create([
            'fromuser' => $sender->id,
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: Test (Location)',
            'textbody' => 'Test',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_PENDING,
            'heldby' => null,  // not held — would count if author were live
        ]);

        $count = $this->service->getBadgeCount($mod->id);

        $this->assertEquals(0, $count, 'Pending messages from deleted users must not inflate badge count (Discourse #9654/12)');
    }

    public function test_pending_volunteering_ops_count_towards_badge(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        // Create a pending volunteering op owned by this moderator.
        DB::table('volunteering')->insert([
            'pending' => 1,
            'deleted' => 0,
            'expired' => 0,
            'title' => 'Test volunteer op',
            'userid' => $mod->id,
        ]);

        $count = $this->service->getBadgeCount($mod->id);

        $this->assertEquals(1, $count, 'Pending volunteering op must count towards badge');
    }

    public function test_non_pending_volunteering_ops_do_not_count(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        // Approved (non-pending) volunteering op — should not inflate badge.
        DB::table('volunteering')->insert([
            'pending' => 0,
            'deleted' => 0,
            'expired' => 0,
            'title' => 'Approved op',
            'userid' => $mod->id,
        ]);

        $count = $this->service->getBadgeCount($mod->id);

        $this->assertEquals(0, $count, 'Non-pending volunteering op must not count towards badge');
    }

    /**
     * ModTools Android pushes must include a `notification` block.
     *
     * Without it, FCM hands a data-only push to the app's listener and the
     * notification never appears in the system tray — the bug that made
     * real mod-work pushes invisible while the forceVisible test push worked.
     */
    public function test_build_android_fcm_message_includes_notification_block_for_modtools(): void
    {
        $payload = [
            'title' => '3 messages pending',
            'message' => 'Open ModTools to review',
            'channel_id' => 'modtools',
        ];

        $arr = $this->invokeBuildAndroidFcmMessage('tok-mt', $payload, false);

        $this->assertArrayHasKey('notification', $arr,
            'ModTools Android push must include a notification block so Android raises it in the tray');
        $this->assertSame('3 messages pending', $arr['notification']['title']);
        $this->assertSame('Open ModTools to review', $arr['notification']['body']);
        $this->assertSame('tok-mt', $arr['token']);
        $this->assertSame($payload, $arr['data'],
            'Existing data payload (channel_id, badge, etc.) must still be present');
    }

    /**
     * Non-modtools Android pushes without forceVisible stay data-only.
     *
     * This protects the user-app chat path (notifyIndividualMessages) which
     * relies on data-only messages with action buttons built by the app.
     */
    public function test_build_android_fcm_message_omits_notification_block_for_non_modtools(): void
    {
        $payload = [
            'title' => 'New chat message',
            'message' => 'Hello',
            'channel_id' => 'chat_messages',
        ];

        $arr = $this->invokeBuildAndroidFcmMessage('tok-chat', $payload, false);

        $this->assertArrayNotHasKey('notification', $arr,
            'Non-modtools push (no forceVisible) must remain data-only');
    }

    /**
     * forceVisible (used by the test-push command) always adds the block,
     * regardless of channel.
     */
    public function test_build_android_fcm_message_force_visible_adds_notification_block(): void
    {
        $payload = [
            'title' => 'Test',
            'message' => 'Hello',
            'channel_id' => 'chat_messages',
        ];

        $arr = $this->invokeBuildAndroidFcmMessage('tok', $payload, true);

        $this->assertArrayHasKey('notification', $arr);
    }

    /**
     * Empty-title payload (e.g. zero-count modtools push to clear the badge)
     * must NOT add a notification block — we don't want an empty tray entry.
     */
    public function test_build_android_fcm_message_skips_notification_block_when_title_empty(): void
    {
        $payload = [
            'title' => '',
            'message' => '',
            'channel_id' => 'modtools',
        ];

        $arr = $this->invokeBuildAndroidFcmMessage('tok', $payload, false);

        $this->assertArrayNotHasKey('notification', $arr,
            'Zero-count clear-badge pushes have empty title and must not show in the tray');
    }

    /**
     * Chitchat notifications (CommentOnYourPost in users_notifications) must never
     * inflate the modtools badge count.
     *
     * V1 Bug #9676: PushNotifications::notify($uid, TRUE) fired unconditionally when
     * $modtools=TRUE, and getNotificationPayload(TRUE) included ALL notification types
     * in $total, so a chitchat comment triggered a spurious "1 pending" modtools push.
     *
     * V2 fix: getBadgeCount() queries only messages (pending/spam) and
     * volunteering — it never touches users_notifications. Chitchat activity therefore
     * cannot inflate the modtools badge.
     */
    public function test_get_badge_count_not_inflated_by_chitchat_notification(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $sender = $this->createTestUser();

        // Insert a CommentOnYourPost notification (chitchat) for the mod — simulates a
        // newsfeed comment arriving while the mod has no pending modtools work.
        DB::table('users_notifications')->insert([
            'fromuser' => $sender->id,
            'touser' => $mod->id,
            'type' => 'CommentOnYourPost',
            'seen' => 0,
            'timestamp' => now(),
        ]);

        $count = $this->service->getBadgeCount($mod->id);

        $this->assertEquals(0, $count,
            'Chitchat (CommentOnYourPost) must not inflate the modtools badge — V2 fix for Discourse #9676');
    }

    /**
     * When no modtools work is pending, buildModToolsPayload returns a zero-count
     * badge-clearing payload with an empty title — no visible notification is raised
     * in the Android system tray (guarded by test_buildAndroidFcmMessage_skips_notification_block_when_title_empty).
     *
     * This confirms the full V2 chain: chitchat-only activity → badge=0 → title=''
     * → no notification block → no tray entry in ModTools app.
     */
    public function test_build_mod_tools_payload_returns_zero_badge_when_no_modtools_work(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $method = new \ReflectionMethod($this->service, 'buildModToolsPayload');
        $method->setAccessible(true);
        $payload = $method->invoke($this->service, $mod->id);

        $this->assertNotNull($payload, 'Payload must not be null (zero-count clears the badge)');
        $this->assertSame('0', $payload['badge'], 'Badge must be 0 when no modtools work pending');
        $this->assertSame('0', $payload['count'], 'Count must be 0 when no modtools work pending');
        $this->assertSame('', $payload['title'], 'Title must be empty so no tray notification is raised');
    }

    /**
     * Volunteering-only badge must route to /volunteering (V1 parity), not /messages/pending.
     *
     * Regression for Discourse #9692/10: when the badge total is driven by pending volunteering ops
     * (no pending messages), the notification must route to /volunteering — not /messages/pending
     * (empty page) and not /modtools (catch-all redirect with 2s delay).
     */
    public function test_build_mod_tools_payload_volunteering_only_routes_to_volunteering(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        // Pending volunteering op — no pending messages
        DB::table('volunteering')->insert([
            'pending' => 1,
            'deleted' => 0,
            'expired' => 0,
            'title' => 'Help needed',
            'userid' => $mod->id,
        ]);

        $method = new \ReflectionMethod($this->service, 'buildModToolsPayload');
        $method->setAccessible(true);
        $payload = $method->invoke($this->service, $mod->id);

        $this->assertSame('1', $payload['badge'], 'Badge must be 1 (the volunteering op)');
        // Route must go directly to /volunteering — no /modtools/ prefix (would hit redirect page).
        $this->assertSame('/volunteering', $payload['route'],
            'Volunteering-only badge must route to /volunteering (V1 parity, Discourse #9692/10)');
        // Title must mention "volunteer", not "message".
        $this->assertStringContainsString('volunteer', $payload['title'],
            'Title must describe the volunteering work, not say "messages pending"');
        $this->assertStringNotContainsString('message', $payload['title'],
            'Title must not say "messages" when only volunteering work is queued');
    }

    /**
     * Pending-only badge must route to /messages/pending (no /modtools/ prefix).
     *
     * V1 parity: pending → route /messages/pending, title "N pending message(s)".
     * The /modtools/ prefix hits the catch-all redirect page (Discourse #9692/10).
     */
    public function test_build_mod_tools_payload_pending_only_routes_to_messages_pending(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $sender = $this->createTestUser();
        $message = Message::create([
            'fromuser' => $sender->id,
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: Test (Location)',
            'textbody' => 'Test',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_PENDING,
            'heldby' => null,
        ]);

        $method = new \ReflectionMethod($this->service, 'buildModToolsPayload');
        $method->setAccessible(true);
        $payload = $method->invoke($this->service, $mod->id);

        $this->assertSame('1', $payload['badge']);
        $this->assertSame('/messages/pending', $payload['route'],
            'Pending-only badge must route to /messages/pending (no /modtools/ prefix)');
        $this->assertStringContainsString('pending', $payload['title']);
    }

    /**
     * Spam-only badge must route to /messages/pending (no /modtools/ prefix).
     *
     * V1 parity: spam → route /messages/pending, title "N message(s) to review".
     */
    public function test_build_mod_tools_payload_spam_only_routes_to_messages_pending(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $sender = $this->createTestUser();
        $message = Message::create([
            'fromuser' => $sender->id,
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: Spam (Location)',
            'textbody' => 'Spam',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_SPAM,
            'heldby' => null,
        ]);

        $method = new \ReflectionMethod($this->service, 'buildModToolsPayload');
        $method->setAccessible(true);
        $payload = $method->invoke($this->service, $mod->id);

        $this->assertSame('1', $payload['badge']);
        $this->assertSame('/messages/pending', $payload['route'],
            'Spam-only badge must route to /messages/pending (no /modtools/ prefix)');
        $this->assertStringContainsString('review', $payload['title']);
    }

    /**
     * Mixed pending + volunteering: pending wins (last-wins, V1 parity).
     *
     * With both pending messages and volunteering ops, route must be /messages/pending
     * and the title must mention both categories (multi-line, "\n"-joined).
     */
    public function test_build_mod_tools_payload_mixed_pending_wins_over_volunteering(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        // Add a pending message
        $sender = $this->createTestUser();
        $message = Message::create([
            'fromuser' => $sender->id,
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: Test (Location)',
            'textbody' => 'Test',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_PENDING,
            'heldby' => null,
        ]);

        // Add a pending volunteering op
        DB::table('volunteering')->insert([
            'pending' => 1,
            'deleted' => 0,
            'expired' => 0,
            'title' => 'Help needed',
            'userid' => $mod->id,
        ]);

        $method = new \ReflectionMethod($this->service, 'buildModToolsPayload');
        $method->setAccessible(true);
        $payload = $method->invoke($this->service, $mod->id);

        $this->assertSame('2', $payload['badge'], 'Badge must be total of all categories');
        // Pending wins (last in last-wins order)
        $this->assertSame('/messages/pending', $payload['route'],
            'Pending wins over volunteering in last-wins order (V1 parity)');
        // Title must mention both categories
        $this->assertStringContainsString('volunteer', $payload['title'],
            'Multi-line title must mention volunteering');
        $this->assertStringContainsString('pending', $payload['title'],
            'Multi-line title must mention pending messages');
    }

    /**
     * Zero-work payload must route to "/" not "/modtools" (V1 parity).
     */
    public function test_build_mod_tools_payload_zero_routes_to_root(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $method = new \ReflectionMethod($this->service, 'buildModToolsPayload');
        $method->setAccessible(true);
        $payload = $method->invoke($this->service, $mod->id);

        $this->assertNotNull($payload, 'Zero-count payload must not be null (clears badge)');
        $this->assertSame('0', $payload['badge']);
        $this->assertSame('/', $payload['route'],
            'Zero-work payload must route to "/" (V1 parity)');
    }

    /**
     * Visible ModTools push: priority high and notification.tag set so the
     * latest "N pending" entry replaces the previous one in the tray.
     */
    public function test_build_android_config_visible_modtools_gets_high_priority_and_tag(): void
    {
        $payload = [
            'title' => '3 messages pending',
            'message' => 'Open ModTools to review',
            'channel_id' => 'modtools',
        ];

        $cfg = $this->invokeBuildAndroidConfig(123, $payload, false);

        $this->assertSame('high', $cfg['priority']);
        $this->assertSame(['tag' => 'modtools-123'], $cfg['notification']);
    }

    /**
     * Zero-work ModTools push (empty title) must be truly silent: data-only,
     * normal priority, no AndroidConfig.notification. Setting
     * AndroidConfig.notification on a data-only payload promotes it to a
     * notification message on some devices/Capacitor builds and surfaces an
     * empty tray entry — the bug we're fixing.
     */
    public function test_build_android_config_zero_count_modtools_is_silent(): void
    {
        $payload = [
            'title' => '',
            'message' => '',
            'channel_id' => 'modtools',
        ];

        $cfg = $this->invokeBuildAndroidConfig(123, $payload, false);

        $this->assertSame('normal', $cfg['priority'],
            'Silent badge-clear pushes should not wake the device with high priority');
        $this->assertArrayNotHasKey('notification', $cfg,
            'AndroidConfig.notification must be absent for data-only clear-badge pushes');
    }

    /**
     * forceVisible (test-push command) always rides high priority even for
     * non-modtools channels, but never gets the modtools tag.
     */
    public function test_build_android_config_force_visible_high_priority_no_tag_for_non_modtools(): void
    {
        $payload = [
            'title' => 'Test',
            'message' => 'Hello',
            'channel_id' => 'chat_messages',
        ];

        $cfg = $this->invokeBuildAndroidConfig(123, $payload, true);

        $this->assertSame('high', $cfg['priority']);
        $this->assertArrayNotHasKey('notification', $cfg);
    }

    /**
     * A mod must not get the same banner twice for the same unchanged work.
     *
     * ModTools pushes are queued per work item but the payload is per USER - the
     * aggregate national summary across everything they can moderate. On prod
     * 2026-08-23 a mod had 47 push tasks fire at 33 distinct instants, several
     * of them 2-3 at a time for a single crossposted post, and each one landed
     * as its own banner and beep (Discourse 9808/744).
     */
    public function test_notify_does_not_repeat_an_identical_modtools_push(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $this->createPendingMessage();
        $this->registerModToolsDevice($mod->id, 'tok-dupe');
        $fake = $this->fakeMessaging();

        $first = $this->service->notify($mod->id, true);
        $second = $this->service->notify($mod->id, true);

        $this->assertSame(1, $first, 'First push must be sent');
        $this->assertSame(0, $second, 'Second identical push must be suppressed as a duplicate, not sent again');
        $this->assertCount(1, $fake->sent, 'Only one FCM message may reach the device');
    }

    /**
     * Suppression is on the payload, not the clock: work that changes the count still
     * gets its banner, immediately.
     */
    public function test_notify_sends_again_when_the_work_changes(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $this->createPendingMessage();
        $this->registerModToolsDevice($mod->id, 'tok-changed');
        $fake = $this->fakeMessaging();

        $this->service->notify($mod->id, true);
        $this->createPendingMessage();
        $second = $this->service->notify($mod->id, true);

        $this->assertSame(1, $second, 'A different pending count must still be pushed');
        $this->assertCount(2, $fake->sent);
    }

    /**
     * Once the window has passed, an identical summary is a fresh reminder rather than
     * a duplicate of one already on the lock screen, so it goes out again.
     */
    public function test_notify_sends_again_once_the_duplicate_window_has_passed(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $this->createPendingMessage();
        $this->registerModToolsDevice($mod->id, 'tok-window');
        $fake = $this->fakeMessaging();

        $this->service->notify($mod->id, true);
        $this->travel(10)->minutes();
        $second = $this->service->notify($mod->id, true);

        $this->assertSame(1, $second, 'Beyond the duplicate window the summary is sent again');
        $this->assertCount(2, $fake->sent);
    }

    /**
     * Every device of the mod's is deduplicated independently, so a second registration
     * does not resurrect the duplicate banner.
     */
    public function test_notify_deduplicates_each_device_separately(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $this->createPendingMessage();
        $this->registerModToolsDevice($mod->id, 'tok-phone');
        $this->registerModToolsDevice($mod->id, 'tok-tablet');
        $fake = $this->fakeMessaging();

        $first = $this->service->notify($mod->id, true);
        $second = $this->service->notify($mod->id, true);

        $this->assertSame(2, $first, 'Each registered device gets the first push');
        $this->assertSame(0, $second, 'Neither device gets the duplicate');
        $this->assertCount(2, $fake->sent);
    }

    /**
     * iOS must replace the previous ModTools banner rather than stack another one.
     * Android already does this via notification.tag; iOS needs apns-collapse-id, whose
     * absence is why the fan-out showed up as three banners and beeps at once.
     */
    public function test_build_apns_config_modtools_collapses_to_one_banner(): void
    {
        $payload = [
            'title' => '2 pending messages',
            'message' => 'Open ModTools to review',
            'channel_id' => 'modtools',
            'count' => '2',
        ];

        $cfg = $this->invokeBuildApnsConfig(123, $payload);

        $this->assertSame('modtools-123', $cfg['headers']['apns-collapse-id'],
            'ModTools pushes must collapse onto the same banner, matching the Android tag');
        $this->assertSame('modtools', $cfg['payload']['aps']['thread-id']);
        $this->assertSame(2, $cfg['payload']['aps']['badge']);
        $this->assertSame('10', $cfg['headers']['apns-priority']);
    }

    /**
     * The silent badge-clear push has no banner to collapse onto.
     */
    public function test_build_apns_config_zero_count_modtools_does_not_collapse(): void
    {
        $payload = [
            'title' => '',
            'message' => '',
            'channel_id' => 'modtools',
            'count' => '0',
        ];

        $cfg = $this->invokeBuildApnsConfig(123, $payload);

        $this->assertArrayNotHasKey('apns-collapse-id', $cfg['headers']);
        $this->assertSame(0, $cfg['payload']['aps']['badge']);
    }

    /**
     * Chat and new-post pushes are about a specific chat or post: collapsing them would
     * replace an unread one with the next and lose it.
     */
    public function test_build_apns_config_non_modtools_pushes_never_collapse(): void
    {
        $payload = [
            'title' => 'New chat message',
            'message' => 'Hello',
            'channel_id' => 'chat_messages',
            'count' => '1',
        ];

        $cfg = $this->invokeBuildApnsConfig(123, $payload);

        $this->assertArrayNotHasKey('apns-collapse-id', $cfg['headers']);
        $this->assertArrayNotHasKey('thread-id', $cfg['payload']['aps']);
    }

    /**
     * The NSE flag the rich daily-posts notification depends on must survive the
     * extraction of this config out of sendFcm().
     */
    public function test_build_apns_config_new_posts_keeps_mutable_content(): void
    {
        $payload = [
            'title' => '5 new posts near you',
            'message' => 'Have a look',
            'category' => PushNotificationService::CATEGORY_NEW_POSTS,
            'count' => '5',
        ];

        $cfg = $this->invokeBuildApnsConfig(123, $payload);

        $this->assertSame(1, $cfg['payload']['aps']['mutable-content'],
            'NEW_POSTS must still wake the notification service extension');
    }

    /**
     * Give the service a messaging double that records what it was asked to send.
     */
    private function fakeMessaging(): object
    {
        $fake = new class
        {
            public array $sent = [];

            public function validate($message): void {}

            public function send($message): void
            {
                $this->sent[] = $message;
            }
        };

        $prop = new \ReflectionProperty($this->service, 'messaging');
        $prop->setAccessible(true);
        $prop->setValue($this->service, $fake);

        return $fake;
    }

    /**
     * Register a ModTools device and return its subscription.
     *
     * The token is unique per call because the duplicate-suppression state lives in the
     * cache, which outlives a single test run - a fixed token would let one run's entry
     * suppress the next run's first push.
     */
    private function registerModToolsDevice(int $userId, string $label): string
    {
        $subscription = $label.'-'.uniqid('', true);

        DB::table('users_push_notifications')->insert([
            'userid' => $userId,
            'type' => 'FCMIOS',
            'subscription' => $subscription,
            'apptype' => 'ModTools',
            'added' => now(),
            'lastsent' => null,
        ]);

        return $subscription;
    }

    private function createPendingMessage(): Message
    {
        $sender = $this->createTestUser();

        return Message::create([
            'fromuser' => $sender->id,
            'type' => Message::TYPE_OFFER,
            'subject' => 'OFFER: Test (Location)',
            'textbody' => 'Test',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'collection' => Message::COLLECTION_PENDING,
        ]);
    }

    private function invokeBuildApnsConfig(int $userId, array $payload): array
    {
        $method = new \ReflectionMethod($this->service, 'buildApnsConfig');
        $method->setAccessible(true);

        return $method->invoke($this->service, $userId, $payload);
    }

    private function invokeBuildAndroidFcmMessage(string $token, array $payload, bool $forceVisible): array
    {
        $method = new \ReflectionMethod($this->service, 'buildAndroidFcmMessage');
        $method->setAccessible(true);

        return $method->invoke($this->service, $token, $payload, $forceVisible);
    }

    private function invokeBuildAndroidConfig(int $userId, array $payload, bool $forceVisible): array
    {
        $method = new \ReflectionMethod($this->service, 'buildAndroidConfig');
        $method->setAccessible(true);

        return $method->invoke($this->service, $userId, $payload, $forceVisible);
    }

    // --- Chat message recipient computation (V1 parity tests) ---
    //
    // These pin the V1 ChatRoom::notifyMembers() target table from
    // the legacy V1 PHP implementation. Each test corresponds
    // to a cell in that table or an invariant ($excludeuser, a membership count check
    // that no longer applies now moderators and reach are national).
    //
    // Tests target the new getChatMessageRecipients(messageId) method which
    // returns ['fd' => int[], 'mt' => int[]] — the FD-app and MT-app push
    // recipient sets respectively.

    public function test_u2u_returns_both_users_in_fd_recipients(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender);

        $result = $this->service->getChatMessageRecipients($msg->id);

        $this->assertEqualsCanonicalizing([$recipient->id], $result['fd'],
            'U2U FD recipients = both users minus sender');
        $this->assertEquals([], $result['mt'],
            'U2U MT recipients empty when message not held for review');
    }

    public function test_u2u_excludes_sender_from_fd_recipients(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender);

        $result = $this->service->getChatMessageRecipients($msg->id);

        $this->assertNotContains($sender->id, $result['fd'],
            'Sender must never push to themselves (V1 $excludeuser)');
    }

    /** A reply question from Freegle in a chat between a replier and a poster. */
    private function replyQuestion(int $processingsuccessful, array $prompt = []): array
    {
        $replier = $this->createTestUser();
        $poster = $this->createTestUser();
        $freegle = $this->createTestUser();

        $post = $this->createTestMessage($poster);
        $room = $this->createTestChatRoom($replier, $poster);
        $reply = $this->createTestChatMessage($room, $replier, [
            'type' => 'Interested', 'refmsgid' => $post->id, 'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);
        $question = $this->createTestChatMessage($room, $freegle, [
            'type' => 'Prompt', 'refmsgid' => $post->id, 'processingrequired' => 0, 'processingsuccessful' => $processingsuccessful,
        ]);
        DB::table('chat_prompts')->insert($prompt + [
            'chatmsgid' => $question->id, 'msgid' => $post->id, 'msgids' => json_encode([$post->id]), 'userid' => $replier->id,
            'heldchatmsgid' => $reply->id, 'kind' => 'confirm_reply', 'options' => '[]',
            'created_at' => now(), 'expires_at' => now()->addDays(3),
        ]);

        return [$question, $replier, $poster];
    }

    public function test_a_reply_question_the_poster_has_not_been_shown_is_pushed_to_the_replier_only(): void
    {
        [$question, $replier] = $this->replyQuestion(0);

        $result = $this->service->getChatMessageRecipients($question->id);

        $this->assertEquals([$replier->id], $result['fd'], 'the replier it was asked of, and not the poster');
        $this->assertEquals([], $result['mt']);
    }

    public function test_a_reply_question_delivered_with_its_reply_is_pushed_to_the_poster_too(): void
    {
        [$question, $replier, $poster] = $this->replyQuestion(1);

        $result = $this->service->getChatMessageRecipients($question->id);

        $this->assertEqualsCanonicalizing([$replier->id, $poster->id], $result['fd'], 'a question both can see is for both, as any chat message is');
    }

    public function test_u2m_returns_user1_in_fd_and_active_mods_in_mt(): void
    {
        $member = $this->createTestUser();
        $modA = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $modB = $this->createTestUser(['systemrole' => User::SYSTEMROLE_ADMIN]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'created' => now(),
        ]);
        $msg = $this->createTestChatMessage($room, $member);

        $result = $this->service->getChatMessageRecipients($msg->id);

        $this->assertEquals([], $result['fd'],
            'U2M FD recipients exclude the sender (member here)');
        $this->assertEqualsCanonicalizing([$modA->id, $modB->id], $result['mt'],
            'U2M MT recipients = all national moderators minus sender');
    }

    public function test_u2m_mod_sender_excluded_from_mt_recipients(): void
    {
        // Mod sends a message to a member → mod shouldn't get a push
        // notification about their own outgoing message.
        $member = $this->createTestUser();
        $modSender = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $modOther = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'created' => now(),
        ]);
        $msg = $this->createTestChatMessage($room, $modSender);

        $result = $this->service->getChatMessageRecipients($msg->id);

        $this->assertEqualsCanonicalizing([$member->id], $result['fd'],
            'U2M FD recipient = member (user1) when mod is sender');
        $this->assertEqualsCanonicalizing([$modOther->id], $result['mt'],
            'Sender mod must be excluded from MT recipients (V1 $excludeuser)');
    }

    public function test_recipient_who_blocked_chat_is_excluded(): void
    {
        // V1 notifyIndividualMessages filter: chat_roster.status = 'Blocked'
        // means the recipient blocked the conversation — no push for them.
        $sender = $this->createTestUser();
        $blocker = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $blocker);

        DB::table('chat_roster')->insert([
            'chatid' => $room->id,
            'userid' => $blocker->id,
            'status' => 'Blocked',
            'date' => now(),
        ]);

        $msg = $this->createTestChatMessage($room, $sender);

        $result = $this->service->getChatMessageRecipients($msg->id);

        $this->assertEquals([], $result['fd'],
            'Users who blocked this chat must not receive push (V1 parity)');
    }

    public function test_held_for_review_message_returns_empty_recipients(): void
    {
        // V1: !$review gate. Even if enqueued by mistake, the handler must
        // double-check and refuse to push for reviewed content.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, ['reviewrequired' => 1]);

        $result = $this->service->getChatMessageRecipients($msg->id);

        $this->assertEquals([], $result['fd']);
        $this->assertEquals([], $result['mt']);
    }

    public function test_rejected_message_returns_empty_recipients(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, ['reviewrejected' => 1]);

        $result = $this->service->getChatMessageRecipients($msg->id);

        $this->assertEquals([], $result['fd']);
        $this->assertEquals([], $result['mt']);
    }

    public function test_missing_message_returns_empty_recipients(): void
    {
        $result = $this->service->getChatMessageRecipients(9999999);

        $this->assertEquals([], $result['fd']);
        $this->assertEquals([], $result['mt']);
    }

    public function test_mod2mod_returns_no_fd_or_mt_recipients(): void
    {
        // V1 notifyMembers() has no case for Mod2Mod — only pokeMembers does.
        // Out of scope here; push side returns empty.
        $mod1 = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $mod2 = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_MOD2MOD,
            'user1' => $mod1->id,
            'user2' => $mod2->id,
            'created' => now(),
        ]);
        $msg = $this->createTestChatMessage($room, $mod1);

        $result = $this->service->getChatMessageRecipients($msg->id);

        $this->assertEquals([], $result['fd']);
        $this->assertEquals([], $result['mt']);
    }

    // --- Chat message payload structure (V1 parity tests) ---
    //
    // Pin the FCM payload shape that the mobile app expects, from V1
    // PushNotifications::notifyIndividualMessages (chat path) and
    // useMobileStore.handleNotification (iznik-nuxt3/stores/mobile.js).

    public function test_fd_chat_payload_uses_chat_messages_channel(): void
    {
        $sender = $this->createTestUser(['fullname' => 'Alice']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, ['message' => 'Hello there']);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertEquals('chat_messages', $payload['channel_id'],
            'FD chat payload must use the chat_messages Android channel');
        $this->assertEquals('0', (string) $payload['modtools']);
    }

    public function test_mt_chat_payload_uses_modtools_channel(): void
    {
        $sender = $this->createTestUser(['fullname' => 'Alice']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, ['message' => 'Hi']);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, true);

        $this->assertEquals('modtools', $payload['channel_id']);
        $this->assertEquals('1', (string) $payload['modtools']);
    }

    /**
     * Emoji reached the phone as raw twem escapes: a member saw
     * "No worries, I'll delete it for you \\u1f642\\u" in a push. The front end
     * stores emoji that way (untwem in useTwem.js) and the email path for this
     * same column already decodes it; only push did not.
     */
    public function test_chat_payload_decodes_emoji(): void
    {
        $sender = $this->createTestUser(['fullname' => 'Alice']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => "No worries, I'll delete it for you \\\\u1f642\\\\u",
        ]);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertStringContainsString("\u{1F642}", $payload['message'],
            'the emoji itself must reach the phone');
        $this->assertStringNotContainsString('1f642', $payload['message'],
            'no raw codepoint may survive');
        $this->assertStringNotContainsString('\\u', $payload['message'],
            'no twem escape markers may survive');
    }

    public function test_chat_payload_decodes_multi_codepoint_emoji(): void
    {
        // Flags and ZWJ sequences encode as several codepoints joined by '-'.
        $sender = $this->createTestUser(['fullname' => 'Alice']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => 'Flag \\\\u1f1ec-1f1e7\\\\u',
        ]);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertStringContainsString("\u{1F1EC}\u{1F1E7}", $payload['message']);
        $this->assertStringNotContainsString('1f1ec', $payload['message']);
    }

    /**
     * Decoding must happen BEFORE the 256-char truncation. Truncating the encoded
     * form could cut an escape in half and leave a fragment like "\\u1f6" on screen,
     * and the limit should apply to what the member actually sees.
     */
    public function test_chat_payload_truncates_after_decoding_so_no_escape_is_severed(): void
    {
        $sender = $this->createTestUser(['fullname' => 'Alice']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        // Pad so that an emoji sits right around the 256-char boundary of the
        // ENCODED string but well inside it once decoded.
        $padding = str_repeat('a', 250);
        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => $padding.'\\\\u1f642\\\\u tail',
        ]);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertStringNotContainsString('\\u', $payload['message'],
            'a severed escape must never appear');
        $this->assertStringContainsString("\u{1F642}", $payload['message'],
            'the emoji survives because decoding happens first');
        $this->assertLessThanOrEqual(256, mb_strlen($payload['message']));
    }

    public function test_chat_payload_uses_chatid_as_notid(): void
    {
        // V1: notId = chatid so a second message in the same chat REPLACES
        // the previous notification instead of stacking — prevents flooding.
        $sender = $this->createTestUser(['fullname' => 'Alice']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, ['message' => 'Hi']);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertEquals((string) $room->id, (string) $payload['notId']);
    }

    public function test_chat_payload_route_targets_specific_chat(): void
    {
        $sender = $this->createTestUser(['fullname' => 'Alice']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, ['message' => 'Hi']);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertEquals('/chats/'.$room->id, $payload['route']);
        $this->assertEquals((string) $room->id, (string) $payload['chatid']);
        $this->assertEquals((string) $room->id, (string) $payload['chatids']);
    }

    public function test_chat_payload_truncates_long_message(): void
    {
        $sender = $this->createTestUser(['fullname' => 'Alice']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $long = str_repeat('A', 500);
        $msg = $this->createTestChatMessage($room, $sender, ['message' => $long]);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertLessThanOrEqual(260, strlen($payload['message']),
            'Payload message should be truncated for push display (~256 chars)');
    }

    /**
     * The push body/subtitle must contain the message text — not repeat the
     * sender's display name.
     *
     * Regression: when the chat message has text, 'message' in the payload
     * must carry that text. The FCM notification body is built as
     * `$payload['message'] ?: $payload['title']`, so a non-empty 'message'
     * is the only defence against a double-sender-name push.
     */
    public function test_chat_payload_message_contains_text_not_sender_name(): void
    {
        $sender = $this->createTestUser(['fullname' => 'richard mackay']);
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, [
            'type' => \App\Models\ChatMessage::TYPE_DEFAULT,
            'message' => 'Hi, is this still available?',
        ]);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertSame('richard mackay', $payload['title'],
            'Title must be the sender name');
        $this->assertStringContainsString('Hi, is this still available?', $payload['message'],
            'Payload message must carry the chat text, not the sender name');
        $this->assertNotSame($payload['title'], $payload['message'],
            'Title and body must differ — body must NOT repeat the sender name');
    }

    /**
     * TrashNothing-imported members have fullnames like "alice-g3486", taken from
     * their -gNNN@user.trashnothing.com address. Every other surface hides that
     * suffix via User::getDisplayNameAttribute (the chat notification email uses
     * it), so the push banner must not show the raw users.fullname.
     */
    public function test_chat_payload_title_strips_trashnothing_group_suffix(): void
    {
        $sender = $this->createTestUser(['fullname' => 'alice-g3486']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, [
            'type' => \App\Models\ChatMessage::TYPE_DEFAULT,
            'message' => 'Still available?',
        ]);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertSame('alice', $payload['title'],
            'Push title must use the display name, which drops the TrashNothing -gNNN suffix');
    }

    /**
     * Image messages have no text — the push body must fall back to a
     * descriptive label ("Sent an image"), not repeat the sender name.
     *
     * Regression for the bug where title="richard mackay" and body="richard
     * mackay" both showed the sender name on image-only chat messages.
     */
    public function test_chat_payload_image_message_body_is_descriptive_not_sender_name(): void
    {
        $sender = $this->createTestUser(['fullname' => 'richard mackay']);
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, [
            'type' => \App\Models\ChatMessage::TYPE_IMAGE,
            'message' => null,  // image-only: no text body
        ]);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertSame('richard mackay', $payload['title'],
            'Title must still be the sender name');
        $this->assertSame('Sent an image', $payload['message'],
            'Image message body must be "Sent an image", not the sender name');
        $this->assertNotSame($payload['title'], $payload['message'],
            'Title and body must differ — body must NOT repeat the sender name for image messages');
    }

    /**
     * "Interested" type messages have no text body — body must show "Interested".
     */
    public function test_chat_payload_interested_message_body_is_interested(): void
    {
        $sender = $this->createTestUser(['fullname' => 'Alice']);
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, [
            'type' => \App\Models\ChatMessage::TYPE_INTERESTED,
            'message' => null,
        ]);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertSame('Interested', $payload['message'],
            '"Interested" type message body must be "Interested"');
        $this->assertNotSame($payload['title'], $payload['message'],
            'Body must not repeat the sender name');
    }

    /**
     * "Address" type messages have no text body — body must show "Sent an address".
     */
    public function test_chat_payload_address_message_body_is_descriptive(): void
    {
        $sender = $this->createTestUser(['fullname' => 'Bob']);
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, [
            'type' => \App\Models\ChatMessage::TYPE_ADDRESS,
            'message' => null,
        ]);

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);

        $this->assertSame('Sent an address', $payload['message'],
            '"Address" type message body must be "Sent an address"');
        $this->assertNotSame($payload['title'], $payload['message'],
            'Body must not repeat the sender name');
    }

    public function test_u2m_mod_to_member_payload_uses_site_volunteers_title(): void
    {
        // V1 hides individual mod identity from members: when a mod replies in
        // a User2Mod chat, the push title shows "{SiteName} Volunteers", not
        // the mod's personal display name. Matches the email notification.
        $member = $this->createTestUser(['fullname' => 'MemberAlice']);
        $mod = $this->createTestUser(['fullname' => 'ModBob', 'systemrole' => User::SYSTEMROLE_MODERATOR]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'created' => now(),
        ]);
        $msg = $this->createTestChatMessage($room, $mod, ['message' => 'Hello from the team']);

        $payload = $this->service->buildChatMessagePayload($msg->id, $member->id, false);

        $this->assertStringContainsString('Volunteers', $payload['title'],
            'Mod sender to member in U2M must show "{Site} Volunteers" as title');
        $this->assertStringNotContainsString('ModBob', $payload['title'],
            'Individual mod name must NOT leak to the member in push title');
    }

    /**
     * The app pushes the payload route into vue-router, so it must be a path.
     * The stories exhort is scheduled with a full URL in users_notifications.url,
     * which would otherwise be routed to verbatim and land on a 404.
     */
    public function test_build_user_notification_payload_strips_site_from_absolute_notification_url(): void
    {
        $user = $this->createTestUser();

        DB::table('users_notifications')->insert([
            'touser' => $user->id,
            'type' => 'Exhort',
            'url' => rtrim(config('freegle.sites.user'), '/').'/stories',
            'title' => 'Tell us your Freegle story!',
            'text' => 'We love to hear why people Freegle.',
            'seen' => 0,
            'timestamp' => now(),
        ]);

        $payload = $this->service->buildUserNotificationPayload($user->id);

        $this->assertSame('/stories', $payload['route'],
            'Absolute notification URLs on our own site must become a router path');
    }

    public function test_build_user_notification_payload_keeps_relative_notification_url(): void
    {
        $user = $this->createTestUser();

        DB::table('users_notifications')->insert([
            'touser' => $user->id,
            'type' => 'Exhort',
            'url' => '/microvolunteering/message/123',
            'title' => 'Can you help?',
            'text' => 'Check this post.',
            'seen' => 0,
            'timestamp' => now(),
        ]);

        $payload = $this->service->buildUserNotificationPayload($user->id);

        $this->assertSame('/microvolunteering/message/123', $payload['route'],
            'Relative notification URLs must be passed through unchanged');
    }

    // -----------------------------------------------------------------------
    // consumerUnreadCounts() notification visibility (Discourse #9953)
    //
    // The app-icon badge is driven by consumerUnreadCounts()'s notifcount. The
    // in-app bell/list (iznik-server-go notification.Count()/List()) only ever
    // shows unseen notifications within a 90-day window and hides ones from a
    // spam/pending-add sender. A notification invisible in the bell can never
    // be marked seen there, so if the badge counts it anyway it becomes a
    // permanent phantom blob - exactly Diz's report: "a permanent notification
    // blob... and I don't [have any replies]".
    // -----------------------------------------------------------------------

    /**
     * Sanity check: a recent, non-spam unseen notification does count, so the
     * exclusion tests below aren't vacuously true.
     */
    public function test_consumer_unread_counts_counts_recent_unseen_notification(): void
    {
        $user = $this->createTestUser();
        $sender = $this->createTestUser();

        DB::table('users_notifications')->insert([
            'fromuser' => $sender->id,
            'touser' => $user->id,
            'type' => 'Exhort',
            'seen' => 0,
            'timestamp' => now()->subDays(1),
        ]);

        [, $notifcount] = $this->service->consumerUnreadCounts($user->id);

        $this->assertEquals(1, $notifcount, 'A recent unseen notification must count towards the badge');
    }

    /**
     * A notification older than the in-app bell's 90-day window can never be
     * marked seen there (NotificationOne.vue's markSeen() only fires for a
     * notification actually rendered in the list), so it must not permanently
     * inflate the app-icon badge.
     */
    public function test_consumer_unread_counts_excludes_notification_older_than_bell_window(): void
    {
        $user = $this->createTestUser();
        $sender = $this->createTestUser();

        DB::table('users_notifications')->insert([
            'fromuser' => $sender->id,
            'touser' => $user->id,
            'type' => 'Exhort',
            'seen' => 0,
            'timestamp' => now()->subDays(200),
        ]);

        [, $notifcount] = $this->service->consumerUnreadCounts($user->id);

        $this->assertEquals(0, $notifcount,
            'A notification the member can never see in the bell must not inflate the badge (Discourse #9953)');
    }

    /**
     * Notifications from a spam/pending-add sender are hidden from the in-app
     * bell (notification.Count()/List() LEFT JOIN spam_users) and from the
     * chaseup mailer (NotificationChaseUpService::SPAM_COLLECTIONS) - the
     * push-computed badge must exclude them too.
     */
    public function test_consumer_unread_counts_excludes_notification_from_spam_sender(): void
    {
        $user = $this->createTestUser();
        $spammer = $this->createTestUser();

        DB::table('spam_users')->insert([
            'userid' => $spammer->id,
            'byuserid' => $user->id,
            'collection' => 'Spammer',
        ]);

        DB::table('users_notifications')->insert([
            'fromuser' => $spammer->id,
            'touser' => $user->id,
            'type' => 'CommentOnYourPost',
            'seen' => 0,
            'timestamp' => now(),
        ]);

        [, $notifcount] = $this->service->consumerUnreadCounts($user->id);

        $this->assertEquals(0, $notifcount,
            'A notification from a spam-flagged sender must not inflate the badge (Discourse #9953)');
    }

    /**
     * A Whitelisted spam_users row must not exclude the sender's notifications -
     * only Spammer/PendingAdd hide a notification from the bell.
     */
    public function test_consumer_unread_counts_does_not_exclude_whitelisted_sender(): void
    {
        $user = $this->createTestUser();
        $sender = $this->createTestUser();

        DB::table('spam_users')->insert([
            'userid' => $sender->id,
            'byuserid' => $user->id,
            'collection' => 'Whitelisted',
        ]);

        DB::table('users_notifications')->insert([
            'fromuser' => $sender->id,
            'touser' => $user->id,
            'type' => 'CommentOnYourPost',
            'seen' => 0,
            'timestamp' => now(),
        ]);

        [, $notifcount] = $this->service->consumerUnreadCounts($user->id);

        $this->assertEquals(1, $notifcount,
            'Whitelisted is not a spam collection and must not exclude the notification');
    }

    /**
     * Every spelling FCM uses for a permanently dead token must trigger the
     * purge. Regression: a rejected send reports the legacy name
     * 'NotRegistered', which the old case-sensitive match ('UNREGISTERED')
     * missed - so dead tokens were never cleaned up and every subsequent push
     * to them failed silently (2,162 such errors on 2026-08-09 alone).
     */
    public function test_dead_token_errors_are_recognised_in_all_spellings(): void
    {
        foreach ([
            'NotRegistered',
            'UNREGISTERED',
            'Requested entity was not found.',
            'NOT_FOUND',
            'SENDER_ID_MISMATCH',
            'MismatchSenderId',
            'The registration token is not a valid FCM registration token',
            'Invalid registration token',
            'InvalidRegistration',
        ] as $error) {
            $this->assertTrue(PushNotificationService::isDeadTokenError($error), "'$error' must be treated as a dead token");
        }
    }

    public function test_transient_errors_do_not_kill_the_token(): void
    {
        foreach ([
            'Deadline exceeded',
            'Internal server error',
            'QUOTA_EXCEEDED',
            'The service is currently unavailable',
            'APNs device token is disabled.',
        ] as $error) {
            $this->assertFalse(PushNotificationService::isDeadTokenError($error), "'$error' must NOT delete the subscription");
        }
    }

    public function test_warn_not_hold_pushes_a_held_message_with_a_warning_not_the_text(): void
    {
        config(['freegle.moderation.chat_warn_not_hold' => true]);

        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient);
        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => 'Send me £20 first',
            'reviewrequired' => 1,
        ]);
        DB::table('chat_messages')->where('id', $msg->id)->update(['reportreason' => 'Money']);

        $result = $this->service->getChatMessageRecipients($msg->id);
        $this->assertEqualsCanonicalizing([$recipient->id], $result['fd'], 'the recipient is told');

        $payload = $this->service->buildChatMessagePayload($msg->id, $recipient->id, false);
        $this->assertStringNotContainsString('£20', $payload['message'], 'the push does not carry the guarded text');
        $this->assertSame(\App\Support\ChatWarnNotHold::warningText('money'), $payload['message']);

        $rejected = $this->createTestChatMessage($room, $sender, ['reviewrequired' => 1, 'reviewrejected' => 1]);
        $this->assertEquals([], $this->service->getChatMessageRecipients($rejected->id)['fd'], 'a rejected message is never pushed');
    }

    /**
     * ModTools Android pushes must include a `notification` block.
     *
     * Without it, FCM hands a data-only push to the app's listener and the
     * notification never appears in the system tray — the bug that made
     * real mod-work pushes invisible while the forceVisible test push worked.
     */
    public function test_buildAndroidFcmMessage_includes_notification_block_for_modtools(): void
    {
        $payload = [
            'title' => '3 messages pending',
            'message' => 'Open ModTools to review',
            'channel_id' => 'modtools',
        ];

        $arr = $this->invokeBuildAndroidFcmMessage('tok-mt', $payload, false);

        $this->assertArrayHasKey('notification', $arr,
            'ModTools Android push must include a notification block so Android raises it in the tray');
        $this->assertSame('3 messages pending', $arr['notification']['title']);
        $this->assertSame('Open ModTools to review', $arr['notification']['body']);
        $this->assertSame('tok-mt', $arr['token']);
        $this->assertSame($payload, $arr['data'],
            'Existing data payload (channel_id, badge, etc.) must still be present');
    }

    /**
     * Non-modtools Android pushes without forceVisible stay data-only.
     *
     * This protects the user-app chat path (notifyIndividualMessages) which
     * relies on data-only messages with action buttons built by the app.
     */
    public function test_buildAndroidFcmMessage_omits_notification_block_for_non_modtools(): void
    {
        $payload = [
            'title' => 'New chat message',
            'message' => 'Hello',
            'channel_id' => 'chat_messages',
        ];

        $arr = $this->invokeBuildAndroidFcmMessage('tok-chat', $payload, false);

        $this->assertArrayNotHasKey('notification', $arr,
            'Non-modtools push (no forceVisible) must remain data-only');
    }

    /**
     * forceVisible (used by the test-push command) always adds the block,
     * regardless of channel.
     */
    public function test_buildAndroidFcmMessage_forceVisible_adds_notification_block(): void
    {
        $payload = [
            'title' => 'Test',
            'message' => 'Hello',
            'channel_id' => 'chat_messages',
        ];

        $arr = $this->invokeBuildAndroidFcmMessage('tok', $payload, true);

        $this->assertArrayHasKey('notification', $arr);
    }

    /**
     * Empty-title payload (e.g. zero-count modtools push to clear the badge)
     * must NOT add a notification block — we don't want an empty tray entry.
     */
    public function test_buildAndroidFcmMessage_skips_notification_block_when_title_empty(): void
    {
        $payload = [
            'title' => '',
            'message' => '',
            'channel_id' => 'modtools',
        ];

        $arr = $this->invokeBuildAndroidFcmMessage('tok', $payload, false);

        $this->assertArrayNotHasKey('notification', $arr,
            'Zero-count clear-badge pushes have empty title and must not show in the tray');
    }

    /**
     * Visible ModTools push: priority high and notification.tag set so the
     * latest "N pending" entry replaces the previous one in the tray.
     */
    public function test_buildAndroidConfig_visible_modtools_gets_high_priority_and_tag(): void
    {
        $payload = [
            'title' => '3 messages pending',
            'message' => 'Open ModTools to review',
            'channel_id' => 'modtools',
        ];

        $cfg = $this->invokeBuildAndroidConfig(123, $payload, false);

        $this->assertSame('high', $cfg['priority']);
        $this->assertSame(['tag' => 'modtools-123'], $cfg['notification']);
    }

    /**
     * Zero-work ModTools push (empty title) must be truly silent: data-only,
     * normal priority, no AndroidConfig.notification. Setting
     * AndroidConfig.notification on a data-only payload promotes it to a
     * notification message on some devices/Capacitor builds and surfaces an
     * empty tray entry — the bug we're fixing.
     */
    public function test_buildAndroidConfig_zero_count_modtools_is_silent(): void
    {
        $payload = [
            'title' => '',
            'message' => '',
            'channel_id' => 'modtools',
        ];

        $cfg = $this->invokeBuildAndroidConfig(123, $payload, false);

        $this->assertSame('normal', $cfg['priority'],
            'Silent badge-clear pushes should not wake the device with high priority');
        $this->assertArrayNotHasKey('notification', $cfg,
            'AndroidConfig.notification must be absent for data-only clear-badge pushes');
    }

    /**
     * forceVisible (test-push command) always rides high priority even for
     * non-modtools channels, but never gets the modtools tag.
     */
    public function test_buildAndroidConfig_forceVisible_high_priority_no_tag_for_non_modtools(): void
    {
        $payload = [
            'title' => 'Test',
            'message' => 'Hello',
            'channel_id' => 'chat_messages',
        ];

        $cfg = $this->invokeBuildAndroidConfig(123, $payload, true);

        $this->assertSame('high', $cfg['priority']);
        $this->assertArrayNotHasKey('notification', $cfg);
    }

    /**
     * iOS must replace the previous ModTools banner rather than stack another one.
     * Android already does this via notification.tag; iOS needs apns-collapse-id, whose
     * absence is why the fan-out showed up as three banners and beeps at once.
     */
    public function test_buildApnsConfig_modtools_collapses_to_one_banner(): void
    {
        $payload = [
            'title' => '2 pending messages',
            'message' => 'Open ModTools to review',
            'channel_id' => 'modtools',
            'count' => '2',
        ];

        $cfg = $this->invokeBuildApnsConfig(123, $payload);

        $this->assertSame('modtools-123', $cfg['headers']['apns-collapse-id'],
            'ModTools pushes must collapse onto the same banner, matching the Android tag');
        $this->assertSame('modtools', $cfg['payload']['aps']['thread-id']);
        $this->assertSame(2, $cfg['payload']['aps']['badge']);
        $this->assertSame('10', $cfg['headers']['apns-priority']);
    }

    /**
     * The silent badge-clear push has no banner to collapse onto.
     */
    public function test_buildApnsConfig_zero_count_modtools_does_not_collapse(): void
    {
        $payload = [
            'title' => '',
            'message' => '',
            'channel_id' => 'modtools',
            'count' => '0',
        ];

        $cfg = $this->invokeBuildApnsConfig(123, $payload);

        $this->assertArrayNotHasKey('apns-collapse-id', $cfg['headers']);
        $this->assertSame(0, $cfg['payload']['aps']['badge']);
    }

    /**
     * Chat and new-post pushes are about a specific chat or post: collapsing them would
     * replace an unread one with the next and lose it.
     */
    public function test_buildApnsConfig_non_modtools_pushes_never_collapse(): void
    {
        $payload = [
            'title' => 'New chat message',
            'message' => 'Hello',
            'channel_id' => 'chat_messages',
            'count' => '1',
        ];

        $cfg = $this->invokeBuildApnsConfig(123, $payload);

        $this->assertArrayNotHasKey('apns-collapse-id', $cfg['headers']);
        $this->assertArrayNotHasKey('thread-id', $cfg['payload']['aps']);
    }

    /**
     * The NSE flag the rich daily-posts notification depends on must survive the
     * extraction of this config out of sendFcm().
     */
    public function test_buildApnsConfig_new_posts_keeps_mutable_content(): void
    {
        $payload = [
            'title' => '5 new posts near you',
            'message' => 'Have a look',
            'category' => PushNotificationService::CATEGORY_NEW_POSTS,
            'count' => '5',
        ];

        $cfg = $this->invokeBuildApnsConfig(123, $payload);

        $this->assertSame(1, $cfg['payload']['aps']['mutable-content'],
            'NEW_POSTS must still wake the notification service extension');
    }

























    /**
     * The app pushes the payload route into vue-router, so it must be a path.
     * The stories exhort is scheduled with a full URL in users_notifications.url,
     * which would otherwise be routed to verbatim and land on a 404.
     */
    public function test_buildUserNotificationPayload_strips_site_from_absolute_notification_url(): void
    {
        $user = $this->createTestUser();

        DB::table('users_notifications')->insert([
            'touser' => $user->id,
            'type' => 'Exhort',
            'url' => rtrim(config('freegle.sites.user'), '/') . '/stories',
            'title' => 'Tell us your Freegle story!',
            'text' => 'We love to hear why people Freegle.',
            'seen' => 0,
            'timestamp' => now(),
        ]);

        $payload = $this->service->buildUserNotificationPayload($user->id);

        $this->assertSame('/stories', $payload['route'],
            'Absolute notification URLs on our own site must become a router path');
    }

    public function test_buildUserNotificationPayload_keeps_relative_notification_url(): void
    {
        $user = $this->createTestUser();

        DB::table('users_notifications')->insert([
            'touser' => $user->id,
            'type' => 'Exhort',
            'url' => '/microvolunteering/message/123',
            'title' => 'Can you help?',
            'text' => 'Check this post.',
            'seen' => 0,
            'timestamp' => now(),
        ]);

        $payload = $this->service->buildUserNotificationPayload($user->id);

        $this->assertSame('/microvolunteering/message/123', $payload['route'],
            'Relative notification URLs must be passed through unchanged');
    }

    /**
     * Sanity check: a recent, non-spam unseen notification does count, so the
     * exclusion tests below aren't vacuously true.
     */
    public function test_consumerUnreadCounts_counts_recent_unseen_notification(): void
    {
        $user = $this->createTestUser();
        $sender = $this->createTestUser();

        DB::table('users_notifications')->insert([
            'fromuser' => $sender->id,
            'touser' => $user->id,
            'type' => 'Exhort',
            'seen' => 0,
            'timestamp' => now()->subDays(1),
        ]);

        [, $notifcount] = $this->service->consumerUnreadCounts($user->id);

        $this->assertEquals(1, $notifcount, 'A recent unseen notification must count towards the badge');
    }

    /**
     * A notification older than the in-app bell's 90-day window can never be
     * marked seen there (NotificationOne.vue's markSeen() only fires for a
     * notification actually rendered in the list), so it must not permanently
     * inflate the app-icon badge.
     */
    public function test_consumerUnreadCounts_excludes_notification_older_than_bell_window(): void
    {
        $user = $this->createTestUser();
        $sender = $this->createTestUser();

        DB::table('users_notifications')->insert([
            'fromuser' => $sender->id,
            'touser' => $user->id,
            'type' => 'Exhort',
            'seen' => 0,
            'timestamp' => now()->subDays(200),
        ]);

        [, $notifcount] = $this->service->consumerUnreadCounts($user->id);

        $this->assertEquals(0, $notifcount,
            'A notification the member can never see in the bell must not inflate the badge (Discourse #9953)');
    }

    /**
     * Notifications from a spam/pending-add sender are hidden from the in-app
     * bell (notification.Count()/List() LEFT JOIN spam_users) and from the
     * chaseup mailer (NotificationChaseUpService::SPAM_COLLECTIONS) - the
     * push-computed badge must exclude them too.
     */
    public function test_consumerUnreadCounts_excludes_notification_from_spam_sender(): void
    {
        $user = $this->createTestUser();
        $spammer = $this->createTestUser();

        DB::table('spam_users')->insert([
            'userid' => $spammer->id,
            'byuserid' => $user->id,
            'collection' => 'Spammer',
        ]);

        DB::table('users_notifications')->insert([
            'fromuser' => $spammer->id,
            'touser' => $user->id,
            'type' => 'CommentOnYourPost',
            'seen' => 0,
            'timestamp' => now(),
        ]);

        [, $notifcount] = $this->service->consumerUnreadCounts($user->id);

        $this->assertEquals(0, $notifcount,
            'A notification from a spam-flagged sender must not inflate the badge (Discourse #9953)');
    }

    /**
     * A Whitelisted spam_users row must not exclude the sender's notifications -
     * only Spammer/PendingAdd hide a notification from the bell.
     */
    public function test_consumerUnreadCounts_does_not_exclude_whitelisted_sender(): void
    {
        $user = $this->createTestUser();
        $sender = $this->createTestUser();

        DB::table('spam_users')->insert([
            'userid' => $sender->id,
            'byuserid' => $user->id,
            'collection' => 'Whitelisted',
        ]);

        DB::table('users_notifications')->insert([
            'fromuser' => $sender->id,
            'touser' => $user->id,
            'type' => 'CommentOnYourPost',
            'seen' => 0,
            'timestamp' => now(),
        ]);

        [, $notifcount] = $this->service->consumerUnreadCounts($user->id);

        $this->assertEquals(1, $notifcount,
            'Whitelisted is not a spam collection and must not exclude the notification');
    }

    // -----------------------------------------------------------------------
    // consumerUnreadCounts() chat visibility
    //
    // The app-icon badge and the "You have N new messages" push must count what the chat list counts
    // (iznik-server-go/chat/chatroom.go, the unseen column): a message the member cannot open can never be
    // marked seen, so counting it leaves the badge stuck.
    // -----------------------------------------------------------------------

    /**
     * @return array<string, array{0: array<string, mixed>}>
     */
    public static function chatMessagesTheMemberCannotSee(): array
    {
        return [
            'held for review' => [['reviewrequired' => 1]],
            'rejected' => [['reviewrejected' => 1]],
            'not processed' => [['processingsuccessful' => 0]],
            'older than the chat list window' => [['date' => '-40 days']],
        ];
    }

    /**
     * Gives a member a roster row that has seen nothing, and the other member a message in the chat.
     *
     * @param  array<string, mixed>  $attributes
     */
    private function unseenChatFor(\App\Models\User $member, array $attributes): void
    {
        $other = $this->createTestUser();
        $room = $this->createTestChatRoom($member, $other, ['latestmessage' => now()]);

        DB::table('chat_roster')->insert(['chatid' => $room->id, 'userid' => $member->id, 'lastmsgseen' => 0]);

        if (isset($attributes['date'])) {
            $attributes['date'] = now()->modify($attributes['date']);
        }

        $this->createTestChatMessage($room, $other, $attributes);
    }

    public function test_consumerUnreadCounts_counts_a_visible_unseen_chat_message(): void
    {
        $member = $this->createTestUser();
        $this->unseenChatFor($member, []);

        [$chatcount] = $this->service->consumerUnreadCounts($member->id);

        $this->assertEquals(1, $chatcount, 'a message the member can open counts, so the cases below are not vacuous');
    }

    #[DataProvider('chatMessagesTheMemberCannotSee')]
    public function test_consumerUnreadCounts_does_not_count_a_chat_message_the_member_cannot_see(array $attributes): void
    {
        $member = $this->createTestUser();
        $this->unseenChatFor($member, $attributes);

        [$chatcount] = $this->service->consumerUnreadCounts($member->id);

        $this->assertEquals(0, $chatcount, 'a message the member cannot open must not raise the badge');
    }
}
