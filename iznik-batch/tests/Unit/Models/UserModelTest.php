<?php

namespace Tests\Unit\Models;

use App\Models\Membership;
use App\Models\User;
use App\Models\UserEmail;
use App\Models\UserImage;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class UserModelTest extends TestCase
{
    public function test_user_has_email_preferred_attribute(): void
    {
        $user = $this->createTestUser();

        $this->assertNotNull($user->email_preferred);
        $this->assertStringContainsString('@test.com', $user->email_preferred);
    }

    public function test_user_can_have_multiple_emails(): void
    {
        $user = User::create([
            'firstname' => 'Test',
            'lastname' => 'User',
            'fullname' => 'Test User',
            'added' => now(),
        ]);

        UserEmail::create([
            'userid' => $user->id,
            'email' => $this->uniqueEmail('primary'),
            'preferred' => 1,
            'added' => now(),
        ]);

        UserEmail::create([
            'userid' => $user->id,
            'email' => $this->uniqueEmail('secondary'),
            'preferred' => 0,
            'added' => now(),
        ]);

        $this->assertEquals(2, $user->emails()->count());
    }

    public function test_user_has_memberships_relationship(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $this->assertEquals(1, $user->memberships()->count());
    }

    public function test_user_display_name_returns_fullname(): void
    {
        $user = User::create([
            'firstname' => 'Test',
            'lastname' => 'User',
            'fullname' => 'Test User',
            'added' => now(),
        ]);

        $this->assertEquals('Test User', $user->display_name);
    }

    public function test_user_display_name_falls_back_to_firstname(): void
    {
        $user = User::create([
            'firstname' => 'Test',
            'lastname' => 'User',
            'fullname' => null,
            'added' => now(),
        ]);

        $this->assertEquals('Test User', $user->display_name);
    }

    public function test_user_display_name_falls_back_to_default(): void
    {
        $user = User::create([
            'firstname' => null,
            'lastname' => null,
            'fullname' => null,
            'added' => now(),
        ]);

        $this->assertEquals('Freegle User', $user->display_name);
    }

    public function test_user_is_moderator_returns_false_for_regular_user(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, ['role' => Membership::ROLE_MEMBER]);

        $this->assertFalse($user->isModerator());
    }

    public function test_user_is_moderator_returns_true_for_moderator(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, ['role' => Membership::ROLE_MODERATOR]);

        $this->assertTrue($user->isModerator());
    }

    public function test_user_is_moderator_returns_true_for_owner(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, ['role' => Membership::ROLE_OWNER]);

        $this->assertTrue($user->isModerator());
    }

    public function test_user_is_moderator_of_returns_false_for_other_group(): void
    {
        $user = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();
        $this->createMembership($user, $group1, ['role' => Membership::ROLE_MODERATOR]);

        $this->assertTrue($user->isModeratorOf($group1->id));
        $this->assertFalse($user->isModeratorOf($group2->id));
    }

    public function test_user_donations_relationship(): void
    {
        $user = $this->createTestUser();

        $this->assertEquals(0, $user->donations()->count());
    }

    public function test_user_messages_relationship(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $this->createTestMessage($user, $group);

        $this->assertEquals(1, $user->messages()->count());
    }

    public function test_user_chat_messages_relationship(): void
    {
        $user = $this->createTestUser();

        $this->assertEquals(0, $user->chatMessages()->count());
    }

    public function test_user_notifications_relationship_returns_collection(): void
    {
        $user = $this->createTestUser();

        $this->assertEquals(0, $user->notifications()->count());
    }

    public function test_user_chat_rooms_as_user1_relationship(): void
    {
        $user = $this->createTestUser();

        $this->assertEquals(0, $user->chatRoomsAsUser1()->count());
    }

    public function test_user_chat_rooms_as_user2_relationship(): void
    {
        $user = $this->createTestUser();

        $this->assertEquals(0, $user->chatRoomsAsUser2()->count());
    }

    public function test_user_gift_aid_relationship(): void
    {
        $user = $this->createTestUser();

        $this->assertNull($user->giftAid);
    }

    public function test_remove_tn_group_strips_suffix(): void
    {
        $this->assertEquals('Alice', User::removeTNGroup('Alice-g298'));
        $this->assertEquals('Bob Smith', User::removeTNGroup('Bob Smith-g12345'));
    }

    public function test_tn_display_name_prettifies_a_username(): void
    {
        $this->assertEquals('Tricia Hayes', User::tnDisplayName('tricia.hayes'));
        $this->assertEquals('Bob Smith', User::tnDisplayName('bob_smith'));
        $this->assertEquals('Mary-Jane', User::tnDisplayName('mary-jane'));
        $this->assertEquals("O'Brien", User::tnDisplayName("o'brien"));
        $this->assertEquals('X2y Z', User::tnDisplayName('x2y.z'));
        $this->assertEquals('Élise Dupont', User::tnDisplayName('élise.dupont'));
        $this->assertEquals('ALREADY Up', User::tnDisplayName('ALREADY.up'));
    }

    public function test_tn_email_for_username(): void
    {
        $this->assertEquals('tricia.hayes@user.trashnothing.com', User::tnEmailForUsername('tricia.hayes'));
    }

    public function test_tn_username_from_email_handles_bare_and_alias(): void
    {
        $this->assertEquals('tricia.hayes', User::tnUsernameFromEmail('tricia.hayes@user.trashnothing.com'));
        $this->assertEquals('tricia.hayes', User::tnUsernameFromEmail('tricia.hayes-g298@user.trashnothing.com'));
        $this->assertEquals('tricia.hayes', User::tnUsernameFromEmail(' Tricia.Hayes-G298@User.TrashNothing.com '));
    }

    public function test_tn_username_from_email_keeps_hyphens_in_username(): void
    {
        $this->assertEquals('mary-jane', User::tnUsernameFromEmail('mary-jane@user.trashnothing.com'));
        $this->assertEquals('mary-grace', User::tnUsernameFromEmail('mary-grace@user.trashnothing.com'));
        $this->assertEquals('bibiana-gomes', User::tnUsernameFromEmail('bibiana-gomes-g4840@user.trashnothing.com'));
        $this->assertEquals('bibiana', User::tnUsernameFromEmail('bibiana@user.trashnothing.com'));
        // Only the last -g<digits> is the group suffix.
        $this->assertEquals('ann-g12', User::tnUsernameFromEmail('ann-g12-g34@user.trashnothing.com'));
    }

    public function test_tn_username_from_email_rejects_non_tn_addresses(): void
    {
        $this->assertNull(User::tnUsernameFromEmail('tricia.hayes@gmail.com'));
        $this->assertNull(User::tnUsernameFromEmail('tricia@user.trashnothing.com.evil.com'));
        $this->assertNull(User::tnUsernameFromEmail('tricia@trashnothing.com'));
        $this->assertNull(User::tnUsernameFromEmail('@user.trashnothing.com'));
    }

    public function test_mods_may_contact_anyone_who_is_not_a_trashnothing_member(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser();

        $this->assertFalse($user->isTrashNothingAccount());
        $this->assertTrue($user->modsMayContact($group->id), 'a Freegle member needs no membership to be contacted');
    }

    public function test_mods_may_contact_a_trashnothing_member_through_a_membership_they_chose(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createMembership($user, $group);

        $this->assertTrue($user->modsMayContact($group->id));
    }

    public function test_mods_may_not_contact_a_trashnothing_member_without_a_membership(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);

        $this->assertFalse($user->modsMayContact($group->id));
    }

    public function test_mods_may_not_contact_a_trashnothing_member_placed_on_the_group(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createMembership($user, $group, ['implicit' => 1]);

        $this->assertFalse($user->modsMayContact($group->id));
    }

    public function test_mods_may_not_contact_a_trashnothing_member_through_a_ripple_join(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createMembership($user, $group, ['rippled' => 1, 'implicit' => 0]);

        $this->assertFalse($user->modsMayContact($group->id));
    }

    public function test_mods_may_not_contact_a_trashnothing_member_whose_membership_is_pending(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createMembership($user, $group, ['collection' => Membership::COLLECTION_PENDING]);

        $this->assertFalse($user->modsMayContact($group->id));
    }

    public function test_mods_may_not_contact_a_trashnothing_member_through_a_membership_of_another_group(): void
    {
        $group = $this->createTestGroup();
        $other = $this->createTestGroup();
        $user = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createMembership($user, $other);

        $this->assertFalse($user->modsMayContact($group->id), 'a membership elsewhere says nothing about this group');
        $this->assertTrue($user->modsMayContact($other->id));
    }

    public function test_a_member_known_only_by_a_trashnothing_address_is_held_to_the_same_rule(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => 'someone' . random_int(100000, 999999) . '@user.trashnothing.com']);

        $this->assertNull($user->tnuserid);
        $this->assertTrue($user->isTrashNothingAccount(), 'the preferred address is enough');
        $this->assertFalse($user->modsMayContact($group->id));

        $this->createMembership($user, $group);

        $this->assertTrue($user->modsMayContact($group->id));
    }

    public function test_remove_tn_group_preserves_name_without_suffix(): void
    {
        $this->assertEquals('Alice', User::removeTNGroup('Alice'));
        $this->assertEquals('Bob Smith', User::removeTNGroup('Bob Smith'));
    }

    public function test_remove_tn_group_preserves_hyphen_without_g_suffix(): void
    {
        $this->assertEquals('Mary-Jane', User::removeTNGroup('Mary-Jane'));
    }

    public function test_remove_tn_group_single_digit(): void
    {
        $this->assertEquals('Test User', User::removeTNGroup('Test User-g1'));
    }

    public function test_remove_tn_group_strips_suffix_from_hyphenated_name(): void
    {
        $this->assertEquals('Mary-Jane Smith', User::removeTNGroup('Mary-Jane Smith-g42'));
    }

    public function test_remove_tn_group_not_group_suffix(): void
    {
        $this->assertEquals('Test-group', User::removeTNGroup('Test-group'));
        $this->assertEquals('Name-general', User::removeTNGroup('Name-general'));
    }

    public function test_remove_tn_group_empty_string(): void
    {
        $this->assertEquals('', User::removeTNGroup(''));
    }

    public function test_display_name_strips_tn_group_suffix(): void
    {
        $user = User::create([
            'fullname' => 'Alice-g298',
            'added' => now(),
        ]);

        $this->assertEquals('Alice', $user->display_name);
    }

    #[\PHPUnit\Framework\Attributes\DataProvider('storedNamesThatHoldAnAddress')]
    public function test_display_name_never_shows_an_address(string $stored, string $shown): void
    {
        $user = User::create(['fullname' => $stored, 'added' => now()]);

        $this->assertEquals($shown, $user->display_name);
    }

    public static function storedNamesThatHoldAnAddress(): array
    {
        return [
            'an address' => ['robin@example.com', 'robin'],
            'a TrashNothing address' => ['alice-g298@user.trashnothing.com', 'alice'],
            'nothing before the @' => ['@example.com', 'Freegle User'],
            'an ordinary name' => ['Robin O\'Neil', 'Robin O\'Neil'],
        ];
    }

    public function test_name_without_address_copes_with_no_name(): void
    {
        $this->assertSame('', User::nameWithoutAddress(null));
        $this->assertSame('', User::nameWithoutAddress('@example.com'));
        $this->assertSame('robin', User::nameWithoutAddress(' robin@example.com'));
    }

    #[\PHPUnit\Framework\Attributes\DataProvider('senderNames')]
    public function test_name_from_mail_sender(?string $fromName, string $address, ?string $expected): void
    {
        $this->assertSame($expected, User::nameFromMailSender($fromName, $address));
    }

    public static function senderNames(): array
    {
        return [
            'an ordinary name' => ['Robin Example', 'robin@example.com', 'Robin Example'],
            'no name' => [null, 'robin@example.com', null],
            'an address from another provider' => ['robin@example.org', 'robin@example.com', null],
            'a phone number' => ['07700 900123', 'robin@example.com', null],
            'an international phone number' => ['+44 (0)7700-900123', 'robin@example.com', null],
            'a name with a number in it' => ['Robin 2', 'robin@example.com', 'Robin 2'],
            'a TrashNothing member keeps their name' => ['07700900123', 'robin-g12@user.trashnothing.com', '07700900123'],
        ];
    }

    public function test_display_name_kept_for_official_freegle_address(): void
    {
        // Freegle's own mailboxes are ordinary users, and "Freegle Support" is
        // exactly the name the impersonation check catches. Holding one of the
        // configured Freegle addresses makes the name genuine.
        $official = $this->uniqueEmail('support');
        config(['freegle.mail.support_addr' => $official]);

        $user = $this->createTestUser([
            'fullname' => 'Freegle Support',
            'email_preferred' => $official,
        ]);
        $impostor = $this->createTestUser(['fullname' => 'Freegle Support']);

        $this->assertEquals('Freegle Support', $user->display_name);
        $this->assertEquals('A freegler', $impostor->display_name);
    }

    public function test_is_tn_returns_true_for_trashnothing_user(): void
    {
        $user = User::create([
            'fullname' => 'TN User',
            'added' => now(),
        ]);

        // Use unique prefix but TN domain to test isTN() detection.
        UserEmail::create([
            'userid' => $user->id,
            'email' => 'user_' . uniqid('', true) . '@user.trashnothing.com',
            'preferred' => 1,
            'added' => now(),
        ]);

        $this->assertTrue($user->fresh()->isTN());
    }

    public function test_is_tn_returns_false_for_regular_user(): void
    {
        $user = $this->createTestUser();

        $this->assertFalse($user->isTN());
    }

    public function test_is_lj_returns_true_when_ljuserid_set(): void
    {
        $user = User::create([
            'fullname' => 'LJ User',
            'added' => now(),
            'ljuserid' => 12345,
        ]);

        $this->assertTrue($user->fresh()->isLJ());
    }

    public function test_is_lj_returns_false_when_ljuserid_null(): void
    {
        $user = $this->createTestUser();

        $this->assertFalse($user->isLJ());
    }

    public function test_notifs_on_emailmine_always_false_for_tn_user(): void
    {
        // TN user with emailmine explicitly enabled in settings — the guard
        // must still return false because a self-copy is delivered back to
        // themselves via the TN proxy address.
        $user = User::create([
            'fullname' => 'TN User',
            'added' => now(),
            'settings' => [
                'notifications' => ['emailmine' => true],
            ],
        ]);
        UserEmail::create([
            'userid' => $user->id,
            'email' => 'user_'.uniqid('', true).'@user.trashnothing.com',
            'preferred' => 1,
            'added' => now(),
        ]);

        $this->assertFalse($user->fresh()->notifsOn(User::NOTIFS_EMAIL_MINE));
    }

    public function test_notifs_on_emailmine_always_false_for_lj_user(): void
    {
        // LJ user with emailmine explicitly enabled — same rationale as TN.
        $user = User::create([
            'fullname' => 'LJ User',
            'added' => now(),
            'ljuserid' => 67890,
            'settings' => [
                'notifications' => ['emailmine' => true],
            ],
        ]);

        $this->assertFalse($user->fresh()->notifsOn(User::NOTIFS_EMAIL_MINE));
    }

    public function test_notifs_on_email_still_honoured_for_tn_user(): void
    {
        // The TN/LJ guard only covers emailmine — ordinary email notifications
        // must still respect the stored setting.
        $user = User::create([
            'fullname' => 'TN User',
            'added' => now(),
            'settings' => [
                'notifications' => ['email' => false, 'emailmine' => true],
            ],
        ]);
        UserEmail::create([
            'userid' => $user->id,
            'email' => 'user_'.uniqid('', true).'@user.trashnothing.com',
            'preferred' => 1,
            'added' => now(),
        ]);

        $this->assertFalse($user->fresh()->notifsOn(User::NOTIFS_EMAIL));
    }

    public function test_notifs_on_returns_default_true_for_email(): void
    {
        $user = User::create([
            'fullname' => 'Test',
            'added' => now(),
        ]);

        $this->assertTrue($user->notifsOn(User::NOTIFS_EMAIL));
    }

    public function test_notifs_on_returns_default_false_for_emailmine(): void
    {
        $user = User::create([
            'fullname' => 'Test',
            'added' => now(),
        ]);

        $this->assertFalse($user->notifsOn(User::NOTIFS_EMAIL_MINE));
    }

    public function test_notifs_on_returns_default_true_for_push(): void
    {
        $user = User::create([
            'fullname' => 'Test',
            'added' => now(),
        ]);

        $this->assertTrue($user->notifsOn(User::NOTIFS_PUSH));
    }

    public function test_notifs_on_respects_user_settings(): void
    {
        $user = User::create([
            'fullname' => 'Test',
            'added' => now(),
            'settings' => [
                'notifications' => [
                    'email' => false,
                    'emailmine' => true,
                    'push' => false,
                ],
            ],
        ]);

        $this->assertFalse($user->notifsOn(User::NOTIFS_EMAIL));
        $this->assertTrue($user->notifsOn(User::NOTIFS_EMAIL_MINE));
        $this->assertFalse($user->notifsOn(User::NOTIFS_PUSH));
    }

    public function test_notifs_on_with_group_checks_moderator_status(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, ['role' => Membership::ROLE_MODERATOR]);

        // Should return true because user is a moderator of the group.
        $this->assertTrue($user->notifsOn(User::NOTIFS_EMAIL, $group->id));
    }

    public function test_notifs_on_with_group_returns_false_for_non_moderator(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, ['role' => Membership::ROLE_MEMBER]);

        // Should return false because user is not a moderator.
        $this->assertFalse($user->notifsOn(User::NOTIFS_EMAIL, $group->id));
    }

    public function test_get_lat_lng_returns_null_without_last_location(): void
    {
        $user = User::create([
            'fullname' => 'Test',
            'added' => now(),
            'lastlocation' => null,
        ]);

        [$lat, $lng] = $user->getLatLng();

        $this->assertNull($lat);
        $this->assertNull($lng);
    }

    public function test_get_job_ads_returns_empty_collection_without_location(): void
    {
        $user = User::create([
            'fullname' => 'Test',
            'added' => now(),
            'lastlocation' => null,
        ]);

        $result = $user->getJobAds();

        $this->assertIsArray($result);
        $this->assertArrayHasKey('jobs', $result);
        $this->assertArrayHasKey('location', $result);
        $this->assertTrue($result['jobs']->isEmpty());
        $this->assertNull($result['location']);
    }

    public function test_get_job_ads_suppressed_for_recent_donor(): void
    {
        // A located user who donated recently is ad-free, matching the website.
        $locId = DB::table('locations')->insertGetId([
            'name' => 'EH1 1AA',
            'type' => 'Postcode',
            'lat' => 55.9533,
            'lng' => -3.1883,
        ]);
        $user = User::create(['fullname' => 'Donor', 'added' => now(), 'lastlocation' => $locId]);
        DB::table('users_donations')->insert([
            'userid' => $user->id,
            'timestamp' => now()->subDays(5),
            'GrossAmount' => 10,
        ]);

        $this->assertTrue($user->isAdFree());
        $this->assertTrue($user->getJobAds()['jobs']->isEmpty());
    }

    public function test_is_ad_free_false_for_old_or_no_donation(): void
    {
        $user = User::create(['fullname' => 'Old donor', 'added' => now()]);
        $this->assertFalse($user->isAdFree(), 'no donation → not ad-free');

        DB::table('users_donations')->insert([
            'userid' => $user->id,
            'timestamp' => now()->subDays(60), // beyond the 31-day window
            'GrossAmount' => 10,
        ]);
        $this->assertFalse($user->isAdFree(), 'old donation → not ad-free');
    }

    public function test_get_profile_image_url_returns_null_without_image(): void
    {
        $user = $this->createTestUser();

        $result = $user->getProfileImageUrl();

        $this->assertNull($result);
    }

    public function test_get_profile_image_url_returns_image_by_default(): void
    {
        $user = $this->createTestUser();
        UserImage::create([
            'userid' => $user->id,
            'url' => 'https://example.com/harvested.jpg',
            'default' => 0,
        ]);

        $this->assertEquals('https://example.com/harvested.jpg', $user->getProfileImageUrl());
    }

    public function test_get_profile_image_url_returns_image_when_useprofile_true(): void
    {
        $user = $this->createTestUser();
        $user->settings = ['useprofile' => true];
        $user->save();
        UserImage::create([
            'userid' => $user->id,
            'url' => 'https://example.com/harvested.jpg',
            'default' => 0,
        ]);

        $this->assertEquals('https://example.com/harvested.jpg', $user->getProfileImageUrl());
    }

    public function test_get_profile_image_url_null_when_useprofile_false(): void
    {
        // Matches iznik-server-go GetProfileRecord: a user who has turned off
        // "use profile picture" (an anonymous profile on the website) must not
        // have their image used in emails either.
        $user = $this->createTestUser();
        $user->settings = ['useprofile' => false];
        $user->save();
        UserImage::create([
            'userid' => $user->id,
            'url' => 'https://example.com/harvested.jpg',
            'default' => 0,
        ]);

        $this->assertNull($user->getProfileImageUrl());
    }

    public function test_get_profile_image_url_null_when_user_deleted(): void
    {
        // Matches iznik-server-go: deleted users' profiles are suppressed.
        $user = $this->createTestUser();
        $user->deleted = now();
        $user->save();
        UserImage::create([
            'userid' => $user->id,
            'url' => 'https://example.com/harvested.jpg',
            'default' => 0,
        ]);

        $this->assertNull($user->getProfileImageUrl());
    }

    public function test_get_user_key_creates_new_key(): void
    {
        $user = $this->createTestUser();

        $key = $user->getUserKey();

        $this->assertNotEmpty($key);
        $this->assertEquals(32, strlen($key)); // 16 bytes = 32 hex chars
    }

    public function test_get_user_key_returns_existing_key(): void
    {
        $user = $this->createTestUser();

        $key1 = $user->getUserKey();
        $key2 = $user->getUserKey();

        $this->assertEquals($key1, $key2);
    }

    public function test_list_unsubscribe_url_returns_the_account_unsubscribe_link(): void
    {
        $user = $this->createTestUser();

        $result = $user->listUnsubscribeUrl();

        $this->assertStringContainsString('/one-click-unsubscribe/', $result);
        $this->assertStringContainsString((string) $user->id, $result);
    }

    public function test_email_tracking_relationship(): void
    {
        $user = $this->createTestUser();

        $this->assertEquals(0, $user->emailTracking()->count());
    }

    public function test_login_link_constant(): void
    {
        $this->assertEquals('Link', User::LOGIN_LINK);
    }

    /**
     * Tests for internal email filtering in getEmailPreferred.
     * These verify that iznik-batch matches the legacy V1 PHP implementation's behavior.
     */

    public function test_email_preferred_excludes_users_ilovefreegle_domain(): void
    {
        $user = User::create([
            'fullname' => 'Test User',
            'added' => now(),
        ]);

        // Create an internal email marked as preferred.
        UserEmail::create([
            'userid' => $user->id,
            'email' => 'test-' . uniqid() . '@users.ilovefreegle.org',
            'preferred' => 1,
            'added' => now(),
        ]);

        // Create a real external email.
        $externalEmail = 'external-' . uniqid() . '@gmail.com';
        UserEmail::create([
            'userid' => $user->id,
            'email' => $externalEmail,
            'preferred' => 0,
            'added' => now(),
        ]);

        // Should skip the internal email and return the external one.
        $this->assertEquals($externalEmail, $user->fresh()->email_preferred);
    }

    public function test_email_preferred_excludes_groups_ilovefreegle_domain(): void
    {
        $user = User::create([
            'fullname' => 'Test User',
            'added' => now(),
        ]);

        // Create a groups.ilovefreegle.org email marked as preferred.
        UserEmail::create([
            'userid' => $user->id,
            'email' => 'groupname-' . uniqid() . '@groups.ilovefreegle.org',
            'preferred' => 1,
            'added' => now(),
        ]);

        // Create a real external email.
        $externalEmail = 'external-' . uniqid() . '@hotmail.com';
        UserEmail::create([
            'userid' => $user->id,
            'email' => $externalEmail,
            'preferred' => 0,
            'added' => now(),
        ]);

        $this->assertEquals($externalEmail, $user->fresh()->email_preferred);
    }

    public function test_email_preferred_excludes_direct_ilovefreegle_domain(): void
    {
        $user = User::create([
            'fullname' => 'Test User',
            'added' => now(),
        ]);

        UserEmail::create([
            'userid' => $user->id,
            'email' => 'user-' . uniqid() . '@direct.ilovefreegle.org',
            'preferred' => 1,
            'added' => now(),
        ]);

        $externalEmail = 'external-' . uniqid() . '@yahoo.com';
        UserEmail::create([
            'userid' => $user->id,
            'email' => $externalEmail,
            'preferred' => 0,
            'added' => now(),
        ]);

        $this->assertEquals($externalEmail, $user->fresh()->email_preferred);
    }

    public function test_email_preferred_excludes_republisher_freegle_domain(): void
    {
        $user = User::create([
            'fullname' => 'Test User',
            'added' => now(),
        ]);

        UserEmail::create([
            'userid' => $user->id,
            'email' => 'feed-' . uniqid() . '@republisher.freegle.in',
            'preferred' => 1,
            'added' => now(),
        ]);

        $externalEmail = 'external-' . uniqid() . '@outlook.com';
        UserEmail::create([
            'userid' => $user->id,
            'email' => $externalEmail,
            'preferred' => 0,
            'added' => now(),
        ]);

        $this->assertEquals($externalEmail, $user->fresh()->email_preferred);
    }

    public function test_email_preferred_excludes_yahoogroups_domain(): void
    {
        $user = User::create([
            'fullname' => 'Test User',
            'added' => now(),
        ]);

        UserEmail::create([
            'userid' => $user->id,
            'email' => 'oldgroup-' . uniqid() . '@yahoogroups.com',
            'preferred' => 1,
            'added' => now(),
        ]);

        $externalEmail = 'external-' . uniqid() . '@protonmail.com';
        UserEmail::create([
            'userid' => $user->id,
            'email' => $externalEmail,
            'preferred' => 0,
            'added' => now(),
        ]);

        $this->assertEquals($externalEmail, $user->fresh()->email_preferred);
    }

    public function test_email_preferred_returns_null_when_all_emails_are_internal(): void
    {
        $user = User::create([
            'fullname' => 'Test User',
            'added' => now(),
        ]);

        // Only internal emails.
        UserEmail::create([
            'userid' => $user->id,
            'email' => 'user1-' . uniqid() . '@users.ilovefreegle.org',
            'preferred' => 1,
            'added' => now(),
        ]);

        UserEmail::create([
            'userid' => $user->id,
            'email' => 'group1-' . uniqid() . '@groups.ilovefreegle.org',
            'preferred' => 0,
            'added' => now(),
        ]);

        $this->assertNull($user->fresh()->email_preferred);
    }

    public function test_is_internal_email_detects_users_domain(): void
    {
        $this->assertTrue(User::isInternalEmail('test@users.ilovefreegle.org'));
        $this->assertTrue(User::isInternalEmail('TEST@USERS.ILOVEFREEGLE.ORG'));
    }

    public function test_is_internal_email_detects_groups_domain(): void
    {
        $this->assertTrue(User::isInternalEmail('testgroup@groups.ilovefreegle.org'));
    }

    public function test_is_internal_email_detects_direct_domain(): void
    {
        $this->assertTrue(User::isInternalEmail('user@direct.ilovefreegle.org'));
    }

    public function test_is_internal_email_detects_republisher_domain(): void
    {
        $this->assertTrue(User::isInternalEmail('feed@republisher.freegle.in'));
    }

    public function test_is_internal_email_detects_modtools(): void
    {
        // modtools.org is our own site: no MX, and an A record pointing at a
        // static web host. Postfix falls back to that per RFC, tries port 25
        // against a web server and times out - transient by SMTP rules, so it
        // retried for the full queue lifetime and expired without ever marking
        // anyone bouncing. On 2026-08-19 that was 551 queued messages to 67
        // addresses, and one bot account had been accumulating them since
        // February.
        $this->assertTrue(User::isInternalEmail('modbot@modtools.org'));
        $this->assertTrue(User::isInternalEmail('confirmmod-be79042a7595c01@modtools.org'));
        $this->assertTrue(User::isInternalEmail('MODBOT@MODTOOLS.ORG'));
    }

    public function test_is_internal_email_detects_yahoogroups(): void
    {
        $this->assertTrue(User::isInternalEmail('group@yahoogroups.com'));
        $this->assertTrue(User::isInternalEmail('group@yahoogroups.co.uk'));
    }

    public function test_is_internal_email_allows_external_addresses(): void
    {
        $this->assertFalse(User::isInternalEmail('user@gmail.com'));
        $this->assertFalse(User::isInternalEmail('user@yahoo.com'));
        $this->assertFalse(User::isInternalEmail('user@hotmail.com'));
        $this->assertFalse(User::isInternalEmail('user@example.org'));
    }

    public function test_is_internal_email_is_case_insensitive(): void
    {
        $this->assertTrue(User::isInternalEmail('TEST@USERS.ILOVEFREEGLE.ORG'));
        $this->assertTrue(User::isInternalEmail('Test@Users.ILoveFreegle.Org'));
        $this->assertTrue(User::isInternalEmail('group@YAHOOGROUPS.COM'));
    }
}
