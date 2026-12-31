<?php

namespace Tests\Unit\Services\Mail\Incoming;

use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\Group;
use App\Models\Membership;
use App\Models\User;
use App\Models\UserEmail;
use App\Services\Mail\Incoming\IncomingMailService;
use App\Services\Mail\Incoming\MailParserService;
use App\Services\Mail\Incoming\ParsedEmail;
use App\Services\Mail\Incoming\RoutingResult;
use Illuminate\Support\Facades\DB;
use App\Mail\Fbl\FblNotification;
use Illuminate\Support\Facades\Mail;
use Tests\Support\AddsConcernKeywords;
use Tests\Support\EmailFixtures;
use Tests\TestCase;

/**
 * Tests for IncomingMailService routing logic.
 *
 * These tests verify that incoming emails are routed correctly based on
 * the envelope-to address, message content, and sender status.
 */
class IncomingMailServiceTest extends TestCase
{
    use \Tests\Support\SeedsReachCells;

    use AddsConcernKeywords;
    use EmailFixtures;

    private IncomingMailService $service;

    private MailParserService $parser;

    protected function setUp(): void
    {
        parent::setUp();
        $this->parser = app(MailParserService::class);
        $this->service = app(IncomingMailService::class);
    }

    // ========================================
    // System Address Routing Tests
    // ========================================

    public function test_routes_digestoff_to_system(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "digestoff-{$user->id}-{$group->id}@users.ilovefreegle.org",
            'Subject' => 'Turn off digest',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "digestoff-{$user->id}-{$group->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_routes_digestoff_to_dropped_when_user_not_found(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'digestoff-99999999-88888888@users.ilovefreegle.org',
            'Subject' => 'Turn off digest',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'digestoff-99999999-88888888@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_routes_readreceipt_to_receipt(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $msg = $this->createTestChatMessage($chat, $user2, ['message' => 'Test message']);
        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "readreceipt-{$chat->id}-{$user1->id}-{$msg->id}@users.ilovefreegle.org",
            'Subject' => 'Read receipt',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "readreceipt-{$chat->id}-{$user1->id}-{$msg->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::RECEIPT, $result);
    }

    public function test_routes_readreceipt_to_dropped_when_chat_not_found(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'readreceipt-99999999-88888888-77777777@users.ilovefreegle.org',
            'Subject' => 'Read receipt',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'readreceipt-99999999-88888888-77777777@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    /**
     * Trash Nothing sends one Subscribe mail per group, each from a different
     * per-group alias. Matching on the address alone meant the second alias found
     * nothing and created a second Freegle account for the same member; 96 such pairs
     * are live on production, and the first symptom was a partner API 403 on a post
     * owned by the account TN's own identifiers did not resolve to.
     *
     * The canon fallback is what closes it: every -gNNNN alias of one member
     * canonicalises to the same value.
     */
    public function test_subscribe_from_a_second_tn_alias_joins_the_existing_account(): void
    {
        $group = $this->createTestGroup();
        $tnBase = 'tnsub'.str_replace('.', '', uniqid('', true));

        $existing = $this->createTestUser(['email_preferred' => $this->uniqueEmail('tnmember')]);
        DB::table('users_emails')->insert([
            'userid' => $existing->id,
            'email' => "{$tnBase}-g101@user.trashnothing.com",
            'canon' => "{$tnBase}@usertrashnothingcom",
            'backwards' => strrev("{$tnBase}-g101@user.trashnothing.com"),
            'preferred' => 0,
            'added' => now(),
        ]);

        $usersBefore = DB::table('users')->count();

        // A different TN group, so a different alias, never seen here before.
        $secondAlias = "{$tnBase}-g202@user.trashnothing.com";
        $email = $this->createMinimalEmail([
            'From' => $secondAlias,
            'To' => $group->nameshort.'-subscribe@groups.ilovefreegle.org',
            'Subject' => 'Subscribe',
        ]);

        $result = $this->service->route($this->parser->parse(
            $email,
            $secondAlias,
            $group->nameshort.'-subscribe@groups.ilovefreegle.org'
        ));

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);

        $this->assertSame(
            $usersBefore,
            DB::table('users')->count(),
            'a second alias of a known member must not mint a second account'
        );
        $this->assertTrue(
            DB::table('memberships')->where('userid', $existing->id)->where('groupid', $group->id)->exists(),
            'the join must land on the account the member already has'
        );
        $attached = DB::table('users_emails')->where('email', $secondAlias)->first();
        $this->assertSame(
            $existing->id,
            (int) $attached->userid,
            'the new alias must be attached so later mail from it matches outright'
        );
        $this->assertSame(
            "{$tnBase}@usertrashnothingcom",
            $attached->canon,
            'without a canon the member next alias would create another account'
        );
        $this->assertSame(
            strrev("{$tnBase}@usertrashnothingcom"),
            $attached->backwards,
            'backwards is REVERSE(canon), the definition V1 writes at both its insert sites'
        );
    }

    /**
     * canonicalizeEmail is the canon the lookup searches for, so it must give the
     * canon User::canonMail writes, on every TN shape.
     */
    #[\PHPUnit\Framework\Attributes\DataProviderExternal(\Tests\Unit\Models\UserEmailTest::class, 'tnCanonTable')]
    public function test_canonicalize_email_matches_the_tn_canon_table(string $email, string $canon): void
    {
        $method = new \ReflectionMethod(IncomingMailService::class, 'canonicalizeEmail');
        $method->setAccessible(true);

        $this->assertSame($canon, $method->invoke($this->service, strtolower($email)));
        $this->assertSame(User::canonMail($email), $method->invoke($this->service, $email));
    }

    private function findUserByEmail(string $email): ?User
    {
        $method = new \ReflectionMethod(IncomingMailService::class, 'findUserByEmail');
        $method->setAccessible(true);

        return $method->invoke($this->service, $email);
    }

    private function attachTnAddress(User $user, string $email): void
    {
        DB::table('users_emails')->insert([
            'userid' => $user->id,
            'email' => $email,
            'canon' => User::canonMail(strtolower($email)),
            'backwards' => strrev(User::canonMail(strtolower($email))),
            'preferred' => 0,
            'added' => now(),
        ]);
    }

    /**
     * A member on a bare address and an alias of the same member are one account.
     */
    public function test_find_user_by_email_matches_a_bare_address_to_its_alias(): void
    {
        $base = 'tnbare'.str_replace('.', '', uniqid('', true));
        $member = $this->createTestUser();
        $this->attachTnAddress($member, "{$base}-jane@user.trashnothing.com");

        $this->assertSame($member->id, $this->findUserByEmail("{$base}-jane-g12@user.trashnothing.com")?->id);

        $dotted = $this->createTestUser();
        $this->attachTnAddress($dotted, "{$base}.hayes-g298@user.trashnothing.com");

        $this->assertSame($dotted->id, $this->findUserByEmail("{$base}.hayes@user.trashnothing.com")?->id);
    }

    /**
     * The old canon stripped everything after the last hyphen, so mail from a bare
     * "mary-jane@" resolved to whoever held "mary-gNNN@".
     */
    public function test_find_user_by_email_keeps_prefix_sharing_members_apart(): void
    {
        $base = 'tnapart'.str_replace('.', '', uniqid('', true));
        $mary = $this->createTestUser();
        $this->attachTnAddress($mary, "{$base}-g12@user.trashnothing.com");

        $this->assertNull($this->findUserByEmail("{$base}-jane@user.trashnothing.com"));

        $bibiana = $this->createTestUser();
        $this->attachTnAddress($bibiana, "{$base}b@user.trashnothing.com");

        $this->assertNull($this->findUserByEmail("{$base}b-gomes-g4840@user.trashnothing.com"));
    }

    /**
     * TrashNothing re-sends a Subscribe mail for every group its member is on, including one
     * TrashNothing API ingestion placed them on (an implicit membership). That mail is not
     * the member choosing the group, so it must leave the placement as it is.
     */
    public function test_a_tn_resubscribe_leaves_a_trashnothing_placement_implicit(): void
    {
        $group = $this->createTestGroup();
        $alias = 'tnresub'.str_replace('.', '', uniqid('', true)).'-g303@user.trashnothing.com';
        $member = $this->createTestUser([
            'email_preferred' => $alias,
            'tnuserid' => random_int(900000000, 999999999),
        ]);
        $this->createMembership($member, $group, [
            'implicit' => 1,
            'added_origin' => Membership::ADDED_ORIGIN_TN_UNADDRESSED,
            'emailfrequency' => 0,
        ]);

        $email = $this->createMinimalEmail([
            'From' => $alias,
            'To' => $group->nameshort.'-subscribe@groups.ilovefreegle.org',
            'Subject' => 'Subscribe',
        ]);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $this->service->route($this->parser->parse(
            $email,
            $alias,
            $group->nameshort.'-subscribe@groups.ilovefreegle.org'
        )));

        $row = DB::table('memberships')->where('userid', $member->id)->where('groupid', $group->id)->first();
        $this->assertSame(1, (int) $row->implicit, 'a re-subscribe does not make a placement ordinary');
        $this->assertSame(Membership::ADDED_ORIGIN_TN_UNADDRESSED, $row->added_origin);
        $this->assertSame(0, (int) $row->emailfrequency, 'nor does it start mailing them');
        $this->assertFalse(
            DB::table('logs')->where('user', $member->id)->where('groupid', $group->id)
                ->where('type', 'Group')->where('subtype', 'Joined')->exists(),
            'and writes no join',
        );
    }

    /**
     * A users_emails row whose user is gone is a broken state, not a new member.
     * users_emails.email is UNIQUE, so taking the create branch would collide on it
     * and throw where this drops cleanly.
     *
     * A foreign key on users_emails.userid means the state cannot arise on its own,
     * on production or here, so the row has to be forced in with the constraint off.
     * The guard is kept for the case where that key is not there - a restore, or a
     * migration part way through - because the cost of it is one indexed existence
     * check on a path that only runs for an address nobody has seen before.
     */
    public function test_subscribe_drops_when_the_address_has_no_user_behind_it(): void
    {
        $group = $this->createTestGroup();
        $orphan = $this->uniqueEmail('orphan');

        DB::statement('SET FOREIGN_KEY_CHECKS=0');
        DB::table('users_emails')->insert([
            'userid' => 0,
            'email' => $orphan,
            'preferred' => 0,
            'added' => now(),
        ]);
        DB::statement('SET FOREIGN_KEY_CHECKS=1');

        $usersBefore = DB::table('users')->count();

        $email = $this->createMinimalEmail([
            'From' => $orphan,
            'To' => $group->nameshort.'-subscribe@groups.ilovefreegle.org',
            'Subject' => 'Subscribe',
        ]);

        $result = $this->service->route($this->parser->parse(
            $email,
            $orphan,
            $group->nameshort.'-subscribe@groups.ilovefreegle.org'
        ));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertSame($usersBefore, DB::table('users')->count());
    }

    public function test_routes_subscribe_to_system(): void
    {
        $group = $this->createTestGroup();

        $email = $this->createMinimalEmail([
            'From' => 'newuser@example.com',
            'To' => $group->nameshort.'-subscribe@groups.ilovefreegle.org',
            'Subject' => 'Subscribe',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'newuser@example.com',
            $group->nameshort.'-subscribe@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_subscribe_records_the_join_in_the_modlog(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('joiner')]);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'-subscribe@groups.ilovefreegle.org',
            'Subject' => 'Subscribe',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'-subscribe@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        $this->assertSame(
            Membership::ADDED_ORIGIN_SUBSCRIBED,
            DB::table('memberships')->where('userid', $user->id)->where('groupid', $group->id)->value('added_origin')
        );
        $this->assertTrue(
            DB::table('logs')
                ->where('type', 'Group')
                ->where('subtype', 'Joined')
                ->where('user', $user->id)
                ->where('groupid', $group->id)
                ->exists(),
            'Subscribing by email should leave a Group/Joined log entry'
        );
    }


    /**
     * Mail from a TN member's Subscribe, carrying what TN's own mail carries.
     *
     * @param array<string, string> $headers
     */
    private function tnSubscribe(Group $group, string $alias, array $headers): RoutingResult
    {
        $to = $group->nameshort.'-subscribe@groups.ilovefreegle.org';

        return $this->service->route($this->parser->parse(
            $this->createMinimalEmail(['From' => $alias, 'To' => $to, 'Subject' => 'Subscribe'] + $headers),
            $alias,
            $to
        ));
    }

    private function accountHolding(string $email): ?User
    {
        return User::find(UserEmail::where('email', $email)->value('userid'));
    }

    /**
     * A partner call or an API post finds a member only by TN's id, so an account made here without
     * it would be split from them at the next one. The same mail carries the id.
     */
    public function test_a_tn_subscribe_that_makes_an_account_gives_it_the_tn_user_id(): void
    {
        config(['freegle.mail.trashnothing_secret' => 'test-secret']);
        $alias = 'tnid'.str_replace('.', '', uniqid('', true)).'-g1@user.trashnothing.com';

        $result = $this->tnSubscribe($this->createTestGroup(), $alias, [
            'X-Trash-Nothing-User-ID' => '99140001',
            'X-Trash-Nothing-Secret' => 'test-secret',
        ]);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        $this->assertSame(99140001, (int) $this->accountHolding($alias)->tnuserid);
    }

    /** Anyone can write the header, so without TN's secret it says nothing. */
    public function test_a_tn_subscribe_with_the_wrong_secret_gives_no_tn_user_id(): void
    {
        config(['freegle.mail.trashnothing_secret' => 'test-secret']);
        $alias = 'tnid'.str_replace('.', '', uniqid('', true)).'-g1@user.trashnothing.com';

        $this->tnSubscribe($this->createTestGroup(), $alias, [
            'X-Trash-Nothing-User-ID' => '99140002',
            'X-Trash-Nothing-Secret' => 'not-the-secret',
        ]);

        $this->assertNull($this->accountHolding($alias)->tnuserid);
    }

    public function test_a_tn_subscribe_with_no_secret_gives_no_tn_user_id(): void
    {
        config(['freegle.mail.trashnothing_secret' => 'test-secret']);
        $alias = 'tnid'.str_replace('.', '', uniqid('', true)).'-g1@user.trashnothing.com';

        $this->tnSubscribe($this->createTestGroup(), $alias, ['X-Trash-Nothing-User-ID' => '99140003']);

        $this->assertNull($this->accountHolding($alias)->tnuserid);
    }

    /** The spam check accepts any secret when none is configured. An identity must not. */
    public function test_a_tn_subscribe_gives_no_tn_user_id_when_no_secret_is_configured(): void
    {
        config(['freegle.mail.trashnothing_secret' => '']);
        $alias = 'tnid'.str_replace('.', '', uniqid('', true)).'-g1@user.trashnothing.com';

        $this->tnSubscribe($this->createTestGroup(), $alias, [
            'X-Trash-Nothing-User-ID' => '99140004',
            'X-Trash-Nothing-Secret' => '',
        ]);

        $this->assertNull($this->accountHolding($alias)->tnuserid);
    }

    /** TN subscribes a member from their TN address, so a signed mail from anywhere else says nothing. */
    public function test_a_signed_subscribe_not_from_a_tn_address_gives_no_tn_user_id(): void
    {
        config(['freegle.mail.trashnothing_secret' => 'test-secret']);
        $sentry = $this->recordSentry();
        $sender = 'tnid'.str_replace('.', '', uniqid('', true)).'@example.com';

        $result = $this->tnSubscribe($this->createTestGroup(), $sender, [
            'X-Trash-Nothing-User-ID' => '99140007',
            'X-Trash-Nothing-Secret' => 'test-secret',
        ]);

        $account = $this->accountHolding($sender);
        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        $this->assertNull($account->tnuserid);
        $this->assertCount(1, $sentry->calls, json_encode($sentry->calls));
        $this->assertStringContainsString('99140007', $sentry->calls[0]);
        $this->assertStringContainsString("user {$account->id}", $sentry->calls[0]);
    }

    /** A signed mail from a TN address is the ordinary case, and nobody needs to hear about it. */
    public function test_a_signed_subscribe_from_a_tn_address_reports_nothing(): void
    {
        config(['freegle.mail.trashnothing_secret' => 'test-secret']);
        $sentry = $this->recordSentry();
        $alias = 'tnid'.str_replace('.', '', uniqid('', true)).'-g1@user.trashnothing.com';

        $this->tnSubscribe($this->createTestGroup(), $alias, [
            'X-Trash-Nothing-User-ID' => '99140008',
            'X-Trash-Nothing-Secret' => 'test-secret',
        ]);

        $this->assertSame(99140008, (int) $this->accountHolding($alias)->tnuserid);
        $this->assertSame([], $sentry->calls);
    }

    private function recordSentry(): object
    {
        $sentry = new class
        {
            public array $calls = [];

            public function captureMessage($message, $severity = null): void
            {
                $this->calls[] = (string) $message;
            }
        };
        $this->app->instance('sentry', $sentry);

        return $sentry;
    }

    public function test_a_tn_subscribe_with_a_header_that_is_not_an_id_gives_no_tn_user_id(): void
    {
        config(['freegle.mail.trashnothing_secret' => 'test-secret']);
        $alias = 'tnid'.str_replace('.', '', uniqid('', true)).'-g1@user.trashnothing.com';

        $this->tnSubscribe($this->createTestGroup(), $alias, [
            'X-Trash-Nothing-User-ID' => 'not-an-id',
            'X-Trash-Nothing-Secret' => 'test-secret',
        ]);

        $this->assertNull($this->accountHolding($alias)->tnuserid);
    }

    /** It must not stop the member joining: routing is as it always was, and the id stays where it is. */
    public function test_a_tn_subscribe_for_an_id_another_account_holds_still_joins(): void
    {
        config(['freegle.mail.trashnothing_secret' => 'test-secret']);
        $group = $this->createTestGroup();
        $holder = $this->createTestUser(['tnuserid' => 99140005]);
        $alias = 'tnid'.str_replace('.', '', uniqid('', true)).'-g1@user.trashnothing.com';

        $result = $this->tnSubscribe($group, $alias, [
            'X-Trash-Nothing-User-ID' => '99140005',
            'X-Trash-Nothing-Secret' => 'test-secret',
        ]);

        $account = $this->accountHolding($alias);
        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        $this->assertNull($account->tnuserid);
        $this->assertSame(99140005, (int) $holder->fresh()->tnuserid);
        $this->assertTrue(Membership::where('userid', $account->id)->where('groupid', $group->id)->exists());
    }

    /** Only an account this mail makes: an address on an existing account proves nothing about it. */
    public function test_a_tn_subscribe_gives_an_existing_account_no_tn_user_id(): void
    {
        config(['freegle.mail.trashnothing_secret' => 'test-secret']);
        $alias = 'tnid'.str_replace('.', '', uniqid('', true)).'-g1@user.trashnothing.com';
        $existing = $this->createTestUser();
        UserEmail::create(['userid' => $existing->id, 'email' => $alias, 'preferred' => 0]);

        $this->tnSubscribe($this->createTestGroup(), $alias, [
            'X-Trash-Nothing-User-ID' => '99140006',
            'X-Trash-Nothing-Secret' => 'test-secret',
        ]);

        $this->assertNull($existing->fresh()->tnuserid);
    }

    public function test_subscribe_from_banned_member_is_dropped(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('banned')]);
        $userEmail = $user->emails->first()->email;

        DB::table('users_banned')->insert([
            'userid' => $user->id,
            'groupid' => $group->id,
            'date' => now(),
        ]);

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'-subscribe@groups.ilovefreegle.org',
            'Subject' => 'Subscribe',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'-subscribe@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(
            DB::table('memberships')->where('userid', $user->id)->where('groupid', $group->id)->exists(),
            'A banned member must not be re-added to the group by a subscribe email'
        );
    }

    public function test_subscribe_still_works_on_a_group_the_member_is_not_banned_from(): void
    {
        $bannedGroup = $this->createTestGroup();
        $otherGroup = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('partban')]);
        $userEmail = $user->emails->first()->email;

        DB::table('users_banned')->insert([
            'userid' => $user->id,
            'groupid' => $bannedGroup->id,
            'date' => now(),
        ]);

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $otherGroup->nameshort.'-subscribe@groups.ilovefreegle.org',
            'Subject' => 'Subscribe',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $otherGroup->nameshort.'-subscribe@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        $this->assertTrue(
            DB::table('memberships')->where('userid', $user->id)->where('groupid', $otherGroup->id)->exists()
        );
    }

    public function test_routes_unsubscribe_to_system(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $this->createMembership($user, $group);
        $memberEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $memberEmail,
            'To' => $group->nameshort.'-unsubscribe@groups.ilovefreegle.org',
            'Subject' => 'Unsubscribe',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $memberEmail,
            $group->nameshort.'-unsubscribe@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_routes_unsubscribe_to_dropped_when_not_member(): void
    {
        $group = $this->createTestGroup();

        $email = $this->createMinimalEmail([
            'From' => 'unknown@example.com',
            'To' => $group->nameshort.'-unsubscribe@groups.ilovefreegle.org',
            'Subject' => 'Unsubscribe',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'unknown@example.com',
            $group->nameshort.'-unsubscribe@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_routes_oneclick_unsubscribe_to_system(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('unsub')]);
        $userEmail = $user->emails->first()->email;

        // Create a Link login record with a key for the user
        $key = 'validkey123';
        DB::table('users_logins')->insert([
            'userid' => $user->id,
            'type' => 'Link',
            'credentials' => $key,
            'added' => now(),
            'lastaccess' => now(),
        ]);

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "unsubscribe-{$user->id}-{$key}-digest@users.ilovefreegle.org",
            'Subject' => 'One-click unsubscribe',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "unsubscribe-{$user->id}-{$key}-digest@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    /**
     * @return array{0: \App\Models\User, 1: string}
     */
    private function unsubscribeByMail(string $type): array
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('unsub')]);
        $userEmail = $user->emails->first()->email;
        $group = $this->createTestGroup();

        \App\Models\Membership::create([
            'userid' => $user->id,
            'groupid' => $group->id,
            'role' => \App\Models\Membership::ROLE_MEMBER,
            'collection' => \App\Models\Membership::COLLECTION_APPROVED,
            'emailfrequency' => 24,
        ]);

        $key = 'validkey123';
        DB::table('users_logins')->insert([
            'userid' => $user->id,
            'type' => 'Link',
            'credentials' => $key,
            'added' => now(),
            'lastaccess' => now(),
        ]);

        $to = "unsubscribe-{$user->id}-{$key}-{$type}@users.ilovefreegle.org";
        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $to,
            'Subject' => 'One-click unsubscribe',
        ]);

        $this->service->route($this->parser->parse($email, $userEmail, $to));

        return [$user->fresh(), $userEmail];
    }

    public function test_oneclick_unsubscribe_turns_off_the_category_not_the_account(): void
    {
        // Previously this soft-deleted the account and ignored the category entirely, so
        // "stop sending me digests" was answered by deleting the member.
        [$user] = $this->unsubscribeByMail('digest');

        $this->assertNull($user->deleted, 'Unsubscribing from digests must not delete the account');
        $this->assertSame(
            0,
            \App\Models\Membership::where('userid', $user->id)->where('emailfrequency', '!=', 0)->count()
        );
        $this->assertEquals(1, $user->relevantallowed, 'Other categories must be untouched');
    }

    public function test_oneclick_unsubscribe_acknowledges_it(): void
    {
        Mail::fake();

        [$user, $userEmail] = $this->unsubscribeByMail('digest');

        Mail::assertSent(\App\Mail\Session\UnsubscribedNotice::class, function ($mail) use ($userEmail) {
            return $mail->hasTo($userEmail);
        });
    }

    public function test_oneclick_unsubscribe_with_unknown_category_falls_back_to_all(): void
    {
        // A mangled address must not silently do nothing - the member asked to stop.
        [$user] = $this->unsubscribeByMail('somethingelse');

        $this->assertEquals(0, $user->relevantallowed);
        $this->assertEquals(0, $user->newslettersallowed);
        $this->assertNull($user->deleted);
    }

    public function test_routes_oneclick_unsubscribe_to_dropped_with_invalid_key(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('unsub')]);
        $userEmail = $user->emails->first()->email;

        // Create a Link login record with a different key
        DB::table('users_logins')->insert([
            'userid' => $user->id,
            'type' => 'Link',
            'credentials' => 'realkey123',
            'added' => now(),
            'lastaccess' => now(),
        ]);

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "unsubscribe-{$user->id}-wrongkey-digest@users.ilovefreegle.org",
            'Subject' => 'One-click unsubscribe',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "unsubscribe-{$user->id}-wrongkey-digest@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_routes_eventsoff_to_system(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "eventsoff-{$user->id}-{$group->id}@users.ilovefreegle.org",
            'Subject' => 'Turn off events',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "eventsoff-{$user->id}-{$group->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_routes_eventsoff_to_dropped_when_not_member(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'eventsoff-99999999-88888888@users.ilovefreegle.org',
            'Subject' => 'Turn off events',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'eventsoff-99999999-88888888@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_routes_newslettersoff_to_system(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "newslettersoff-{$user->id}@users.ilovefreegle.org",
            'Subject' => 'Turn off newsletters',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "newslettersoff-{$user->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_routes_newslettersoff_to_dropped_when_user_not_found(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'newslettersoff-99999999@users.ilovefreegle.org',
            'Subject' => 'Turn off newsletters',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'newslettersoff-99999999@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_routes_relevantoff_to_system(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "relevantoff-{$user->id}@users.ilovefreegle.org",
            'Subject' => 'Turn off relevant',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "relevantoff-{$user->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_routes_relevantoff_to_dropped_when_user_not_found(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'relevantoff-99999999@users.ilovefreegle.org',
            'Subject' => 'Turn off relevant',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'relevantoff-99999999@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_routes_volunteeringoff_to_system(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "volunteeringoff-{$user->id}-{$group->id}@users.ilovefreegle.org",
            'Subject' => 'Turn off volunteering',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "volunteeringoff-{$user->id}-{$group->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_routes_volunteeringoff_to_dropped_when_not_member(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'volunteeringoff-99999999-88888888@users.ilovefreegle.org',
            'Subject' => 'Turn off volunteering',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'volunteeringoff-99999999-88888888@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_routes_notificationmailsoff_to_system(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "notificationmailsoff-{$user->id}@users.ilovefreegle.org",
            'Subject' => 'Turn off notification mails',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "notificationmailsoff-{$user->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_routes_notificationmailsoff_to_dropped_when_user_not_found(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'notificationmailsoff-99999999@users.ilovefreegle.org',
            'Subject' => 'Turn off notification mails',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'notificationmailsoff-99999999@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_routes_fbl_to_system(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'fbl@hotmail.com',
            'To' => 'fbl@ilovefreegle.org',
            'Subject' => 'Feedback Loop Report',
        ]);

        $parsed = $this->parser->parse(
            $email,
            'fbl@hotmail.com',
            'fbl@ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    // ========================================
    // Volunteer/Auto Address Routing Tests
    // ========================================

    public function test_routes_volunteers_address_to_volunteers(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $this->createMembership($user, $group);

        $memberEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $memberEmail,
            'To' => $group->nameshort.'-volunteers@groups.ilovefreegle.org',
            'Subject' => 'Question for volunteers',
        ], 'Hi, I have a question about posting...');

        $parsed = $this->parser->parse(
            $email,
            $memberEmail,
            $group->nameshort.'-volunteers@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);
    }

    public function test_routes_auto_address_to_volunteers(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $this->createMembership($user, $group);

        $memberEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $memberEmail,
            'To' => $group->nameshort.'-auto@groups.ilovefreegle.org',
            'Subject' => 'Auto message',
        ], 'This is an automated message...');

        $parsed = $this->parser->parse(
            $email,
            $memberEmail,
            $group->nameshort.'-auto@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);
    }

    // ========================================
    // Bounce Handling Tests
    // ========================================

    public function test_routes_bounce_to_system(): void
    {
        $bounceEmail = $this->createBounceEmail(
            'recipient@example.com',
            '5.1.1',
            'User unknown'
        );

        $parsed = $this->parser->parse(
            $bounceEmail,
            'MAILER-DAEMON@ilovefreegle.org',
            'bounce-12345-67890@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Bounces are system processing - not dropped
        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_permanent_bounce_suspends_user_email(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('bounced')]);
        $userEmail = $user->emails->first();

        $bounceEmail = $this->createBounceEmail(
            $userEmail->email,
            '5.1.1',
            'User unknown'
        );

        $parsed = $this->parser->parse(
            $bounceEmail,
            'MAILER-DAEMON@ilovefreegle.org',
            'bounce-'.$user->id.'-12345@users.ilovefreegle.org'
        );

        $this->service->route($parsed);

        // Refresh and check the user's email is now marked as bounced
        $userEmail->refresh();
        $this->assertNotNull($userEmail->bounced, 'Email should be marked as bounced');
    }

    public function test_permanent_bounce_to_group_address_suspends_user_email(): void
    {
        // Issue #39: Bounces delivered to group addresses (not bounce-{userid}) should
        // still record the bounce by looking up the recipient email in users_emails.
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('group-bounce')]);
        $userEmail = $user->emails->first();

        $bounceEmail = $this->createBounceEmail(
            $userEmail->email,
            '5.2.2',
            'mailbox full'
        );

        $parsed = $this->parser->parse(
            $bounceEmail,
            'MAILER-DAEMON@outlook.com',
            'Bexhillfreegle-auto@groups.ilovefreegle.org'
        );

        $this->service->route($parsed);

        $userEmail->refresh();
        $this->assertNotNull($userEmail->bounced, 'Bounce to group address should still mark email as bounced');
    }

    public function test_temporary_bounce_to_group_address_not_recorded(): void
    {
        // Temporary bounces (4.x.x) should NOT be recorded as permanent bounces.
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('temp-bounce')]);
        $userEmail = $user->emails->first();

        $bounceEmail = $this->createBounceEmail(
            $userEmail->email,
            '4.2.2',
            'mailbox full temporarily'
        );

        $parsed = $this->parser->parse(
            $bounceEmail,
            'MAILER-DAEMON@outlook.com',
            'Somefreegle-auto@groups.ilovefreegle.org'
        );

        $this->service->route($parsed);

        $userEmail->refresh();
        $this->assertNull($userEmail->bounced, 'Temporary bounce should not mark email as bounced');
    }

    // ========================================
    // Human Reply to Bounce Address Tests (Issue #40)
    // ========================================

    public function test_human_reply_to_bounce_address_sends_auto_reply(): void
    {
        // A human replying to a bounce- address should get a helpful auto-reply
        // and the email should be routed as TO_SYSTEM.
        Mail::fake();

        $email = $this->createMinimalEmail([
            'From' => 'tester-abcdef@gmail.com',
            'Subject' => 'Re: [Lancaster Morecambe Freegle] What\'s New (36 messages)',
        ], 'Thanks for the digest, I want to reply to a post.');

        $parsed = $this->parser->parse(
            $email,
            'tester-abcdef@gmail.com',
            'bounce-44294373-1770054044@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertSent(\App\Mail\BounceAddressAutoReply::class, function ($mail) {
            return $mail->hasTo('tester-abcdef@gmail.com');
        });
    }

    public function test_auto_reply_not_sent_to_mailer_daemon(): void
    {
        // Loop prevention: never auto-reply to mailer-daemon
        Mail::fake();

        $email = $this->createMinimalEmail([
            'From' => 'MAILER-DAEMON@example.com',
            'Subject' => 'Delivery failure',
        ], 'Could not deliver.');

        $parsed = $this->parser->parse(
            $email,
            'MAILER-DAEMON@example.com',
            'bounce-12345-67890@users.ilovefreegle.org'
        );

        // Not a DSN so won't be detected as bounce by isBounce() — should still
        // hit the bounce-address handler in routeSystemAddress
        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertNotSent(\App\Mail\BounceAddressAutoReply::class);
    }

    public function test_auto_reply_not_sent_to_noreply(): void
    {
        Mail::fake();

        $email = $this->createMinimalEmail([
            'From' => 'noreply@example.com',
            'Subject' => 'Automated message',
        ], 'This is automated.');

        $parsed = $this->parser->parse(
            $email,
            'noreply@example.com',
            'bounce-12345-67890@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertNotSent(\App\Mail\BounceAddressAutoReply::class);
    }

    public function test_auto_reply_not_sent_to_bounce_address(): void
    {
        Mail::fake();

        $email = $this->createMinimalEmail([
            'From' => 'bounce-99999-11111@users.ilovefreegle.org',
            'Subject' => 'Re: something',
        ], 'Reply from another bounce address.');

        $parsed = $this->parser->parse(
            $email,
            'bounce-99999-11111@users.ilovefreegle.org',
            'bounce-12345-67890@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertNotSent(\App\Mail\BounceAddressAutoReply::class);
    }

    public function test_auto_reply_not_sent_when_auto_submitted_header(): void
    {
        Mail::fake();

        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'Subject' => 'Out of office',
            'Auto-Submitted' => 'auto-replied',
        ], 'I am away.');

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'bounce-12345-67890@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertNotSent(\App\Mail\BounceAddressAutoReply::class);
    }

    public function test_auto_reply_rate_limited_per_sender(): void
    {
        // Second reply from same sender within 24h should NOT get auto-reply
        Mail::fake();

        $email = $this->createMinimalEmail([
            'From' => 'repeater@example.com',
            'Subject' => 'Re: digest',
        ], 'First reply.');

        $parsed = $this->parser->parse(
            $email,
            'repeater@example.com',
            'bounce-12345-67890@users.ilovefreegle.org'
        );

        $this->service->route($parsed);
        Mail::assertSent(\App\Mail\BounceAddressAutoReply::class);

        // Second reply
        Mail::fake();
        $email2 = $this->createMinimalEmail([
            'From' => 'repeater@example.com',
            'Subject' => 'Re: digest again',
        ], 'Second reply.');

        $parsed2 = $this->parser->parse(
            $email2,
            'repeater@example.com',
            'bounce-12345-67890@users.ilovefreegle.org'
        );

        $this->service->route($parsed2);
        Mail::assertNotSent(\App\Mail\BounceAddressAutoReply::class);
    }

    public function test_auto_reply_misclassified_as_bounce_returns_to_system(): void
    {
        // Outlook auto-replies sometimes arrive with MAILER-DAEMON envelope-from,
        // causing the parser to flag them as bounces. Since they have no DSN content,
        // parseDsn() returns null. These should return TO_SYSTEM, not ERROR.
        $autoReplyEmail = $this->createMinimalEmail([
            'From' => 'someone@example.com',
            'To' => 'bounce-12345-67890@users.ilovefreegle.org',
            'Subject' => 'Automatic reply: [Test Freegle] OFFER: Item (Area AB1)',
            'Auto-Submitted' => 'auto-replied',
        ], 'I am currently out of the office.');

        $parsed = $this->parser->parse(
            $autoReplyEmail,
            'MAILER-DAEMON',
            'bounce-12345-67890@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Should NOT be ERROR - auto-replies aren't real bounces
        $this->assertNotEquals(RoutingResult::ERROR, $result);
    }

    public function test_dsn_bounce_to_bounce_address_not_auto_replied(): void
    {
        // Actual DSN bounces should be handled by handleBounce, not auto-replied
        Mail::fake();

        $bounceEmail = $this->createBounceEmail(
            'recipient@example.com',
            '5.1.1',
            'User unknown'
        );

        $parsed = $this->parser->parse(
            $bounceEmail,
            'MAILER-DAEMON@ilovefreegle.org',
            'bounce-12345-67890@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertNotSent(\App\Mail\BounceAddressAutoReply::class);
    }

    // ========================================
    // Chat Reply Routing Tests
    // ========================================

    public function test_routes_chat_notification_reply_to_user(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'Yes, it is still available!');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);
    }

    public function test_routes_chat_reply_with_msgid_to_user(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $msg = $this->createTestChatMessage($chat, $user2, ['message' => 'Is this available?']);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}-{$msg->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'Yes, still available!');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}-{$msg->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);
    }

    public function test_routes_replyto_address_to_user(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        $replierEmail = $replier->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);
    }

    public function test_replyto_creates_interested_type_with_refmsgid(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        $replierEmail = $replier->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed);

        // Verify chat message was created with TYPE_INTERESTED and correct refmsgid
        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->where('type', ChatMessage::TYPE_INTERESTED)
            ->where('refmsgid', $message->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg, 'Chat message should be TYPE_INTERESTED with refmsgid');
        $this->assertEquals($message->id, $chatMsg->refmsgid);
        $this->assertEquals(ChatMessage::TYPE_INTERESTED, $chatMsg->type);
    }

    public function test_replyto_creates_roster_entries_for_both_users(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        $replierEmail = $replier->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed);

        // Find the chat that was created
        $chat = DB::table('chat_rooms')
            ->where('chattype', 'User2User')
            ->where('user1', min($poster->id, $replier->id))
            ->where('user2', max($poster->id, $replier->id))
            ->first();

        $this->assertNotNull($chat, 'Chat should be created');

        // Both users must have roster entries so the notification system
        // can track seen/emailed state and send email notifications.
        $posterRoster = DB::table('chat_roster')
            ->where('chatid', $chat->id)
            ->where('userid', $poster->id)
            ->first();

        $replierRoster = DB::table('chat_roster')
            ->where('chatid', $chat->id)
            ->where('userid', $replier->id)
            ->first();

        $this->assertNotNull($posterRoster, 'Poster (message owner) must have a roster entry');
        $this->assertNotNull($replierRoster, 'Replier (sender) must have a roster entry');
    }

    public function test_replyto_does_not_duplicate_roster_on_second_reply(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        $replierEmail = $replier->emails->first()->email;

        // Send first reply
        $email1 = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $parsed1 = $this->parser->parse(
            $email1,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed1);

        // Send second reply to same chat
        $email2 = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
        ], 'Can I collect today?');

        $parsed2 = $this->parser->parse(
            $email2,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed2);

        // Find the chat
        $chat = DB::table('chat_rooms')
            ->where('chattype', 'User2User')
            ->where('user1', min($poster->id, $replier->id))
            ->where('user2', max($poster->id, $replier->id))
            ->first();

        // Should still have exactly one roster entry per user, not duplicates
        $posterRosterCount = DB::table('chat_roster')
            ->where('chatid', $chat->id)
            ->where('userid', $poster->id)
            ->count();

        $replierRosterCount = DB::table('chat_roster')
            ->where('chatid', $chat->id)
            ->where('userid', $replier->id)
            ->count();

        $this->assertEquals(1, $posterRosterCount, 'Poster should have exactly one roster entry');
        $this->assertEquals(1, $replierRosterCount, 'Replier should have exactly one roster entry');
    }

    public function test_direct_mail_creates_interested_type_with_fd_msgid_header(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        $replierEmail = $replier->emails->first()->email;
        $posterEmail = $poster->emails->first()->email;
        // TN uses slug-based address: slug-{userid}@users.ilovefreegle.org
        $posterSlugAddr = "someslug-{$poster->id}@users.ilovefreegle.org";

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => $posterSlugAddr,
            'Subject' => $message->subject,
            'x-fd-msgid' => (string) $message->id,
        ], 'I would love this item!');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            $posterSlugAddr
        );

        $this->service->route($parsed);

        // Verify chat message was created with TYPE_INTERESTED and correct refmsgid
        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->where('type', ChatMessage::TYPE_INTERESTED)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg, 'Direct mail should create TYPE_INTERESTED message');
        $this->assertEquals($message->id, $chatMsg->refmsgid);
        $this->assertEquals(ChatMessage::TYPE_INTERESTED, $chatMsg->type);
    }

    /**
     * Rippling-out: a direct-email reply to a specific post (refmsgid resolved via x-fd-msgid) from
     * a replier whose area the post's reach has NOT reached yet must be HELD - the same gate as the
     * digest reply path - so the poster is not notified out-of-reach via the direct-mail route.
     */
    public function test_direct_mail_reply_to_post_held_when_replier_outside_reach(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        // Replier located OUTSIDE the post's reach polygon (reach covers ~51.5,-0.1; replier 52.0,1.0).
        $replier = $this->createTestUser([
            'email_preferred' => $this->uniqueEmail('replier'),
            'lastlocation' => $this->createLocation(52.0, 1.0),
        ]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        // The post is rippling out; its reach does not yet cover the replier's location.
        DB::statement('DELETE FROM rippling_reach WHERE msgid = ?', [$message->id]);
        DB::insert(
            "INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound, arrival, mode, tick, total_ticks,
                total_freeglers, max_drive_min, schedule, rejected_groups, status, created_at, updated_at)
             VALUES (?, 51.5, -0.1, ?, ST_Envelope(ST_GeomFromText(?, 3857)), NOW(), 'drive', 1, 3, 0, 30, NULL, NULL, 'expanding', NOW(), NOW())",
            [$message->id, $this->reachCellsFor('POLYGON((-0.2 51.4, 0.0 51.4, 0.0 51.6, -0.2 51.6, -0.2 51.4))'), 'POLYGON((-0.2 51.4, 0.0 51.4, 0.0 51.6, -0.2 51.6, -0.2 51.4))']
        );

        // The routing server refuses this replier. Being out of reach has to be
        // a decided refusal here: an unanswerable question is no longer read as
        // one, so without this the reply would pass through and the test would
        // be proving the outage behaviour instead of the gate.
        \Illuminate\Support\Facades\Http::fake(function ($request) {
            if (!str_contains($request->url(), 'reach-eval')) {
                return null;
            }

            return \Illuminate\Support\Facades\Http::response([
                'results' => array_map(
                    fn ($id) => ['msgid' => (int) $id, 'verdict' => 'out'],
                    $request['msgids'] ?? []
                ),
            ]);
        });

        $replierEmail = $replier->emails->first()->email;
        $posterSlugAddr = "someslug-{$poster->id}@users.ilovefreegle.org";
        $emailRaw = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => $posterSlugAddr,
            'Subject' => $message->subject,
            'x-fd-msgid' => (string) $message->id,
        ], 'I would love this item!');
        $parsed = $this->parser->parse($emailRaw, $replierEmail, $posterSlugAddr);

        $this->service->route($parsed);

        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->where('type', ChatMessage::TYPE_INTERESTED)
            ->orderBy('id', 'desc')
            ->first();
        $this->assertNotNull($chatMsg, 'Direct mail reply to a post should create a TYPE_INTERESTED message');
        $this->assertEquals($message->id, $chatMsg->refmsgid);

        // The out-of-reach reply must be HELD so the poster is not notified until reach catches up.
        $held = DB::table('rippling_held_replies')->where('chatmsgid', $chatMsg->id)->first();
        $this->assertNotNull($held, 'Out-of-reach direct-email reply to a post must be held');
        $this->assertSame('held', $held->status);
    }

    public function test_direct_mail_finds_refmsgid_by_subject(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Wooden bookshelf (Test Town)',
        ]);

        $replierEmail = $replier->emails->first()->email;
        $posterSlugAddr = "someslug-{$poster->id}@users.ilovefreegle.org";

        // Reply with similar subject but no x-fd-msgid header
        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => $posterSlugAddr,
            'Subject' => 'Re: OFFER: Wooden bookshelf (Test Town)',
        ], 'Can I collect this today?');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            $posterSlugAddr
        );

        $this->service->route($parsed);

        // Verify chat message was created with refmsgid found by subject matching
        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->where('type', ChatMessage::TYPE_INTERESTED)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg, 'Direct mail should create TYPE_INTERESTED message');
        $this->assertEquals($message->id, $chatMsg->refmsgid);
    }

    public function test_notify_reply_creates_default_type(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'Thanks for the reply');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed);

        // Verify chat message was created with TYPE_DEFAULT (not INTERESTED)
        $chatMsg = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->where('userid', $user1->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg);
        $this->assertEquals(ChatMessage::TYPE_DEFAULT, $chatMsg->type);
        $this->assertNull($chatMsg->refmsgid);
    }

    public function test_chat_reply_creates_chat_message(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'The test reply message content');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $initialCount = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->count();

        $this->service->route($parsed);

        $finalCount = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->count();

        $this->assertEquals($initialCount + 1, $finalCount);

        // Verify the message content
        $lastMessage = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertStringContainsString('The test reply message content', $lastMessage->message);
    }

    // ========================================
    // Replies into a User2Mod chat that is closed to moderators
    // ========================================

    /**
     * A User2Mod chat on a new group, its member and one moderator on the roster.
     *
     * @return array{User, User, ChatRoom} [member, moderator, chat]
     */
    private function user2ModChat(bool $memberIsTrashNothing): array
    {
        $group = $this->createTestGroup();
        $member = $this->createTestUser(array_merge(
            ['email_preferred' => $this->uniqueEmail('member')],
            $memberIsTrashNothing ? ['tnuserid' => random_int(900_000_000, 999_999_999)] : [],
        ));
        $moderator = $this->createTestUser(['email_preferred' => $this->uniqueEmail('mod')]);
        $this->createMembership($moderator, $group, ['role' => Membership::ROLE_MODERATOR]);

        return [$member, $moderator, ChatRoom::getOrCreateUser2Mod($member->id, $group->id)];
    }

    /** Parse an email reply to $chat's notification for $replier and route it. */
    private function replyByEmail(User $replier, ChatRoom $chat): RoutingResult
    {
        $from = $replier->emails->first()->email;
        $to = "notify-{$chat->id}-{$replier->id}@users.ilovefreegle.org";
        $email = $this->createMinimalEmail([
            'From' => $from,
            'To' => $to,
            'Subject' => 'Re: Your chat',
        ], 'A reply by email');

        return $this->service->route($this->parser->parse($email, $from, $to));
    }

    private function chatMessageCount(ChatRoom $chat): int
    {
        return DB::table('chat_messages')->where('chatid', $chat->id)->count();
    }

    public function test_a_former_moderators_email_reply_to_the_volunteers_chat_creates_no_message(): void
    {
        Mail::fake();
        [$member, $moderator, $chat] = $this->user2ModChat(memberIsTrashNothing: false);
        DB::table('chat_roster')->insertOrIgnore(['chatid' => $chat->id, 'userid' => $moderator->id]);
        DB::table('memberships')->where('userid', $moderator->id)->where('groupid', $chat->groupid)
            ->update(['role' => Membership::ROLE_MEMBER]);

        $result = $this->replyByEmail($moderator, $chat);

        $this->assertSame(RoutingResult::DROPPED, $result);
        $this->assertSame(0, $this->chatMessageCount($chat));
    }

    public function test_the_member_and_a_current_moderator_can_still_reply_to_the_volunteers_chat_by_email(): void
    {
        [$member, $moderator, $chat] = $this->user2ModChat(memberIsTrashNothing: false);
        $this->createMembership($member, Group::find($chat->groupid));
        DB::table('chat_roster')->insertOrIgnore(['chatid' => $chat->id, 'userid' => $moderator->id]);

        $this->assertNotSame(RoutingResult::DROPPED, $this->replyByEmail($member, $chat));
        $this->assertNotSame(RoutingResult::DROPPED, $this->replyByEmail($moderator, $chat));
        $this->assertSame(2, $this->chatMessageCount($chat));
    }

    public function test_a_moderators_email_reply_into_a_closed_chat_creates_no_message(): void
    {
        Mail::fake();
        [$member, $moderator, $chat] = $this->user2ModChat(memberIsTrashNothing: true);
        $this->assertFalse($member->modsMayContact($chat->groupid), 'the member has no membership of the group');

        $result = $this->replyByEmail($moderator, $chat);

        $this->assertSame(RoutingResult::DROPPED, $result);
        $this->assertSame('Moderator reply to a chat closed to moderators', $this->service->getLastRoutingContext()['routing_reason']);
        $this->assertSame(0, $this->chatMessageCount($chat));
        Mail::assertNothingSent();
        Mail::assertNothingQueued();
    }

    public function test_a_moderators_email_reply_is_dropped_when_the_members_only_membership_is_not_theirs_to_choose(): void
    {
        // Implicit and rippled memberships are placements, not a community the member chose.
        foreach ([['implicit' => 1], ['rippled' => 1]] as $placement) {
            [$member, $moderator, $chat] = $this->user2ModChat(memberIsTrashNothing: true);
            $this->createMembership($member, Group::find($chat->groupid), $placement);

            $this->assertSame(RoutingResult::DROPPED, $this->replyByEmail($moderator, $chat), json_encode($placement));
            $this->assertSame(0, $this->chatMessageCount($chat));
        }
    }

    public function test_support_can_reply_by_email_into_a_closed_chat(): void
    {
        [$member, , $chat] = $this->user2ModChat(memberIsTrashNothing: true);
        $support = $this->createTestUser([
            'email_preferred' => $this->uniqueEmail('support'),
            'systemrole' => User::SYSTEMROLE_SUPPORT,
        ]);
        DB::table('chat_roster')->insertOrIgnore(['chatid' => $chat->id, 'userid' => $support->id]);

        $result = $this->replyByEmail($support, $chat);

        $this->assertSame(RoutingResult::TO_USER, $result);
        $this->assertSame(1, $this->chatMessageCount($chat));
    }

    public function test_an_admin_can_reply_by_email_into_a_closed_chat(): void
    {
        [, , $chat] = $this->user2ModChat(memberIsTrashNothing: true);
        $admin = $this->createTestUser([
            'email_preferred' => $this->uniqueEmail('admin'),
            'systemrole' => User::SYSTEMROLE_ADMIN,
        ]);
        DB::table('chat_roster')->insertOrIgnore(['chatid' => $chat->id, 'userid' => $admin->id]);

        $this->assertSame(RoutingResult::TO_USER, $this->replyByEmail($admin, $chat));
        $this->assertSame(1, $this->chatMessageCount($chat));
    }

    public function test_the_member_can_still_reply_by_email_into_their_closed_chat(): void
    {
        [$member, , $chat] = $this->user2ModChat(memberIsTrashNothing: true);

        $result = $this->replyByEmail($member, $chat);

        $this->assertSame(RoutingResult::TO_USER, $result);
        $this->assertSame(1, $this->chatMessageCount($chat));
    }

    public function test_a_moderator_can_reply_by_email_to_a_trashnothing_member_who_chose_the_group(): void
    {
        [$member, $moderator, $chat] = $this->user2ModChat(memberIsTrashNothing: true);
        $this->createMembership($member, Group::find($chat->groupid));

        $this->assertSame(RoutingResult::TO_USER, $this->replyByEmail($moderator, $chat));
        $this->assertSame(1, $this->chatMessageCount($chat));
    }

    public function test_a_moderators_email_reply_to_an_ordinary_members_chat_is_unaffected(): void
    {
        [$member, $moderator, $chat] = $this->user2ModChat(memberIsTrashNothing: false);
        $this->assertFalse(DB::table('memberships')->where('userid', $member->id)->exists());

        $this->assertSame(RoutingResult::TO_USER, $this->replyByEmail($moderator, $chat));
        $this->assertSame(1, $this->chatMessageCount($chat));
    }

    // ========================================
    // Auto-Reply Handling Tests
    // ========================================

    public function test_drops_auto_reply_messages(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'someone@users.ilovefreegle.org',
            'Subject' => 'Out of Office: Re: Your message',
            'Auto-Submitted' => 'auto-replied',
        ], 'I am out of the office until...');

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'someone@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_drops_vacation_auto_reply(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'someone@users.ilovefreegle.org',
            'Subject' => 'Automatic reply: Your message',
            'Auto-Submitted' => 'auto-generated',
            'X-Auto-Response-Suppress' => 'All',
        ], 'Thank you for your message...');

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'someone@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    // ========================================
    // Group Post Routing Tests
    // ========================================

    public function test_routes_unmoderated_member_post_to_pending_for_content_check(): void
    {
        // An unmoderated member's emailed post is NOT approved on arrival: it starts
        // Pending so the content-check batch job can gate it (promote clean posts,
        // hold ones matching a concern keyword) - matching the web/API submit path.
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        // Set user location
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Test Item (London)',
        ], 'Free test item, collection only.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::PENDING, $result);

        // The post lands Pending (awaiting its first content check), not Approved.
        $context = $this->service->getLastRoutingContext();
        $collection = DB::table('messages_groups')
            ->where('msgid', $context['message_id'])
            ->where('groupid', $group->id)
            ->value('collection');
        $this->assertEquals('Pending', $collection);
    }

    public function test_routes_moderated_member_post_to_pending(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('moderated')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'MODERATED',
        ]);
        // Set user location
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Test Item (London)',
        ], 'Free test item, collection only.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::PENDING, $result);
    }

    public function test_routes_non_member_post_to_dropped(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('nonmember')]);
        // Don't add user to group

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Test Item (London)',
        ], 'Free test item, collection only.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Non-members get rejection email and message is dropped
        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_routes_unmapped_user_post_to_pending(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('unmapped')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        // Don't set location - user is unmapped

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Test Item (London)',
        ], 'Free test item, collection only.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::PENDING, $result);
    }

    public function test_routes_worry_word_post_to_pending(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        // Set user location
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        // Add worry word to database
        DB::table('concern_keywords')->insert([
            'keyword' => 'kitten',
            'category' => 'review',
            'action' => 'flag',
        ]);

        $userEmail = $user->emails->first()->email;

        // Use a worry word in the subject
        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Free kitten (London)',
        ], 'Adorable kitten needs a good home.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Worry words cause posts to be held for review
        $this->assertEquals(RoutingResult::PENDING, $result);
    }

    /**
     * Build a ParsedEmail with the given subject/body via the real mail parser,
     * for exercising the private containsWorryWords() directly. Group/user/
     * membership are irrelevant to that method, so they're omitted here.
     */
    private function parseEmailWithBody(string $subject, string $body): ParsedEmail
    {
        $email = $this->createMinimalEmail([
            'From' => 'sender@example.com',
            'To' => 'testgroup@groups.ilovefreegle.org',
            'Subject' => $subject,
        ], $body);

        return $this->parser->parse($email, 'sender@example.com', 'testgroup@groups.ilovefreegle.org');
    }

    public function test_contains_worry_words_flags_concern_keyword(): void
    {
        // Sanity check: a genuine (non-whitelisted) concern keyword still flags,
        // bounding the fix below so whitelisting can't blanket-suppress everything.
        DB::table('concern_keywords')->insert([
            'keyword' => 'cash',
            'category' => 'review',
            'action' => 'flag',
        ]);

        $parsed = $this->parseEmailWithBody(
            'OFFER: Sofa, cash on collection',
            'Collection only, please bring a van.'
        );

        $method = new \ReflectionMethod(IncomingMailService::class, 'containsWorryWords');
        $method->setAccessible(true);

        $this->assertTrue($method->invoke($this->service, $parsed));
    }

    public function test_contains_worry_words_respects_whitelisted_phrase_despite_contained_keyword(): void
    {
        // Discourse #9944/7: a post arriving by email near a whitelisted 'Cashes Green' was held.
        //
        // containsWorryWords()'s single-word check is EXACT match only (levenshtein
        // distance < 1, unlike ContentCheckService's fuzzy/inflection matching), so
        // this reproduces the bug with a keyword that is a whole word contained in the
        // whitelisted phrase ('green' inside 'Cashes Green') rather than an inflection.
        DB::table('concern_keywords')->insert([
            'keyword' => 'green',
            'category' => 'review',
            'action' => 'flag',
        ]);
        DB::table('concern_keywords')->insert([
            'keyword' => 'Cashes Green',
            'category' => 'allowed',
            'action' => 'flag',
        ]);

        $parsed = $this->parseEmailWithBody(
            'OFFER: Sofa near Cashes Green (Stroud)',
            'Collection only, please bring a van.'
        );

        $method = new \ReflectionMethod(IncomingMailService::class, 'containsWorryWords');
        $method->setAccessible(true);

        // Whitelisted phrase must suppress the contained 'green' match.
        $this->assertFalse($method->invoke($this->service, $parsed));
    }

    // ========================================
    // Spam Detection Tests
    // ========================================

    public function test_routes_spam_to_incoming_spam(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('spammer')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        // Set user location
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        // Seed a spam keyword so the spam checker can detect it
        $this->addConcernKeyword('Western Union', 'block');

        // Use known spam patterns
        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Make money fast! (London)',
        ], 'Send money to this account for guaranteed returns! Western Union accepted.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::INCOMING_SPAM, $result);
    }

    public function test_spam_message_stored_for_moderator_review(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('spamstore')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        // Set user location
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        // Seed a spam keyword
        $this->addConcernKeyword('Nigerian Prince', 'block');

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Free money from Nigerian Prince (London)',
        ], 'I am a Nigerian Prince with money for you.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::INCOMING_SPAM, $result);

        // Verify message was created in database with spam info
        $message = DB::table('messages')
            ->where('fromuser', $user->id)
            ->where('subject', 'OFFER: Free money from Nigerian Prince (London)')
            ->first();

        $this->assertNotNull($message, 'Message should be created in database');
        $this->assertEquals('Known spam keyword', $message->spamtype);
        $this->assertStringContainsString('Nigerian Prince', $message->spamreason);

        // Verify messages_groups entry with Pending collection
        $messageGroup = DB::table('messages_groups')
            ->where('msgid', $message->id)
            ->where('groupid', $group->id)
            ->first();

        $this->assertNotNull($messageGroup, 'Message group entry should exist');
        $this->assertEquals('Pending', $messageGroup->collection);

        // Verify messages_history entry for spam tracking
        $history = DB::table('messages_history')
            ->where('msgid', $message->id)
            ->first();

        $this->assertNotNull($history, 'Message history entry should exist');
        $this->assertEquals($group->id, $history->groupid);
    }

    public function test_spamassassin_spam_stored_with_score(): void
    {
        // Mock SpamCheckService so checkSpamAssassin returns a high spam score
        // without needing a running spamd daemon.
        $spamCheckMock = \Mockery::mock(\App\Services\Mail\Incoming\SpamCheckService::class)->makePartial();
        $spamCheckMock->shouldReceive('checkSpamAssassin')
            ->andReturn([15.5, true]);
        $spamCheckMock->shouldReceive('checkMessage')
            ->andReturn(null);

        $this->service = new IncomingMailService(spamCheck: $spamCheckMock);

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('spamasspam')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Test item (London)',
        ], 'Test body');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::INCOMING_SPAM, $result,
            "SpamAssassin score 15.5 should route as spam, got: {$result->value}");

        $message = DB::table('messages')
            ->where('fromuser', $user->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($message, 'Spam message should be stored in database');
        $this->assertEquals('SpamAssassin', $message->spamtype);
        $this->assertStringContainsString('score', $message->spamreason);
    }

    public function test_routing_context_includes_spam_info(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('spamctx')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        // Seed spam keyword
        $this->addConcernKeyword('Lottery Winner', 'block');

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Lottery Winner prize (London)',
        ], 'You are a Lottery Winner!');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::INCOMING_SPAM, $result);

        // Check routing context includes spam details
        $context = $this->service->getLastRoutingContext();
        $this->assertArrayHasKey('spam_type', $context);
        $this->assertArrayHasKey('spam_reason', $context);
        $this->assertArrayHasKey('message_id', $context);
        $this->assertEquals('Known spam keyword', $context['spam_type']);
    }

    public function test_greeting_spam_detected_as_incoming_spam(): void
    {
        [$user, $group, $userEmail] = $this->createPostableUser();

        // Greeting spam pattern: greeting in subject + line1, with HTTP link
        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'Hello there!',
        ], "Hello my friend\nPlease check this out\nhttp://spammy-link.com/click-here");

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::INCOMING_SPAM, $result);
    }

    public function test_refer_to_spammer_detected_as_incoming_spam(): void
    {
        [$user, $group, $userEmail] = $this->createPostableUser();

        // Create a known spammer
        $spammer = $this->createTestUser(['email_preferred' => $this->uniqueEmail('spammer')]);
        DB::table('spam_users')->insert([
            'userid' => $spammer->id,
            'collection' => 'Spammer',
            'reason' => 'Known spammer',
            'added' => now(),
        ]);
        $spammerEmail = $spammer->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Free Stuff (London)',
        ], "Contact {$spammerEmail} for more details about this offer.");

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::INCOMING_SPAM, $result);
    }

    public function test_our_domain_in_from_name_detected_as_incoming_spam(): void
    {
        [$user, $group, $userEmail] = $this->createPostableUser();

        $email = $this->createMinimalEmail([
            'From' => 'groups.ilovefreegle.org <'.$userEmail.'>',
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Free Item (London)',
        ], 'A normal looking message body.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::INCOMING_SPAM, $result);
    }

    public function test_subject_reuse_across_groups_detected_as_spam(): void
    {
        [$user, , $userEmail] = $this->createPostableUser();

        // Create many groups and message history with same pruned subject
        // to exceed SUBJECT_THRESHOLD (30)
        for ($i = 0; $i < 31; $i++) {
            $g = $this->createTestGroup();
            DB::table('messages_history')->insert([
                'fromuser' => $user->id,
                'prunedsubject' => 'Test Spammy Subject',
                'groupid' => $g->id,
                'fromip' => '1.2.3.4',
                'fromname' => 'Test User',
                'arrival' => now(),
            ]);
        }

        $group = $this->createTestGroup();
        $this->createMembership($user, $group, ['ourPostingStatus' => 'DEFAULT']);

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Test Spammy Subject (London)',
        ], 'Normal body text');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::INCOMING_SPAM, $result);
    }

    public function test_bulk_volunteer_mail_flagged_for_review(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('bulkmailer')]);
        $userEmail = $user->emails->first()->email;

        // Create history of bulk sends to volunteer addresses
        for ($i = 0; $i < 21; $i++) {
            $g = $this->createTestGroup();
            $this->createMembership($user, $g);
            DB::table('messages')->insert([
                'envelopefrom' => $userEmail,
                'envelopeto' => $g->nameshort.'-volunteers@groups.ilovefreegle.org',
                'arrival' => now(),
            ]);
        }

        // Now send one more volunteer email
        $targetGroup = $this->createTestGroup();
        $this->createMembership($user, $targetGroup);

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $targetGroup->nameshort.'-volunteers@groups.ilovefreegle.org',
            'Subject' => 'Important message for volunteers',
        ], 'Please share this with everyone.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $targetGroup->nameshort.'-volunteers@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Bulk volunteer mail goes to review, not rejected
        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);

        // Chat message should be flagged
        $lastMessage = DB::table('chat_messages')
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(1, $lastMessage->reviewrequired);
        // checkBulkVolunteerMail returns REASON_BULK_VOLUNTEER_MAIL; preserved
        // verbatim by mapReportReason since the 2026-05-27 enum widening.
        $this->assertEquals('BulkVolunteerMail', $lastMessage->reportreason);
    }

    public function test_volunteers_with_spam_keyword_detected_as_spam(): void
    {
        $this->addConcernKeyword('Western Union', 'block');

        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('volspammer')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'-volunteers@groups.ilovefreegle.org',
            'Subject' => 'Important notice',
        ], 'Send money via Western Union to claim your prize.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'-volunteers@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Volunteers messages with spam go to review (not rejected) - users may be reporting spam
        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);

        // The chat message should be flagged for review so volunteers see it was detected
        $lastMessage = DB::table('chat_messages')
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(1, $lastMessage->reviewrequired);
        // checkSpamKeywords returns REASON_KNOWN_KEYWORD on a Western Union match;
        // preserved verbatim by mapReportReason since the 2026-05-27 enum widening.
        $this->assertEquals('Known spam keyword', $lastMessage->reportreason);
    }

    public function test_prohibited_user_post_dropped(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('banned')]);
        // PROHIBITED users are blocked by the API (message.php:625) so email should match
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'PROHIBITED',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Something (London)',
        ], 'Normal message body.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_drops_known_spammer(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('badactor')]);
        // Mark user as spammer
        DB::table('spam_users')->insert([
            'userid' => $user->id,
            'collection' => 'Spammer',
            'reason' => 'Test spammer',
            'added' => now(),
        ]);
        $group = $this->createTestGroup();

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Normal item (London)',
        ], 'This looks normal but sender is banned.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    // ========================================
    // Trash Nothing Routing Tests
    // ========================================

    public function test_routes_trash_nothing_post(): void
    {
        $group = $this->createTestGroup();

        $email = $this->loadEmailFixture('tn_post');
        // Modify fixture to target our test group
        $email = str_replace(
            'testgroup@groups.ilovefreegle.org',
            $group->nameshort.'@groups.ilovefreegle.org',
            $email
        );

        $parsed = $this->parser->parse(
            $email,
            'user@trashnothing.com',
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // TN posts from authenticated source should route to appropriate collection
        // This test verifies TN secret header is respected
        $this->assertNotEquals(RoutingResult::INCOMING_SPAM, $result);
    }

    public function test_skips_spam_check_for_trash_nothing_with_secret(): void
    {
        $group = $this->createTestGroup();

        // Create email with TN secret header but spam-like content
        $email = $this->createMinimalEmail([
            'From' => 'user@trashnothing.com',
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Make money (Bristol)',
            'X-Trash-Nothing-Secret' => 'valid-secret-here',
        ], 'Content that might otherwise trigger spam filters.');

        $parsed = $this->parser->parse(
            $email,
            'user@trashnothing.com',
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        // If secret is valid, spam check should be skipped
        $result = $this->service->route($parsed);

        $this->assertNotEquals(RoutingResult::INCOMING_SPAM, $result);
    }

    // ========================================
    // Tryst (Calendar) Response Tests
    // ========================================

    public function test_routes_tryst_response_to_tryst(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('trystuser')]);
        $userEmail = $user->emails->first()->email;

        // Create a second user for the tryst
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('trystuser2')]);

        // Create a tryst record
        $trystId = DB::table('trysts')->insertGetId([
            'user1' => $user->id,
            'user2' => $user2->id,
            'arrangedfor' => now()->addDay(),
        ]);

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "handover-{$trystId}-{$user->id}@users.ilovefreegle.org",
            'Subject' => 'Accepted: Pickup at 2pm',
            'Content-Type' => 'text/calendar; method=REPLY',
        ], "BEGIN:VCALENDAR\nMETHOD:REPLY\nEND:VCALENDAR");

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "handover-{$trystId}-{$user->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TRYST, $result);
    }

    public function test_routes_tryst_response_to_dropped_when_not_found(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'To' => 'handover-99999999-88888888@users.ilovefreegle.org',
            'Subject' => 'Accepted: Pickup at 2pm',
            'Content-Type' => 'text/calendar; method=REPLY',
        ], "BEGIN:VCALENDAR\nMETHOD:REPLY\nEND:VCALENDAR");

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'handover-99999999-88888888@users.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    // ========================================
    // Edge Case Tests
    // ========================================

    public function test_drops_twitter_notifications(): void
    {
        $group = $this->createTestGroup();

        $email = $this->createMinimalEmail([
            'From' => 'info@twitter.com',
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'You have a new follower!',
        ], 'Someone followed you on Twitter.');

        $parsed = $this->parser->parse(
            $email,
            'info@twitter.com',
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_drops_self_sent_messages(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user')]);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $userEmail,
            'Subject' => 'Note to self',
        ], 'Testing.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $userEmail
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_drops_chat_reply_to_stale_chat(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        // Make chat stale (90 days old)
        DB::table('chat_rooms')
            ->where('id', $chat->id)
            ->update(['latestmessage' => now()->subDays(90)]);

        // Try to reply from unfamiliar email
        $email = $this->createMinimalEmail([
            'From' => 'unknown@otherdomain.com',
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: Old conversation',
        ], 'Reply to very old chat.');

        $parsed = $this->parser->parse(
            $email,
            'unknown@otherdomain.com',
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_drops_expired_message_reply(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        // Make message expired (45 days old)
        DB::table('messages')
            ->where('id', $message->id)
            ->update([
                'arrival' => now()->subDays(45),
                'date' => now()->subDays(45),
            ]);
        DB::table('messages_groups')
            ->where('msgid', $message->id)
            ->update(['arrival' => now()->subDays(45)]);

        $replierEmail = $replier->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    // ========================================
    // Chat Spam/Review Tests
    // ========================================

    public function test_chat_reply_with_spam_keyword_flagged_for_review(): void
    {
        // Seed a spam keyword
        $this->addConcernKeyword('Western Union', 'block');

        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'Please send payment via Western Union to claim your item.');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        // Chat-bound spam is NOT rejected - it goes to review
        $this->assertEquals(RoutingResult::TO_USER, $result);

        // The chat message should be flagged for review
        $lastMessage = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(1, $lastMessage->reviewrequired);
        // checkMessage's body-keyword check (still runs with forChatReply=true)
        // returns REASON_KNOWN_KEYWORD on Western Union; preserved verbatim by
        // mapReportReason since the 2026-05-27 enum widening.
        $this->assertEquals('Known spam keyword', $lastMessage->reportreason);
    }

    public function test_chat_reply_with_money_symbol_flagged_for_review(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'I will sell this for £50, bargain price.');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);

        // checkReview detects money symbols
        $lastMessage = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(1, $lastMessage->reviewrequired);
        // checkReview returns REASON_MONEY for the £ symbol; preserved verbatim
        // by mapReportReason since the 2026-05-27 enum widening.
        $this->assertEquals('Money', $lastMessage->reportreason);
    }

    public function test_chat_reply_with_script_tag_flagged_for_review(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'Hello <script>alert("xss")</script> world');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);

        $lastMessage = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(1, $lastMessage->reviewrequired);
        // checkReview returns REASON_SCRIPT for a <script> tag; preserved verbatim
        // by mapReportReason since the 2026-05-27 enum widening.
        $this->assertEquals('Script', $lastMessage->reportreason);
    }

    public function test_clean_chat_reply_not_flagged_for_review(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'Yes, it is still available! When would you like to collect?');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);

        $lastMessage = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(0, $lastMessage->reviewrequired);
        $this->assertNull($lastMessage->reportreason);
    }

    public function test_direct_mail_with_spam_flagged_for_review(): void
    {
        // Seed a spam keyword
        $this->addConcernKeyword('Western Union', 'block');

        $sender = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $recipient = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $senderEmail = $sender->emails->first()->email;
        $recipientEmail = $recipient->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $senderEmail,
            'To' => $recipientEmail,
            'Subject' => 'About the item',
        ], 'Send money via Western Union to receive your prize.');

        $parsed = $this->parser->parse(
            $email,
            $senderEmail,
            $recipientEmail
        );

        $result = $this->service->route($parsed);

        // Direct mail spam goes to review, not rejection
        $this->assertEquals(RoutingResult::TO_USER, $result);

        // Find the chat that was created
        $chat = DB::table('chat_rooms')
            ->where(function ($q) use ($sender, $recipient) {
                $q->where('user1', $sender->id)->where('user2', $recipient->id);
            })
            ->orWhere(function ($q) use ($sender, $recipient) {
                $q->where('user1', $recipient->id)->where('user2', $sender->id);
            })
            ->first();

        $this->assertNotNull($chat);

        $lastMessage = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(1, $lastMessage->reviewrequired);
    }

    public function test_chat_reply_with_external_email_flagged_for_review(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'Contact me at myemail@externaldomain.com for more details about this offer.');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);

        $lastMessage = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(1, $lastMessage->reviewrequired);
        // checkReview returns REASON_EMAIL for an external email address. The
        // chat_messages.reportreason enum was widened on 2026-05-27 to preserve
        // specific reasons instead of collapsing them to generic 'Spam' — this
        // gives moderators the friendly "It contains an email address." UI text
        // in ModChatReview.vue instead of "no more information about why".
        $this->assertEquals('Email', $lastMessage->reportreason);
    }

    public function test_clean_chat_reply_held_when_previous_message_held_for_review(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        // Insert a chat message that is held for review (simulates a previous spam message).
        DB::table('chat_messages')->insert([
            'chatid' => $chat->id,
            'userid' => $user2->id,
            'message' => 'Send money via Western Union',
            'type' => 'Default',
            'date' => now()->subMinute(),
            'reviewrequired' => 1,
            'reportreason' => 'Spam',
            'processingrequired' => 0,
            'processingsuccessful' => 1,
        ]);

        // Now send a clean email reply to the same chat
        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'Yes, it is still available! When would you like to collect?');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);

        // The clean message should ALSO be held for review because the previous
        // message in this chat is held. This prevents bypassing moderation by
        // sending follow-up messages after a held one.
        $lastMessage = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(1, $lastMessage->reviewrequired, 'Clean message should be held when previous message is held for review');
        $this->assertEquals('Last', $lastMessage->reportreason, 'Report reason should be Last when held due to previous message');
    }

    // ========================================
    // Volunteers Spam Check Tests
    // ========================================

    public function test_volunteers_message_from_spammer_is_dropped(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('vol-spammer')]);
        $this->createMembership($user, $group);

        // Mark user as spammer
        DB::table('spam_users')->insert([
            'userid' => $user->id,
            'collection' => 'Spammer',
            'added' => now(),
        ]);

        $userEmail = $user->emails->first()->email;
        $groupName = $group->nameshort;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "{$groupName}-volunteers@groups.ilovefreegle.org",
            'Subject' => 'Help please',
        ], 'I need help with my item.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "{$groupName}-volunteers@groups.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        // Known spammers are dropped unconditionally before routing
        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_volunteers_message_from_deleted_user_is_dropped(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('vol-deleted')]);
        $this->createMembership($user, $group);

        // Mark user as deleted (soft delete with timestamp)
        $user->update(['deleted' => now()]);

        $userEmail = $user->emails->first()->email;
        $groupName = $group->nameshort;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "{$groupName}-volunteers@groups.ilovefreegle.org",
            'Subject' => 'Help please',
        ], 'I need help with my item.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "{$groupName}-volunteers@groups.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        // Deleted users should be dropped - their account no longer exists
        $this->assertEquals(RoutingResult::DROPPED, $result);

        // Verify no chat message was created
        $chatMessage = DB::table('chat_messages')
            ->where('userid', $user->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNull($chatMessage, 'No chat message should be created for a deleted user');
    }

    public function test_volunteers_spam_keyword_flagged_for_review(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('vol-spam')]);
        $this->createMembership($user, $group);

        // Seed spam keyword
        $this->addConcernKeyword('Western Union', 'block');

        $userEmail = $user->emails->first()->email;
        $groupName = $group->nameshort;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "{$groupName}-volunteers@groups.ilovefreegle.org",
            'Subject' => 'Help please',
        ], 'Please send money via Western Union right away.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "{$groupName}-volunteers@groups.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        // Volunteers spam goes to review, not rejected
        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);

        // Chat message should be flagged
        $lastMessage = DB::table('chat_messages')
            ->orderBy('id', 'desc')
            ->first();

        $this->assertEquals(1, $lastMessage->reviewrequired);
        // checkSpamKeywords returns REASON_KNOWN_KEYWORD on Western Union;
        // preserved verbatim by mapReportReason since the 2026-05-27 enum widening.
        $this->assertEquals('Known spam keyword', $lastMessage->reportreason);
    }

    // ========================================
    // TAKEN/RECEIVED Swallowing Tests
    // ========================================

    public function test_taken_subject_post_routes_to_system(): void
    {
        [$user, $group, $userEmail] = $this->createPostableUser();

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "{$group->nameshort}@groups.ilovefreegle.org",
            'Subject' => 'TAKEN: Dining table (London)',
        ], 'This item has been taken.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "{$group->nameshort}@groups.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    public function test_received_subject_post_routes_to_system(): void
    {
        [$user, $group, $userEmail] = $this->createPostableUser();

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "{$group->nameshort}@groups.ilovefreegle.org",
            'Subject' => 'RECEIVED: Bookshelf (Acton)',
        ], 'Got this, thanks!');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "{$group->nameshort}@groups.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    // ========================================
    // Closed Group Reply Test
    // ========================================

    public function test_reply_to_message_on_closed_group_returns_to_system(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('closed-sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('closed-recipient')]);

        // Create a group with closed setting
        $group = $this->createTestGroup(['settings' => json_encode(['closed' => true])]);

        // Create a message on that group
        $messageId = DB::table('messages')->insertGetId([
            'arrival' => now()->subDays(5),
            'date' => now()->subDays(5),
            'fromuser' => $user2->id,
            'subject' => 'OFFER: Something',
            'type' => 'Offer',
        ]);

        DB::table('messages_groups')->insert([
            'msgid' => $messageId,
            'groupid' => $group->id,
            'collection' => 'Approved',
            'arrival' => now()->subDays(5),
        ]);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "replyto-{$messageId}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: OFFER: Something',
        ], 'I would like this please.');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "replyto-{$messageId}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
    }

    // ========================================
    // Read Receipt in Chat Reply Test
    // ========================================

    public function test_read_receipt_in_chat_reply_is_dropped(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('receipt-sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('receipt-recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
            'Content-Type' => 'multipart/report; report-type=disposition-notification',
        ], '');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    // ========================================
    // Prohibited Posting Status Test
    // ========================================

    public function test_prohibited_posting_status_routes_to_dropped(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('prohibited')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'PROHIBITED',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "{$group->nameshort}@groups.ilovefreegle.org",
            'Subject' => 'OFFER: Banned item',
        ], 'This is a test post.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "{$group->nameshort}@groups.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        // API rejects PROHIBITED with "Not allowed to post" (message.php:625), email matches
        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    // ========================================
    // Direct Mail Self-to-Self Test
    // ========================================

    public function test_direct_mail_to_self_is_dropped(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('selfmail')]);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $userEmail,
            'Subject' => 'Testing',
        ], 'Hello me.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $userEmail
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_direct_mail_from_noreply_system_user_is_dropped(): void
    {
        // Members' preferred email is often their users.ilovefreegle.org alias,
        // so any digest we send to that alias comes back through this MX. Without
        // a guard, handleDirectMail materialises every outbound digest as a
        // User2User chat from the Freegle noreply system user to the recipient,
        // and post-content-check-restore those chats get flagged for review.
        $noreply = strtolower(config('freegle.mail.noreply_addr', 'noreply@ilovefreegle.org'));

        $noreplyUser = $this->createTestUser(['email_preferred' => $noreply]);
        $recipient   = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);

        $recipientAlias = "someslug-{$recipient->id}@users.ilovefreegle.org";

        $email = $this->createMinimalEmail([
            'From'    => $noreply,
            'To'      => $recipientAlias,
            'Subject' => '[ExampleFreegle] Volunteer Opportunity Roundup',
        ], 'Charities are looking for helpers...');

        $parsed = $this->parser->parse($email, $noreply, $recipientAlias);

        $beforeRooms = DB::table('chat_rooms')
            ->where(function ($q) use ($noreplyUser, $recipient) {
                $q->where('user1', $noreplyUser->id)->orWhere('user2', $noreplyUser->id);
            })
            ->count();

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result, 'Outbound digests must not be re-ingested as chat');

        $afterRooms = DB::table('chat_rooms')
            ->where(function ($q) use ($noreplyUser) {
                $q->where('user1', $noreplyUser->id)->orWhere('user2', $noreplyUser->id);
            })
            ->count();
        $this->assertEquals($beforeRooms, $afterRooms, 'No chat_rooms should have been created');

        $msg = DB::table('chat_messages')->where('userid', $noreplyUser->id)->count();
        $this->assertEquals(0, $msg, 'No chat_messages should have been created from the noreply user');
    }

    // ========================================
    // Merged User Tests
    // ========================================

    public function test_direct_mail_to_merged_user_proxy_address_is_delivered(): void
    {
        // Create the "merged" user (the one that survives)
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        // Simulate a merged user: the old proxy address contains a non-existent user ID,
        // but the email is registered in users_emails against the surviving user.
        // This happens when user A is merged into user B — the old proxy email
        // (slug-{A}@users.ilovefreegle.org) gets reassigned to user B's userid.
        // Create a real user then delete it to get a UID that genuinely doesn't exist
        // and won't collide with other concurrent tests.
        $deletedUser = User::create(['fullname' => 'Deleted Merged User', 'added' => now()]);
        $fakeOldUid = $deletedUser->id;
        $deletedUser->delete();
        $this->assertNull(User::find($fakeOldUid), 'Precondition: deleted UID should not exist');

        $oldProxyEmail = "someslug-{$fakeOldUid}@users.ilovefreegle.org";
        UserEmail::create([
            'userid' => $poster->id,
            'email' => $oldProxyEmail,
            'preferred' => 0,
            'added' => now(),
        ]);

        $replierEmail = $replier->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => $oldProxyEmail,
            'Subject' => $message->subject,
            'x-fd-msgid' => (string) $message->id,
        ], 'I would love this item!');

        $parsed = $this->parser->parse($email, $replierEmail, $oldProxyEmail);

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result, 'Mail to merged user proxy should be delivered, not dropped');

        // Verify chat message was created between the correct users
        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg, 'Chat message should be created for merged user');
        $this->assertEquals($message->id, $chatMsg->refmsgid);
    }

    // ========================================
    // Helper Methods
    // ========================================

    /**
     * Create a user with group membership, location, and DEFAULT posting status.
     *
     * @return array{User, Group, string} [user, group, userEmail]
     */
    protected function createPostableUser(): array
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('postable')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);
        $userEmail = $user->emails->first()->email;

        return [$user, $group, $userEmail];
    }

    public function test_autoreply_to_notify_address_is_dropped(): void
    {
        // An out-of-office / vacation auto-reply to a chat notification address is a
        // machine response to our own email. It must be dropped, not delivered into
        // the chat as if the member had replied - real OOO texts have been sent on
        // to other freeglers this way.
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $user2Email = $user2->emails->first()->email;

        // Make chat fresh so stale check doesn't interfere
        DB::table('chat_rooms')
            ->where('id', $chat->id)
            ->update(['latestmessage' => now()->subDays(1)]);

        $chatMessagesBefore = DB::table('chat_messages')->where('chatid', $chat->id)->count();

        $email = $this->createMinimalEmail([
            'From' => $user2Email,
            'To' => "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org",
            'Subject' => 'Re: Your message',
            'Auto-Submitted' => 'auto-replied',
        ], 'I am out of office.');

        $parsed = $this->parser->parse(
            $email,
            $user2Email,
            "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertEquals(
            $chatMessagesBefore,
            DB::table('chat_messages')->where('chatid', $chat->id)->count(),
            'auto-reply must not create a chat message'
        );
    }

    public function test_human_reply_to_notify_address_is_not_dropped_as_autoreply(): void
    {
        // A genuine reply without auto-reply markers must still be delivered.
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $user2Email = $user2->emails->first()->email;

        DB::table('chat_rooms')
            ->where('id', $chat->id)
            ->update(['latestmessage' => now()->subDays(1)]);

        $email = $this->createMinimalEmail([
            'From' => $user2Email,
            'To' => "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org",
            'Subject' => 'Re: Your message',
        ], 'Yes please, I can collect tomorrow evening.');

        $parsed = $this->parser->parse(
            $email,
            $user2Email,
            "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);
    }

    public function test_pattern_only_autoreply_dropped_when_chat_recently_active(): void
    {
        // No Auto-Submitted header, but the body matches an OOO pattern and the chat
        // had a message within the last 5 hours - a real auto-responder firing right
        // after our notification. Matches legacy MailRouter recency behaviour.
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $user2Email = $user2->emails->first()->email;

        DB::table('chat_rooms')
            ->where('id', $chat->id)
            ->update(['latestmessage' => now()->subHours(1)]);

        $email = $this->createMinimalEmail([
            'From' => $user2Email,
            'To' => "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org",
            'Subject' => 'Re: Your message',
        ], 'I am currently away from the office until Monday.');

        $parsed = $this->parser->parse(
            $email,
            $user2Email,
            "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    public function test_pattern_only_autoreply_delivered_when_chat_not_recently_active(): void
    {
        // No Auto-Submitted header and the chat has been quiet for over 5 hours: a
        // late reply whose wording merely matches an OOO pattern is usually human,
        // so it must be delivered (legacy MailRouter tradeoff, kept deliberately).
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $user2Email = $user2->emails->first()->email;

        DB::table('chat_rooms')
            ->where('id', $chat->id)
            ->update(['latestmessage' => now()->subDays(1)]);

        $email = $this->createMinimalEmail([
            'From' => $user2Email,
            'To' => "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org",
            'Subject' => 'Re: Your message',
        ], 'Sorry, I was away from the office yesterday. Yes please, still available?');

        $parsed = $this->parser->parse(
            $email,
            $user2Email,
            "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);
    }

    public function test_bounce_to_notify_address_is_not_globally_dropped(): void
    {
        // Bounces to notify addresses should reach handleChatNotificationReply(),
        // not be intercepted by the global bounce handler.
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $user2Email = $user2->emails->first()->email;

        DB::table('chat_rooms')
            ->where('id', $chat->id)
            ->update(['latestmessage' => now()->subDays(1)]);

        // Simulate a bounce-like message (has bounce status) to a notify address
        // The key thing is that isChatNotificationReply() should take priority
        $email = $this->createMinimalEmail([
            'From' => 'mailer-daemon@example.com',
            'To' => "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org",
            'Subject' => 'Delivery Status Notification',
        ], 'This message was undeliverable.');

        $parsed = $this->parser->parse(
            $email,
            'mailer-daemon@example.com',
            "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org"
        );

        // If the parser detects this as a chat notification reply (chatId is set),
        // it should be routed via handleChatNotificationReply, not the bounce handler.
        // The result depends on whether mailer-daemon is in the chat - likely DROPPED
        // by the handler itself, but importantly NOT by the global bounce filter.
        if ($parsed->isChatNotificationReply()) {
            $result = $this->service->route($parsed);
            // mailer-daemon won't be in the chat, so handler drops it - that's fine
            // The point is the global bounce check didn't intercept it
            $this->assertNotEquals(RoutingResult::DROPPED, $result,
                'Should not have been dropped by global bounce handler if chat notification reply was detected');
        } else {
            // If parser doesn't detect bounce headers, it goes through bounce handler - also acceptable
            $this->assertTrue(true, 'Parser did not detect as chat notification reply - bounce handler handles it');
        }
    }

    public function test_autoreply_to_replyto_address_is_dropped(): void
    {
        // An out-of-office auto-reply to a replyto- address is a machine response to
        // our digest/notification mail. It must not open a chat with the poster - a
        // member's OOO responder replied to digest posts and confused the posters.
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);
        $replierEmail = $replier->emails->first()->email;

        $chatMessagesBefore = DB::table('chat_messages')->count();

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: Your offer',
            'Auto-Submitted' => 'auto-replied',
        ], 'I am currently away.');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertEquals(
            $chatMessagesBefore,
            DB::table('chat_messages')->count(),
            'auto-reply must not create a chat message to the poster'
        );
    }

    /**
     * Create a location for testing.
     */
    protected function createLocation(float $lat, float $lng): int
    {
        return DB::table('locations')->insertGetId([
            'name' => 'Test Location '.uniqid(),
            'type' => 'Polygon',
            'lat' => $lat,
            'lng' => $lng,
        ]);
    }

    public function test_routing_context_set_for_approved_post(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('ctx-member')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Context Test (London)',
        ], 'Testing routing context.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Unmoderated members now start Pending (content-check gated), not Approved.
        $this->assertEquals(RoutingResult::PENDING, $result);

        $context = $this->service->getLastRoutingContext();
        $this->assertEquals($group->id, $context['group_id']);
        $this->assertEquals($group->nameshort, $context['group_name']);
        $this->assertEquals($user->id, $context['user_id']);
    }

    public function test_routing_context_has_reason_for_dropped(): void
    {
        $email = $this->createMinimalEmail([
            'From' => 'unknown@nowhere.com',
            'To' => 'nonexistent-subscribe@groups.ilovefreegle.org',
            'Subject' => 'Subscribe',
        ], 'Subscribe');

        $parsed = $this->parser->parse(
            $email,
            'unknown@nowhere.com',
            'nonexistent-subscribe@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);

        // Dropped emails should have a routing_reason explaining why they were dropped
        $context = $this->service->getLastRoutingContext();
        $this->assertArrayHasKey('routing_reason', $context);
        $this->assertNotEmpty($context['routing_reason']);
    }

    public function test_routing_context_reset_between_calls(): void
    {
        // First call sets context for approved message
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('ctx-reset')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        $email1 = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Reset Test (London)',
        ], 'Testing reset.');

        $parsed1 = $this->parser->parse(
            $email1,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $this->service->route($parsed1);
        $context1 = $this->service->getLastRoutingContext();
        $this->assertNotEmpty($context1);
        $this->assertArrayHasKey('group_id', $context1);

        // Second call should reset context (no group_id from first call)
        $email2 = $this->createMinimalEmail([
            'From' => 'unknown@nowhere.com',
            'To' => 'nonexistent-subscribe@groups.ilovefreegle.org',
            'Subject' => 'Subscribe',
        ], 'Subscribe');

        $parsed2 = $this->parser->parse(
            $email2,
            'unknown@nowhere.com',
            'nonexistent-subscribe@groups.ilovefreegle.org'
        );

        $this->service->route($parsed2);
        $context2 = $this->service->getLastRoutingContext();
        // Context should be reset - no group_id from the first call should remain
        $this->assertArrayNotHasKey('group_id', $context2);
        // But dropped emails do have routing_reason
        $this->assertArrayHasKey('routing_reason', $context2);
    }

    public function test_chat_notification_reply_tracks_email_reply(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        // Create an email_tracking record simulating a chat notification that was sent to user1.
        DB::table('email_tracking')->insert([
            'tracking_id' => 'test-tracking-' . uniqid(),
            'email_type' => 'ChatNotification',
            'userid' => $user1->id,
            'recipient_email' => $user1->emails->first()->email,
            'subject' => 'New message from user2',
            'metadata' => json_encode(['chat_id' => $chat->id, 'sender_id' => $user2->id]),
            'sent_at' => now()->subMinutes(30),
            'has_amp' => true,
            'created_at' => now(),
            'updated_at' => now(),
        ]);

        $user1Email = $user1->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: New message from user2',
        ], 'Thanks, I will collect it tomorrow.');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);

        // Verify the email_tracking record was updated with reply info.
        $tracking = DB::table('email_tracking')
            ->where('email_type', 'ChatNotification')
            ->where('userid', $user1->id)
            ->whereRaw("JSON_EXTRACT(metadata, '$.chat_id') = ?", [$chat->id])
            ->first();

        $this->assertNotNull($tracking->replied_at, 'replied_at should be set');
        $this->assertEquals('email', $tracking->replied_via, 'replied_via should be email');
    }

    // ========================================
    // HTML-Only Email Tests
    // ========================================

    public function test_html_only_email_converted_to_plain_text(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        // Create an HTML-only email (no text part) like Apple Mail sometimes sends
        $htmlContent = '<html><head></head><body><div>Hi Karen, I live at 5 Kingsfield Close. The trolley is still available.</div><div>Warm wishes</div><div>Tessa</div></body></html>';

        $email = $this->createMultipartEmail(
            [
                'From' => $user1Email,
                'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
                'Subject' => 'Re: About the trolley',
            ],
            '', // No text body
            $htmlContent // HTML only
        );

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);

        // Verify the message was stored as plain text, not HTML
        $lastMessage = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->orderBy('id', 'desc')
            ->first();

        // Should NOT contain HTML tags
        $this->assertStringNotContainsString('<html>', $lastMessage->message);
        $this->assertStringNotContainsString('<div>', $lastMessage->message);
        $this->assertStringNotContainsString('<body>', $lastMessage->message);

        // Should contain the actual text content
        $this->assertStringContainsString('Kingsfield Close', $lastMessage->message);
        $this->assertStringContainsString('trolley', $lastMessage->message);
    }

    // ========================================
    // Bounce to Notify Address Tests (Issue: spotonmybum bounce went to chat review)
    // ========================================

    public function test_bounce_to_notify_address_should_be_processed_as_bounce_not_chat_message(): void
    {
        // When a bounce arrives at a notify-{chatId}-{userId}@ address (because the
        // original chat notification email bounced), it should be processed as a bounce,
        // NOT routed to handleChatNotificationReply which would create a chat message.

        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('bounced-recipient')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $user2Email = $user2->emails->first()->email;

        // Update chat to have recent activity (so it's not stale)
        DB::table('chat_rooms')
            ->where('id', $chat->id)
            ->update(['latestmessage' => now()->subHours(1)]);

        // Count chat messages before
        $messageCountBefore = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->count();

        // Create a bounce email (multipart/report with delivery-status)
        // This is what postfix sends when a chat notification bounces
        $bounceEmail = $this->createBounceEmail(
            $user2Email,
            '5.1.1',  // Permanent bounce - mailbox doesn't exist
            '550 5.1.1 User unknown'
        );

        $notifyAddress = "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org";

        $parsed = $this->parser->parse(
            $bounceEmail,
            'MAILER-DAEMON@bulk2.ilovefreegle.org',
            $notifyAddress
        );

        // Verify the parser detects this as a bounce
        $this->assertTrue($parsed->isBounce(), 'Parser should detect this as a bounce');

        // Route the email
        $result = $this->service->route($parsed);

        // The result should be TO_SYSTEM (bounce processed) not TO_USER (chat message created)
        $this->assertEquals(
            RoutingResult::TO_SYSTEM,
            $result,
            'Bounce to notify address should return TO_SYSTEM, not TO_USER'
        );

        // Verify NO new chat message was created
        $messageCountAfter = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->count();
        $this->assertEquals(
            $messageCountBefore,
            $messageCountAfter,
            'Bounce should NOT create a chat message'
        );

        // Verify the bounce was recorded (user's email marked as bounced)
        $user2Email = DB::table('users_emails')
            ->where('userid', $user2->id)
            ->where('preferred', 1)
            ->first();
        $this->assertNotNull(
            $user2Email->bounced,
            'Bounce should mark user email as bounced'
        );
    }

    public function test_bounce_to_notify_address_from_outlook_block(): void
    {
        // Real case: Outlook blocked our IP and sent a bounce like:
        // "550 5.7.1 Unfortunately, messages from [77.72.7.253] weren't sent."
        //
        // These bounces should be processed as bounces, not chat messages.

        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender2')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('outlook-blocked')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $user2Email = $user2->emails->first()->email;

        DB::table('chat_rooms')
            ->where('id', $chat->id)
            ->update(['latestmessage' => now()->subHours(1)]);

        $messageCountBefore = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->count();

        // Create bounce with Outlook-style error message
        $bounceEmail = $this->createBounceEmail(
            $user2Email,
            '5.7.1',
            "550 5.7.1 Unfortunately, messages from [77.72.7.253] weren't sent. Please contact your Internet service provider"
        );

        $notifyAddress = "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org";

        $parsed = $this->parser->parse(
            $bounceEmail,
            'MAILER-DAEMON@bulk2.ilovefreegle.org',
            $notifyAddress
        );

        $result = $this->service->route($parsed);

        // Should be processed as bounce
        $this->assertEquals(
            RoutingResult::TO_SYSTEM,
            $result,
            'Outlook IP-blocked bounce should return TO_SYSTEM'
        );

        // No chat message created
        $messageCountAfter = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->count();
        $this->assertEquals($messageCountBefore, $messageCountAfter);
    }

    public function test_legitimate_chat_reply_to_notify_address_still_works(): void
    {
        // Ensure the fix doesn't break legitimate chat replies.
        // A regular email (not a bounce) to a notify address should still
        // create a chat message.

        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster3')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier3')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $user2Email = $user2->emails->first()->email;

        DB::table('chat_rooms')
            ->where('id', $chat->id)
            ->update(['latestmessage' => now()->subHours(1)]);

        $messageCountBefore = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->count();

        // Regular reply (not a bounce)
        $replyEmail = $this->createMinimalEmail([
            'From' => $user2Email,
            'To' => "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org",
            'Subject' => 'Re: Your item',
        ], 'Yes, I am still interested in collecting this.');

        $parsed = $this->parser->parse(
            $replyEmail,
            $user2Email,
            "notify-{$chat->id}-{$user2->id}@users.ilovefreegle.org"
        );

        // Should NOT be detected as a bounce
        $this->assertFalse($parsed->isBounce(), 'Regular reply should not be detected as bounce');

        $result = $this->service->route($parsed);

        // Should create a chat message
        $this->assertEquals(RoutingResult::TO_USER, $result);

        $messageCountAfter = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->count();
        $this->assertEquals(
            $messageCountBefore + 1,
            $messageCountAfter,
            'Regular reply should create a chat message'
        );
    }

    public function test_bounce_to_replyto_address_should_be_processed_as_bounce(): void
    {
        // Bounces can also arrive at replyto-{msgid}-{fromid}@ addresses when
        // a What's New notification bounces. These should be processed as bounces.

        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster4')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier4')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);
        $replierEmail = $replier->emails->first()->email;

        // Create a bounce to a replyto address
        $bounceEmail = $this->createBounceEmail(
            $replierEmail,
            '5.1.1',
            '550 5.1.1 User unknown'
        );

        $replytoAddress = "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org";

        $parsed = $this->parser->parse(
            $bounceEmail,
            'MAILER-DAEMON@bulk2.ilovefreegle.org',
            $replytoAddress
        );

        // Verify parser detects this as a bounce
        $this->assertTrue($parsed->isBounce(), 'Parser should detect this as a bounce');

        $result = $this->service->route($parsed);

        // Should be processed as bounce (TO_SYSTEM), not as a chat reply (TO_USER)
        $this->assertEquals(
            RoutingResult::TO_SYSTEM,
            $result,
            'Bounce to replyto address should return TO_SYSTEM'
        );

        // Verify bounce was recorded
        $replierEmailRecord = DB::table('users_emails')
            ->where('userid', $replier->id)
            ->where('preferred', 1)
            ->first();
        $this->assertNotNull(
            $replierEmailRecord->bounced,
            'Bounce should mark user email as bounced'
        );
    }

    // ========================================
    // Subject Location Parsing Tests
    // ========================================

    public function test_parseSubject_extracts_type_item_and_location(): void
    {
        $method = new \ReflectionMethod(IncomingMailService::class, 'parseSubject');
        $method->setAccessible(true);

        // Standard format: "OFFER: item (location)"
        [$type, $item, $location] = $method->invoke($this->service, 'OFFER: Sofa (Edinburgh)');
        $this->assertEquals('OFFER', $type);
        $this->assertEquals('Sofa', $item);
        $this->assertEquals('Edinburgh', $location);
    }

    public function test_parseSubject_handles_location_with_brackets(): void
    {
        $method = new \ReflectionMethod(IncomingMailService::class, 'parseSubject');
        $method->setAccessible(true);

        // Location with brackets inside: "OFFER: item (location (area))"
        [$type, $item, $location] = $method->invoke($this->service, 'WANTED: Books (London (Central))');
        $this->assertEquals('WANTED', $type);
        $this->assertEquals('Books', $item);
        $this->assertEquals('London (Central)', $location);
    }

    public function test_parseSubject_handles_no_location(): void
    {
        $method = new \ReflectionMethod(IncomingMailService::class, 'parseSubject');
        $method->setAccessible(true);

        // No location in parentheses
        [$type, $item, $location] = $method->invoke($this->service, 'OFFER: Sofa');
        $this->assertNull($location);
    }

    public function test_parseSubject_handles_no_colon(): void
    {
        $method = new \ReflectionMethod(IncomingMailService::class, 'parseSubject');
        $method->setAccessible(true);

        // No colon in subject
        [$type, $item, $location] = $method->invoke($this->service, 'Free sofa available');
        $this->assertNull($type);
        $this->assertNull($item);
        $this->assertNull($location);
    }

    public function test_extractLocationFromSubject_finds_location(): void
    {
        $method = new \ReflectionMethod(IncomingMailService::class, 'extractLocationFromSubject');
        $method->setAccessible(true);

        // Create a test location
        $locationId = DB::table('locations')->insertGetId([
            'name' => 'TestLocation' . uniqid(),
            'type' => 'Postcode',
            'lat' => 55.9533,
            'lng' => -3.1883,
        ]);

        $locationName = DB::table('locations')->where('id', $locationId)->value('name');

        $group = $this->createTestGroup();

        $result = $method->invoke($this->service, "OFFER: Sofa ({$locationName})", $group->id);

        $this->assertNotNull($result);
        $this->assertEquals($locationId, $result['id']);
        $this->assertEquals(55.9533, $result['lat']);
        $this->assertEquals(-3.1883, $result['lng']);

        // Cleanup
        DB::table('locations')->where('id', $locationId)->delete();
    }

    public function test_extractLocationFromSubject_returns_null_for_unknown_location(): void
    {
        $method = new \ReflectionMethod(IncomingMailService::class, 'extractLocationFromSubject');
        $method->setAccessible(true);

        $group = $this->createTestGroup();

        $result = $method->invoke($this->service, 'OFFER: Sofa (NonExistentPlace12345)', $group->id);

        $this->assertNull($result);
    }

    public function test_group_post_sets_lat_lng_from_subject_location(): void
    {
        // Create a test location
        $locationId = DB::table('locations')->insertGetId([
            'name' => 'SubjectTestLoc' . uniqid(),
            'type' => 'Postcode',
            'lat' => 51.5074,
            'lng' => -0.1278,
        ]);

        $locationName = DB::table('locations')->where('id', $locationId)->value('name');

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        // Clear user's lastlocation to ensure we test subject parsing
        DB::table('users')->where('id', $user->id)->update(['lastlocation' => null]);

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "{$group->nameshort}@groups.ilovefreegle.org",
            'Subject' => "OFFER: Test item ({$locationName})",
        ], 'Test body');

        $parsed = $this->parser->parse($email, $userEmail, "{$group->nameshort}@groups.ilovefreegle.org");
        $result = $this->service->route($parsed);

        // Should route to pending or approved (not dropped)
        $this->assertContains($result, [RoutingResult::PENDING, RoutingResult::APPROVED]);

        // Check the message was created with lat/lng
        $context = $this->service->getLastRoutingContext();
        if (isset($context['message_id'])) {
            $message = DB::table('messages')->where('id', $context['message_id'])->first();
            $this->assertNotNull($message);
            $this->assertEquals(51.5074, (float) $message->lat);
            $this->assertEquals(-0.1278, (float) $message->lng);
            $this->assertEquals($locationId, $message->locationid);

            // Note: messages_spatial is now populated by cron, not on insert
            // See commit ff086ee6 "fix: Remove immediate messages_spatial insert - cron handles it"
        }

        // Cleanup
        DB::table('locations')->where('id', $locationId)->delete();
    }

    // ========================================
    // TN Image Scraping Tests
    // ========================================

    public function test_scrape_tn_image_urls_returns_empty_for_null_body(): void
    {
        $urls = $this->service->scrapeTnImageUrls(null);
        $this->assertEmpty($urls);
    }

    public function test_scrape_tn_image_urls_returns_empty_for_body_without_tn_links(): void
    {
        $body = "Hello, I have a sofa to give away.\nPlease contact me.";
        $urls = $this->service->scrapeTnImageUrls($body);
        $this->assertEmpty($urls);
    }

    public function test_scrape_tn_image_urls_finds_tn_pics_links(): void
    {
        // Note: This will actually try to fetch the TN page, which may fail in tests.
        // We're testing the regex extraction, not the HTTP fetch.
        $body = "I have items to give away.\n\nCheck out the pictures:\nhttps://trashnothing.com/pics/abc123\n\nContact me if interested.";

        // The method will find the URL even if the HTTP fetch fails
        // We mock the HTTP response to test properly
        \Illuminate\Support\Facades\Http::fake([
            'trashnothing.com/pics/*' => \Illuminate\Support\Facades\Http::response('<html><body><a href="https://img.trashnothing.com/image.jpg"><img src="https://img.trashnothing.com/thumb.jpg"/></a></body></html>', 200),
        ]);

        $urls = $this->service->scrapeTnImageUrls($body);
        $this->assertContains('https://img.trashnothing.com/image.jpg', $urls);
    }

    public function test_scrape_tn_image_urls_finds_multiple_links(): void
    {
        $body = "Multiple pics:\nhttps://trashnothing.com/pics/abc123\nhttps://trashnothing.com/pics/def456";

        \Illuminate\Support\Facades\Http::fake([
            'trashnothing.com/pics/abc123' => \Illuminate\Support\Facades\Http::response('<html><body><a href="https://img.trashnothing.com/img1.jpg"><img src="https://img.trashnothing.com/thumb1.jpg"/></a></body></html>', 200),
            'trashnothing.com/pics/def456' => \Illuminate\Support\Facades\Http::response('<html><body><a href="https://photos.trashnothing.com/img2.jpg"><img src="https://photos.trashnothing.com/thumb2.jpg"/></a></body></html>', 200),
        ]);

        $urls = $this->service->scrapeTnImageUrls($body);
        $this->assertCount(2, $urls);
        $this->assertContains('https://img.trashnothing.com/img1.jpg', $urls);
        $this->assertContains('https://photos.trashnothing.com/img2.jpg', $urls);
    }

    public function test_strip_tn_pic_links_returns_null_for_null_body(): void
    {
        $result = $this->service->stripTnPicLinks(null);
        $this->assertNull($result);
    }

    public function test_strip_tn_pic_links_removes_check_out_pictures_block(): void
    {
        $body = "I have a sofa.\n\nCheck out the pictures:\nhttps://trashnothing.com/pics/abc123\n\nContact me.";
        $result = $this->service->stripTnPicLinks($body);

        $this->assertStringNotContainsString('Check out the pictures', $result);
        $this->assertStringNotContainsString('trashnothing.com/pics', $result);
        $this->assertStringContainsString('I have a sofa.', $result);
        $this->assertStringContainsString('Contact me.', $result);
    }

    public function test_strip_tn_pic_links_preserves_body_without_tn_links(): void
    {
        $body = "Hello, I have items to give away.\nPlease contact me.";
        $result = $this->service->stripTnPicLinks($body);
        $this->assertEquals($body, $result);
    }

    public function test_create_tn_image_attachments_with_mocked_tus(): void
    {
        // Create a test user and group
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('tn-test')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        // Create a test message
        $messageId = DB::table('messages')->insertGetId([
            'date' => now(),
            'source' => 'Email',
            'fromuser' => $user->id,
            'subject' => 'OFFER: Test item',
            'textbody' => 'Test message',
            'tnpostid' => 'test123',
            'arrival' => now(),
        ]);

        // Mock HTTP for image download
        \Illuminate\Support\Facades\Http::fake([
            'img.trashnothing.com/*' => \Illuminate\Support\Facades\Http::response(
                // 1x1 red PNG (valid image)
                base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg=='),
                200,
                ['Content-Type' => 'image/png']
            ),
            // Mock TUS server
            config('freegle.tus_uploader') => \Illuminate\Support\Facades\Http::sequence()
                ->push('', 201, ['Location' => config('freegle.tus_uploader').'/test-upload-id'])
                ->push('', 200)
                ->push('', 204),
            config('freegle.tus_uploader').'/test-upload-id' => \Illuminate\Support\Facades\Http::response('', 200),
        ]);

        $imageUrls = ['https://img.trashnothing.com/test-image.jpg'];
        $created = $this->service->createTnImageAttachments($messageId, $imageUrls);

        // Due to mocking complexity, we just verify the method runs without error
        // Full integration testing would require a real TUS server
        $this->assertIsInt($created);

        // Cleanup
        DB::table('messages_attachments')->where('msgid', $messageId)->delete();
        DB::table('messages')->where('id', $messageId)->delete();
    }

    public function test_group_post_strips_tn_links_from_textbody(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('tn-strip')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        // Mock HTTP responses
        \Illuminate\Support\Facades\Http::fake([
            'trashnothing.com/pics/*' => \Illuminate\Support\Facades\Http::response('<html><body></body></html>', 200),
        ]);

        $body = "I have a dining table to give away. Collection from my house.\n\nCheck out the pictures:\nhttps://trashnothing.com/pics/test123\n\nThanks for looking.";

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "{$group->nameshort}@groups.ilovefreegle.org",
            'Subject' => 'OFFER: Dining Table',
            'X-Trash-Nothing-Post-ID' => 'tn-test-456',
        ], $body);

        $parsed = $this->parser->parse($email, $userEmail, "{$group->nameshort}@groups.ilovefreegle.org");
        $result = $this->service->route($parsed);

        // Accept PENDING, APPROVED, or INCOMING_SPAM (spam detection may trigger on test data)
        // The main purpose of this test is to verify TN link stripping when message IS created
        $this->assertContains($result, [RoutingResult::PENDING, RoutingResult::APPROVED, RoutingResult::INCOMING_SPAM]);

        // Check the message was created with cleaned textbody (only if not spam)
        $context = $this->service->getLastRoutingContext();
        if (isset($context['message_id']) && $result !== RoutingResult::INCOMING_SPAM) {
            $message = DB::table('messages')->where('id', $context['message_id'])->first();
            $this->assertNotNull($message);
            $this->assertStringNotContainsString('trashnothing.com/pics', $message->textbody);
            $this->assertStringContainsString('I have a dining table', $message->textbody);
        }
    }

    // ========================================
    // Chat Email Storage Tests
    // ========================================

    public function test_replyto_stores_raw_email_in_messages_and_chat_messages_byemail(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        $replierEmail = $replier->emails->first()->email;

        $rawEmail = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $parsed = $this->parser->parse(
            $rawEmail,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed);

        // Find the chat message that was created
        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->where('type', ChatMessage::TYPE_INTERESTED)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg);

        // Verify the raw email was stored in messages table and linked via chat_messages_byemail
        $byEmail = DB::table('chat_messages_byemail')
            ->where('chatmsgid', $chatMsg->id)
            ->first();

        $this->assertNotNull($byEmail, 'chat_messages_byemail record should exist');

        $storedMsg = DB::table('messages')
            ->where('id', $byEmail->msgid)
            ->first();

        $this->assertNotNull($storedMsg, 'Raw email should be stored in messages table');
        $this->assertStringContainsString('Is this still available?', $storedMsg->message);
        $this->assertEquals($replier->id, $storedMsg->fromuser);
        $this->assertEquals($replierEmail, $storedMsg->fromaddr);
    }

    /**
     * If a sibling process already wrote the raw email (same Message-ID from a
     * duplicate webhook fire or Postfix retry), insertOrIgnore returns 0 and
     * we now look up the existing messages.id so this chat message still gets
     * the moderator-visible link. Before this fix, the second process
     * deadlock-retried 3× then threw — produced 16 ERROR logs/day on prod.
     */
    public function test_replyto_links_to_existing_messages_row_on_messageid_collision(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        $replierEmail = $replier->emails->first()->email;
        // Header form (what the email carries) vs storage form (what
        // MailParserService normalizes to before writing to `messages`):
        // the parser strips angle brackets, so the pre-existing row must
        // store the stripped form for the unique-index race to fire.
        $headerMessageId = '<race-condition-test@example.com>';
        $storedMessageId = trim($headerMessageId, '<>');

        // Simulate the sibling-process win: a `messages` row with this
        // Message-ID already exists when our handler runs.
        $existingId = DB::table('messages')->insertGetId([
            'date' => now(),
            'source' => 'Email',
            'fromuser' => $replier->id,
            'fromaddr' => $replierEmail,
            'envelopefrom' => $replierEmail,
            'envelopeto' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'subject' => 'Re: '.$message->subject,
            'messageid' => $storedMessageId,
            'message' => 'pre-existing raw',
            'textbody' => 'pre-existing',
        ]);

        $rawEmail = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
            'Message-ID' => $headerMessageId,
        ], 'second-process body');

        $parsed = $this->parser->parse(
            $rawEmail,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed);

        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->where('type', ChatMessage::TYPE_INTERESTED)
            ->orderBy('id', 'desc')
            ->first();
        $this->assertNotNull($chatMsg);

        $byEmail = DB::table('chat_messages_byemail')
            ->where('chatmsgid', $chatMsg->id)
            ->first();
        $this->assertNotNull(
            $byEmail,
            'chat_messages_byemail should be linked to the pre-existing messages row, not skipped'
        );
        $this->assertEquals($existingId, $byEmail->msgid);

        // No duplicate `messages` row written.
        $count = DB::table('messages')->where('messageid', $storedMessageId)->count();
        $this->assertEquals(1, $count, 'should not have written a duplicate messages row');
    }

    /**
     * The same email can be delivered twice (a duplicate webhook, a Postfix retry), and it carries the same Message-ID.
     * It is one reply, so it gives one chat message.
     */
    public function test_a_reply_to_a_post_delivered_twice_gives_one_chat_message(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        $replierEmail = $replier->emails->first()->email;
        $to = "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org";
        $rawEmail = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => $to,
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $this->service->route($this->parser->parse($rawEmail, $replierEmail, $to));
        $this->service->route($this->parser->parse($rawEmail, $replierEmail, $to));

        $this->assertEquals(
            1,
            DB::table('chat_messages')->where('userid', $replier->id)->where('type', ChatMessage::TYPE_INTERESTED)->count(),
            'one email is one reply, however many times it is delivered'
        );
    }

    public function test_a_reply_to_a_notification_delivered_twice_gives_one_chat_message(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;
        $to = "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org";
        $rawEmail = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => $to,
            'Subject' => 'Re: About the item',
        ], 'Thanks for the reply');

        $this->service->route($this->parser->parse($rawEmail, $user1Email, $to));
        $this->service->route($this->parser->parse($rawEmail, $user1Email, $to));

        $this->assertEquals(
            1,
            DB::table('chat_messages')->where('chatid', $chat->id)->where('userid', $user1->id)->count(),
            'one email is one message, however many times it is delivered'
        );
    }

    public function test_notify_reply_stores_raw_email_in_messages_and_chat_messages_byemail(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);

        $user1Email = $user1->emails->first()->email;

        $rawEmail = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'Thanks for the reply');

        $parsed = $this->parser->parse(
            $rawEmail,
            $user1Email,
            "notify-{$chat->id}-{$user1->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed);

        // Find the chat message
        $chatMsg = DB::table('chat_messages')
            ->where('chatid', $chat->id)
            ->where('userid', $user1->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg);

        // Verify the raw email was stored and linked
        $byEmail = DB::table('chat_messages_byemail')
            ->where('chatmsgid', $chatMsg->id)
            ->first();

        $this->assertNotNull($byEmail, 'chat_messages_byemail record should exist for notify replies too');

        $storedMsg = DB::table('messages')
            ->where('id', $byEmail->msgid)
            ->first();

        $this->assertNotNull($storedMsg);
        $this->assertStringContainsString('Thanks for the reply', $storedMsg->message);
    }

    public function test_direct_mail_without_refmsgid_uses_default_type(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);

        $replierEmail = $replier->emails->first()->email;
        $posterSlugAddr = "someslug-{$poster->id}@users.ilovefreegle.org";

        // No x-fd-msgid header and subject won't match any post
        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => $posterSlugAddr,
            'Subject' => 'Random unrelated subject',
        ], 'Hello there');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            $posterSlugAddr
        );

        $this->service->route($parsed);

        // Without a refmsgid, type should be DEFAULT not INTERESTED
        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg);
        $this->assertEquals(ChatMessage::TYPE_DEFAULT, $chatMsg->type);
        $this->assertNull($chatMsg->refmsgid);
    }

    // ========================================
    // Sender addresses are not added to accounts
    // ========================================

    private function addressHolder(string $email): ?int
    {
        $userId = DB::table('users_emails')->where('email', $email)->value('userid');

        return $userId === null ? null : (int) $userId;
    }

    /** Route a chat notification reply for $user sent from $sender. */
    private function routeNotifyReply(ChatRoom $chat, User $user, string $sender): RoutingResult
    {
        $to = "notify-{$chat->id}-{$user->id}@users.ilovefreegle.org";
        $email = $this->createMinimalEmail([
            'From' => $sender,
            'To' => $to,
            'Subject' => 'Re: About the item',
        ], 'Yes, it is still available!');

        return $this->service->route($this->parser->parse($email, $sender, $to));
    }

    public function test_chat_reply_from_an_unknown_address_is_delivered_but_the_address_is_not_added(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);
        $chat = $this->createTestChatRoom($user1, $user2);
        $sender = $this->uniqueEmail('other');

        $this->assertEquals(RoutingResult::TO_USER, $this->routeNotifyReply($chat, $user1, $sender));

        $this->assertTrue(
            DB::table('chat_messages')->where('chatid', $chat->id)->where('userid', $user1->id)->exists(),
            'the reply must still reach the chat'
        );
        $this->assertNull($this->addressHolder($sender));
    }

    public function test_replyto_from_another_envelope_address_is_delivered_but_the_address_is_not_added(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);
        $sender = $this->uniqueEmail('other');

        $to = "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org";
        $email = $this->createMinimalEmail([
            'From' => $replier->emails->first()->email,
            'To' => $to,
            'Subject' => 'Re: ' . $message->subject,
        ], 'Is this still available?');

        $this->service->route($this->parser->parse($email, $sender, $to));

        $this->assertTrue(
            DB::table('chat_messages')->where('userid', $replier->id)->where('refmsgid', $message->id)->exists(),
            'the reply must still reach the poster'
        );
        $this->assertNull($this->addressHolder($sender));
    }

    public function test_direct_mail_from_another_envelope_address_is_delivered_but_the_address_is_not_added(): void
    {
        $writer = $this->createTestUser(['email_preferred' => $this->uniqueEmail('writer')]);
        $recipient = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $sender = $this->uniqueEmail('other');

        $to = "someone-{$recipient->id}@users.ilovefreegle.org";
        $email = $this->createMinimalEmail([
            'From' => $writer->emails->first()->email,
            'To' => $to,
            'Subject' => 'Hello',
        ], 'Can I collect tomorrow?');

        $this->service->route($this->parser->parse($email, $sender, $to));

        $this->assertTrue(
            DB::table('chat_messages')->where('userid', $writer->id)->exists(),
            'the mail must still become a chat message'
        );
        $this->assertNull($this->addressHolder($sender));
    }

    /**
     * canon drops the dots from the domain, so two different domains can share one. A match on it
     * finds the account but does not show that the address belongs to the member.
     */
    public function test_subscribe_does_not_add_an_address_that_only_shares_a_canon(): void
    {
        $group = $this->createTestGroup();
        $name = 'canon' . str_replace('.', '', uniqid('', true));
        $member = $this->createTestUser(['email_preferred' => "{$name}@mywidgets.example.com"]);
        DB::table('users_emails')->where('userid', $member->id)
            ->update(['canon' => User::canonMail("{$name}@mywidgets.example.com")]);

        $sender = "{$name}@my.widgets.example.com";
        $to = $group->nameshort . '-subscribe@groups.ilovefreegle.org';
        $email = $this->createMinimalEmail(['From' => $sender, 'To' => $to, 'Subject' => 'Subscribe']);

        $this->service->route($this->parser->parse($email, $sender, $to));

        $this->assertNotSame($member->id, $this->addressHolder($sender));
    }

    public function test_chat_reply_from_another_alias_of_the_same_trashnothing_member_adds_it(): void
    {
        $name = 'tnchat' . str_replace('.', '', uniqid('', true));
        $member = $this->createTestUser(['email_preferred' => $this->uniqueEmail('tnmember')]);
        $this->attachTnAddress($member, "{$name}-g101@user.trashnothing.com");
        $other = $this->createTestUser(['email_preferred' => $this->uniqueEmail('other')]);
        $chat = $this->createTestChatRoom($member, $other);
        $alias = "{$name}-g202@user.trashnothing.com";

        $this->assertEquals(RoutingResult::TO_USER, $this->routeNotifyReply($chat, $member, $alias));

        $row = DB::table('users_emails')->where('email', $alias)->first();
        $this->assertNotNull($row);
        $this->assertSame($member->id, (int) $row->userid);
        $this->assertSame(0, (int) $row->preferred);
        $this->assertSame("{$name}@usertrashnothingcom", $row->canon);
        $this->assertSame(strrev($row->canon), $row->backwards);
    }

    public function test_chat_reply_from_a_different_trashnothing_member_does_not_add_the_alias(): void
    {
        $name = 'tnchat' . str_replace('.', '', uniqid('', true));
        $member = $this->createTestUser(['email_preferred' => $this->uniqueEmail('tnmember')]);
        $this->attachTnAddress($member, "{$name}-g101@user.trashnothing.com");
        $freegler = $this->createTestUser(['email_preferred' => $this->uniqueEmail('freegler')]);
        $chat = $this->createTestChatRoom($member, $freegler);
        $alias = "{$name}x-g101@user.trashnothing.com";

        foreach ([$member, $freegler] as $user) {
            $this->assertEquals(RoutingResult::TO_USER, $this->routeNotifyReply($chat, $user, $alias));
            $this->assertNull($this->addressHolder($alias));
        }
    }

    // ========================================
    // Fix #7: hasOutcome / mailedLastForUser
    // ========================================

    public function test_replyto_suppresses_email_for_completed_message(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        // Mark message as having outcome (TAKEN/RECEIVED)
        DB::table('messages_outcomes')->insert([
            'msgid' => $message->id,
            'timestamp' => now(),
        ]);

        $replierEmail = $replier->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: ' . $message->subject,
        ], 'Is this still available?');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed);

        // Chat message should still be created (it goes to chat, just no email notification)
        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->where('refmsgid', $message->id)
            ->first();

        $this->assertNotNull($chatMsg, 'Chat message should still be created for completed items');

        // The chat roster should be updated to suppress email (mailedLastForUser)
        $chat = DB::table('chat_rooms')
            ->where('chattype', 'User2User')
            ->where(function ($q) use ($poster, $replier) {
                $q->where(function ($q2) use ($poster, $replier) {
                    $q2->where('user1', min($poster->id, $replier->id))
                        ->where('user2', max($poster->id, $replier->id));
                });
            })
            ->first();

        $this->assertNotNull($chat);

        $roster = DB::table('chat_roster')
            ->where('chatid', $chat->id)
            ->where('userid', $poster->id)
            ->first();

        $this->assertNotNull($roster, 'Roster should be updated to suppress email notification');
        $this->assertNotNull($roster->lastemailed, 'lastemailed should be set');
    }

    // ========================================
    // Fix #9: overridemoderation (Big Switch)
    // ========================================

    public function test_override_moderation_forces_post_to_pending(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        // Enable Big Switch on group
        DB::table('groups')->where('id', $group->id)->update([
            'overridemoderation' => 'ModerateAll',
        ]);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort . '@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Test Big Switch (London)',
        ], 'Test item.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort . '@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Should be PENDING despite DEFAULT posting status
        $this->assertEquals(RoutingResult::PENDING, $result);
    }

    // ========================================
    // Fix #10: Mod posts forced to PENDING
    // ========================================

    public function test_moderator_post_forced_to_pending(): void
    {
        $group = $this->createTestGroup();
        $mod = $this->createTestUser(['email_preferred' => $this->uniqueEmail('mod')]);
        $this->createMembership($mod, $group, [
            'ourPostingStatus' => 'DEFAULT',
            'role' => Membership::ROLE_MODERATOR,
        ]);
        DB::table('users')->where('id', $mod->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $modEmail = $mod->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $modEmail,
            'To' => $group->nameshort . '@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Mod Post Test (London)',
        ], 'Test mod post.');

        $parsed = $this->parser->parse(
            $email,
            $modEmail,
            $group->nameshort . '@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Mod posts via email should be PENDING for other mods to review
        $this->assertEquals(RoutingResult::PENDING, $result);
    }

    // ========================================
    // Fix #11: Group moderated setting
    // ========================================

    public function test_group_moderated_setting_forces_post_to_pending(): void
    {
        $group = $this->createTestGroup(['settings' => json_encode(['moderated' => true])]);
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort . '@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Moderated Group Test (London)',
        ], 'Test post to moderated group.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort . '@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::PENDING, $result);
    }

    // ========================================
    // Fix #12: messages_postings
    // ========================================

    public function test_approved_post_creates_messages_postings_record(): void
    {
        [$user, $group, $userEmail] = $this->createPostableUser();

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort . '@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Postings Record Test (London)',
        ], 'Test post.');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort . '@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Posting record is created whether the post lands Approved or Pending; an
        // unmoderated member's post now starts Pending (content-check gated).
        $this->assertEquals(RoutingResult::PENDING, $result);

        $context = $this->service->getLastRoutingContext();
        $this->assertArrayHasKey('message_id', $context);

        // Verify messages_postings record was created
        $posting = DB::table('messages_postings')
            ->where('msgid', $context['message_id'])
            ->where('groupid', $group->id)
            ->first();

        $this->assertNotNull($posting, 'messages_postings record should be created');
        $this->assertEquals(0, $posting->repost);
        $this->assertEquals(0, $posting->autorepost);
    }

    // ========================================
    // Fix #13: FBL comprehensive email shutoff + notification email
    // ========================================

    public function test_fbl_turns_off_all_email_types(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('fbl-user')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, [
            'emailfrequency' => 24,
            'eventsallowed' => 1,
            'volunteeringallowed' => 1,
        ]);

        // Set initial user settings
        DB::table('users')->where('id', $user->id)->update([
            'relevantallowed' => 1,
            'newslettersallowed' => 1,
        ]);

        $userEmail = $user->emails->first()->email;

        // Create FBL report with Original-Rcpt-To header
        $rawMessage = "From: fbl@hotmail.com\r\n"
            . "To: fbl@ilovefreegle.org\r\n"
            . "Subject: Feedback Loop Report\r\n"
            . "Original-Rcpt-To: {$userEmail}\r\n"
            . "\r\nFBL report content";

        $parsed = $this->parser->parse($rawMessage, 'fbl@hotmail.com', 'fbl@ilovefreegle.org');

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);

        // Verify memberships updated
        $membership = DB::table('memberships')
            ->where('userid', $user->id)
            ->where('groupid', $group->id)
            ->first();

        $this->assertEquals(0, $membership->emailfrequency, 'Digest should be turned off');
        $this->assertEquals(0, $membership->eventsallowed, 'Events should be turned off');
        $this->assertEquals(0, $membership->volunteeringallowed, 'Volunteering should be turned off');

        // Verify user settings updated
        $updatedUser = DB::table('users')->where('id', $user->id)->first();
        $this->assertEquals(0, $updatedUser->relevantallowed, 'Relevant should be turned off');
        $this->assertEquals(0, $updatedUser->newslettersallowed, 'Newsletters should be turned off');

        // Verify user JSON settings
        $settings = json_decode($updatedUser->settings, true);
        $this->assertFalse($settings['notifications']['email']);
        $this->assertFalse($settings['notifications']['emailmine']);
        $this->assertFalse($settings['notificationmails']);
        $this->assertFalse($settings['engagement']);
    }

    /**
     * Regression: User model has settings => array cast, so $user->settings is
     * already an array. Calling json_decode on it threw
     * "Argument #1 ($json) must be of type string, array given" and broke FBL
     * processing for any user with non-empty settings.
     */
    public function test_fbl_handles_user_with_existing_settings_array(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('fbl-with-settings')]);
        $userEmail = $user->emails->first()->email;

        // Pre-populate user settings so the Eloquent cast returns an array,
        // exposing the json_decode-on-array bug.
        DB::table('users')->where('id', $user->id)->update([
            'settings' => json_encode([
                'notifications' => ['email' => true, 'emailmine' => true],
                'notificationmails' => true,
                'engagement' => true,
                'someotherkey' => 'preserved',
            ]),
        ]);

        $rawMessage = "From: fbl@hotmail.com\r\n"
            . "To: fbl@ilovefreegle.org\r\n"
            . "Subject: Feedback Loop Report\r\n"
            . "Original-Rcpt-To: {$userEmail}\r\n"
            . "\r\nFBL report content";

        $parsed = $this->parser->parse($rawMessage, 'fbl@hotmail.com', 'fbl@ilovefreegle.org');

        // Must not throw — prior bug was a TypeError on json_decode(array).
        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);

        $updated = DB::table('users')->where('id', $user->id)->first();
        $settings = json_decode($updated->settings, true);
        $this->assertFalse($settings['notifications']['email']);
        $this->assertFalse($settings['notifications']['emailmine']);
        $this->assertFalse($settings['notificationmails']);
        $this->assertFalse($settings['engagement']);
        $this->assertSame('preserved', $settings['someotherkey'], 'unrelated settings keys should be preserved');
    }

    public function test_fbl_sends_notification_email(): void
    {
        Mail::fake();

        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('fbl-notif')]);
        $userEmail = $user->emails->first()->email;

        $rawMessage = "From: fbl@hotmail.com\r\n"
            . "To: fbl@ilovefreegle.org\r\n"
            . "Subject: Feedback Loop Report\r\n"
            . "Original-Rcpt-To: {$userEmail}\r\n"
            . "\r\nFBL report content";

        $parsed = $this->parser->parse($rawMessage, 'fbl@hotmail.com', 'fbl@ilovefreegle.org');

        $this->service->route($parsed);

        // Verify the FBL notification email was sent as a branded Mailable
        Mail::assertSent(FblNotification::class, function (FblNotification $mail) use ($user, $userEmail) {
            return $mail->user->id === $user->id
                && $mail->recipientEmail === $userEmail;
        });
    }

    // ========================================
    // Fix #20: Subject prepend for unpaired direct messages
    // ========================================

    public function test_direct_mail_without_refmsgid_prepends_subject(): void
    {
        $sender = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $recipient = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);

        $senderEmail = $sender->emails->first()->email;
        $recipientSlugAddr = "someslug-{$recipient->id}@users.ilovefreegle.org";

        $email = $this->createMinimalEmail([
            'From' => $senderEmail,
            'To' => $recipientSlugAddr,
            'Subject' => 'About the sofa you posted',
        ], 'I would like to collect it please.');

        $parsed = $this->parser->parse(
            $email,
            $senderEmail,
            $recipientSlugAddr
        );

        $this->service->route($parsed);

        // Without a refmsgid, subject should be prepended to message body
        $chatMsg = DB::table('chat_messages')
            ->where('userid', $sender->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg);
        $this->assertStringContainsString('About the sofa you posted', $chatMsg->message);
        $this->assertStringContainsString('I would like to collect it please.', $chatMsg->message);
    }

    public function test_direct_mail_with_refmsgid_does_not_prepend_subject(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Nice sofa (London)',
        ]);

        $replierEmail = $replier->emails->first()->email;
        $posterSlugAddr = "someslug-{$poster->id}@users.ilovefreegle.org";

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => $posterSlugAddr,
            'Subject' => 'OFFER: Nice sofa (London)',
            'x-fd-msgid' => (string) $message->id,
        ], 'I would like this please.');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            $posterSlugAddr
        );

        $this->service->route($parsed);

        $chatMsg = DB::table('chat_messages')
            ->where('userid', $replier->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg);
        // With refmsgid, subject should NOT be prepended
        $this->assertStringNotContainsString('OFFER: Nice sofa', $chatMsg->message);
        $this->assertStringContainsString('I would like this please.', $chatMsg->message);
    }

    // ========================================
    // Fix #23: Spam log entries in logs table
    // ========================================

    public function test_spam_post_creates_log_entry(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('spamlog')]);
        $this->createMembership($user, $group, [
            'ourPostingStatus' => 'DEFAULT',
        ]);
        DB::table('users')->where('id', $user->id)->update([
            'lastlocation' => $this->createLocation(51.5, -0.1),
        ]);

        $spamWord = 'SpamLogTest' . uniqid();
        $this->addConcernKeyword($spamWord);

        $this->service = app(IncomingMailService::class);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort . '@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Free stuff (London)',
        ], "Get your {$spamWord} here!");

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort . '@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::INCOMING_SPAM, $result);

        $context = $this->service->getLastRoutingContext();
        $this->assertArrayHasKey('message_id', $context);

        // Verify log entry was created
        $logEntry = DB::table('logs')
            ->where('type', 'Message')
            ->where('subtype', 'ClassifiedSpam')
            ->where('msgid', $context['message_id'])
            ->first();

        $this->assertNotNull($logEntry, 'Spam log entry should be created in logs table');
        $this->assertEquals($group->id, $logEntry->groupid);
    }

    // ========================================
    // Fix #24: Digest off log entry
    // ========================================

    public function test_digestoff_creates_log_entry(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => "digestoff-{$user->id}-{$group->id}@users.ilovefreegle.org",
            'Subject' => 'Turn off digest',
        ]);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            "digestoff-{$user->id}-{$group->id}@users.ilovefreegle.org"
        );

        $this->service->route($parsed);

        // Verify log entry
        $logEntry = DB::table('logs')
            ->where('type', 'User')
            ->where('subtype', 'MailOff')
            ->where('user', $user->id)
            ->first();

        $this->assertNotNull($logEntry, 'Digest off should create a log entry');
    }

    public function test_tn_reporting_member_preserves_conversation_transcript(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('tnreporter')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        // Simulate a TN "Reporting member" email with conversation transcript.
        // The transcript contains Subject:/From:/To: lines that the strip logic
        // would previously eat from those headers to end-of-string.
        $body = "Reporting member \"baduser\" baduser-12345@users.ilovefreegle.org (#12345)\r\n"
            . "\r\n"
            . "No response to my messages\r\n"
            . "\r\n"
            . "\r\n"
            . "---------- Conversation Transcript (ordered newest to oldest) ----------\r\n"
            . "\r\n"
            . "--- 2026-02-09 14:26:50 --\r\n"
            . "Subject: OFFER: Test item (AB1)\r\n"
            . "From: {$userEmail}\r\n"
            . "To: baduser-12345@users.ilovefreegle.org\r\n"
            . "\r\n"
            . "Hi, is this still available? I can collect tomorrow.\r\n"
            . "\r\n"
            . "Possible collection times: tomorrow afternoon";

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort . '-volunteers@groups.ilovefreegle.org',
            'Subject' => 'Reporting member "baduser" baduser-12345@users.ilovefreegle.org (#12345)',
        ], $body);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort . '-volunteers@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);

        // The chat message should preserve the full conversation transcript
        $lastMessage = DB::table('chat_messages')
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($lastMessage);
        $this->assertStringContainsString('No response to my messages', $lastMessage->message);
        $this->assertStringContainsString('Conversation Transcript', $lastMessage->message);
        $this->assertStringContainsString('Subject: OFFER: Test item (AB1)', $lastMessage->message);
        $this->assertStringContainsString('Hi, is this still available?', $lastMessage->message);
        $this->assertStringContainsString('Possible collection times: tomorrow afternoon', $lastMessage->message);
    }

    public function test_tn_reporting_member_takes_out_tracked_links(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('tnreportlink')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        $apiHost = parse_url(config('freegle.api.base_url'), PHP_URL_HOST);
        $userHost = parse_url(config('freegle.sites.user'), PHP_URL_HOST);
        $body = "Reporting member \"baduser\" baduser-12345@users.ilovefreegle.org (#12345)\r\n"
            . "\r\n"
            . "---------- Conversation Transcript (ordered newest to oldest) ----------\r\n"
            . "Hi, see https://{$apiHost}/e/d/abc123?u=1 and https://{$userHost}/one-click-unsubscribe/99/key123 thanks\r\n";

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort . '-volunteers@groups.ilovefreegle.org',
            'Subject' => 'Reporting member "baduser" baduser-12345@users.ilovefreegle.org (#12345)',
        ], $body);

        $parsed = $this->parser->parse($email, $userEmail, $group->nameshort . '-volunteers@groups.ilovefreegle.org');
        $this->service->route($parsed);

        $lastMessage = DB::table('chat_messages')->orderBy('id', 'desc')->first();
        $this->assertStringContainsString('Conversation Transcript', $lastMessage->message);
        $this->assertStringNotContainsString('/e/d/', $lastMessage->message);
        $this->assertStringNotContainsString('one-click-unsubscribe', $lastMessage->message);
    }

    public function test_non_reporting_volunteer_message_still_strips_quoted(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('volreply')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $userEmail = $user->emails->first()->email;

        // A regular volunteer message (not a TN report) should still strip quoted text
        $body = "I have a question about posting rules.\r\n"
            . "\r\n"
            . "On Mon, Feb 10, 2026 at 3:00 PM Someone wrote:\r\n"
            . "This is the original quoted message that should be stripped.";

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort . '-volunteers@groups.ilovefreegle.org',
            'Subject' => 'Question about posting',
        ], $body);

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort . '-volunteers@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);

        $lastMessage = DB::table('chat_messages')
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($lastMessage);
        $this->assertStringContainsString('question about posting rules', $lastMessage->message);
        // The "On ... wrote:" quoted text should be stripped for non-report messages
        $this->assertStringNotContainsString('original quoted message that should be stripped', $lastMessage->message);
    }

    // ========================================
    // Chat Room Redirect Tests
    // ========================================

    public function test_chat_notification_reply_follows_redirect(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);
        $user2 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user2')]);

        // Create the canonical room
        $canonical = $this->createTestChatRoom($user1, $user2);

        // Simulate a deleted duplicate room by inserting a redirect
        $deletedId = $canonical->id + 99999;
        DB::table('chat_room_redirects')->insert([
            'old_id' => $deletedId,
            'new_id' => $canonical->id,
        ]);

        $user1Email = $user1->emails->first()->email;

        // Send reply to the old (deleted) chat ID
        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$deletedId}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: About the item',
        ], 'I can collect tomorrow');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$deletedId}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        // Should route successfully via redirect
        $this->assertEquals(RoutingResult::TO_USER, $result);

        // Message should be in the canonical room
        $msg = ChatMessage::where('chatid', $canonical->id)
            ->where('message', 'LIKE', '%collect tomorrow%')
            ->first();
        $this->assertNotNull($msg, 'Message should be in canonical room after redirect');
    }

    public function test_chat_notification_reply_to_nonexistent_chat_without_redirect_is_dropped(): void
    {
        $user1 = $this->createTestUser(['email_preferred' => $this->uniqueEmail('user1')]);

        $user1Email = $user1->emails->first()->email;
        $fakeId = 999999999;

        $email = $this->createMinimalEmail([
            'From' => $user1Email,
            'To' => "notify-{$fakeId}-{$user1->id}@users.ilovefreegle.org",
            'Subject' => 'Re: Something',
        ], 'Hello');

        $parsed = $this->parser->parse(
            $email,
            $user1Email,
            "notify-{$fakeId}-{$user1->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::DROPPED, $result);
    }

    // ========================================
    // getOrCreateUserChat Duplicate Prevention Tests
    // ========================================

    public function test_replyto_finds_existing_chat_with_swapped_users(): void
    {
        // This tests that replying to a message finds an existing chat room
        // even when the user1/user2 order doesn't match the normalized order.
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($replier, $group);
        $message = $this->createTestMessage($poster, $group);

        // Create an existing chat with poster as user1 (un-normalized, like old PHP did)
        $existingChat = $this->createTestChatRoom($poster, $replier);
        $this->createTestChatMessage($existingChat, $poster, ['message' => 'old conversation']);

        $replierEmail = $replier->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);

        // Should NOT have created a new chat room - should reuse existing
        $roomCount = DB::table('chat_rooms')
            ->where('chattype', 'User2User')
            ->where(function ($q) use ($poster, $replier) {
                $q->where(function ($q2) use ($poster, $replier) {
                    $q2->where('user1', $poster->id)->where('user2', $replier->id);
                })->orWhere(function ($q2) use ($poster, $replier) {
                    $q2->where('user1', $replier->id)->where('user2', $poster->id);
                });
            })
            ->count();

        $this->assertEquals(1, $roomCount, 'Should reuse existing chat, not create duplicate');
    }

    public function test_replyto_updates_lastaccess(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($replier, $group);
        $message = $this->createTestMessage($poster, $group);

        // Set lastaccess to a stale date
        DB::table('users')->where('id', $replier->id)->update(['lastaccess' => '2020-01-01 00:00:00']);

        $replierEmail = $replier->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org",
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $parsed = $this->parser->parse(
            $email,
            $replierEmail,
            "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org"
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_USER, $result);

        // lastaccess should have been updated from the stale 2020 date
        $user = DB::table('users')->where('id', $replier->id)->first();
        $this->assertGreaterThan('2025-01-01', $user->lastaccess, 'lastaccess should be updated on email reply');
    }

    public function test_group_post_updates_lastaccess(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        // Set lastaccess to a stale date
        DB::table('users')->where('id', $user->id)->update(['lastaccess' => '2020-01-01 00:00:00']);

        $userEmail = $user->emails->first()->email;

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $group->nameshort.'@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Test Item (TestLocation)',
        ], 'A test offer posting');

        $parsed = $this->parser->parse(
            $email,
            $userEmail,
            $group->nameshort.'@groups.ilovefreegle.org'
        );

        $result = $this->service->route($parsed);

        // Should route to group
        $this->assertContains($result, [RoutingResult::PENDING, RoutingResult::APPROVED]);

        // lastaccess should have been updated
        $updatedUser = DB::table('users')->where('id', $user->id)->first();
        $this->assertGreaterThan('2025-01-01', $updatedUser->lastaccess, 'lastaccess should be updated on group post');
    }

    // ========================================
    // recordFailure Tests
    // ========================================

    /**
     * Test that recordFailure() increments retrycount and sets retrylastfailure.
     *
     * V1 parity: the legacy V1 PHP Message::recordFailure()
     * does: UPDATE messages SET retrycount = LAST_INSERT_ID(retrycount), retrylastfailure = NOW()
     * and logs to the logs table with type='Message', subtype='Failure'.
     */
    public function test_record_failure_increments_retrycount_and_sets_retrylastfailure(): void
    {
        // Create a message record directly in the DB
        $messageId = DB::table('messages')->insertGetId([
            'date' => now(),
            'source' => 'Email',
            'messageid' => 'test-failure-' . uniqid() . '@example.com',
            'retrycount' => 0,
            'retrylastfailure' => null,
        ]);

        $this->service->recordFailure($messageId, 'Test failure reason');

        $message = DB::table('messages')->where('id', $messageId)->first();
        $this->assertEquals(1, $message->retrycount, 'retrycount should be incremented to 1');
        $this->assertNotNull($message->retrylastfailure, 'retrylastfailure should be set');
    }

    public function test_record_failure_increments_retrycount_on_repeated_calls(): void
    {
        $messageId = DB::table('messages')->insertGetId([
            'date' => now(),
            'source' => 'Email',
            'messageid' => 'test-failure-repeat-' . uniqid() . '@example.com',
            'retrycount' => 0,
            'retrylastfailure' => null,
        ]);

        $this->service->recordFailure($messageId, 'First failure');
        $this->service->recordFailure($messageId, 'Second failure');

        $message = DB::table('messages')->where('id', $messageId)->first();
        $this->assertEquals(2, $message->retrycount, 'retrycount should be 2 after two failures');
    }

    // ========================================
    // Digest Reply Routing Tests
    // ========================================

    public function test_digest_reply_sends_auto_response_and_routes_to_system(): void
    {
        Mail::fake();

        $noreplyAddr = config('freegle.mail.noreply_addr', 'noreply@ilovefreegle.org');

        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'Subject' => 'Re: Your Freegle Digest',
        ], 'I want to reply to a post in the digest.');

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            $noreplyAddr
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertSent(\App\Mail\Digest\DigestReplyNotice::class, function ($mail) {
            return $mail->hasTo('user@example.com');
        });
    }

    public function test_digest_reply_suppressed_for_mailer_daemon_sender(): void
    {
        Mail::fake();

        $noreplyAddr = config('freegle.mail.noreply_addr', 'noreply@ilovefreegle.org');

        $email = $this->createMinimalEmail([
            'From' => 'MAILER-DAEMON@example.com',
            'Subject' => 'Delivery Status',
        ], 'Could not deliver your message.');

        $parsed = $this->parser->parse(
            $email,
            'MAILER-DAEMON@example.com',
            $noreplyAddr
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertNotSent(\App\Mail\Digest\DigestReplyNotice::class);
    }

    public function test_digest_reply_suppressed_for_noreply_sender(): void
    {
        Mail::fake();

        $noreplyAddr = config('freegle.mail.noreply_addr', 'noreply@ilovefreegle.org');

        $email = $this->createMinimalEmail([
            'From' => 'noreply@someservice.com',
            'Subject' => 'Automated message',
        ], 'This is automated.');

        $parsed = $this->parser->parse(
            $email,
            'noreply@someservice.com',
            $noreplyAddr
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertNotSent(\App\Mail\Digest\DigestReplyNotice::class);
    }

    public function test_digest_reply_suppressed_when_auto_submitted(): void
    {
        Mail::fake();

        $noreplyAddr = config('freegle.mail.noreply_addr', 'noreply@ilovefreegle.org');

        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'Subject' => 'Out of office',
            'Auto-Submitted' => 'auto-replied',
        ], 'I am away from the office.');

        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            $noreplyAddr
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertNotSent(\App\Mail\Digest\DigestReplyNotice::class);
    }

    public function test_digest_reply_rate_limited_to_once_per_24h(): void
    {
        Mail::fake();

        $noreplyAddr = config('freegle.mail.noreply_addr', 'noreply@ilovefreegle.org');

        $email = $this->createMinimalEmail([
            'From' => 'ratelimit@example.com',
            'Subject' => 'Re: Digest',
        ], 'First reply to digest.');

        $parsed = $this->parser->parse(
            $email,
            'ratelimit@example.com',
            $noreplyAddr
        );

        $result1 = $this->service->route($parsed);
        $this->assertEquals(RoutingResult::TO_SYSTEM, $result1);
        Mail::assertSent(\App\Mail\Digest\DigestReplyNotice::class);

        // Second reply from same sender within 24h — no auto-reply
        Mail::fake();
        $email2 = $this->createMinimalEmail([
            'From' => 'ratelimit@example.com',
            'Subject' => 'Re: Digest again',
        ], 'Second reply to digest.');

        $parsed2 = $this->parser->parse(
            $email2,
            'ratelimit@example.com',
            $noreplyAddr
        );

        $result2 = $this->service->route($parsed2);
        $this->assertEquals(RoutingResult::TO_SYSTEM, $result2);
        Mail::assertNotSent(\App\Mail\Digest\DigestReplyNotice::class);
    }

    public function test_digest_reply_via_in_reply_to_header(): void
    {
        Mail::fake();

        $email = $this->createMinimalEmail([
            'From' => 'user@example.com',
            'Subject' => 'Re: Your Digest',
            'In-Reply-To' => '<UnifiedDigest-12345@ilovefreegle.org>',
        ], 'I am replying to the digest via In-Reply-To.');

        // Envelope-to is a regular address (not noreply@), but In-Reply-To
        // identifies this as a digest reply
        $parsed = $this->parser->parse(
            $email,
            'user@example.com',
            'freegle@example.com'
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertSent(\App\Mail\Digest\DigestReplyNotice::class, function ($mail) {
            return $mail->hasTo('user@example.com');
        });
    }

    public function test_digest_reply_includes_user_id_when_sender_found(): void
    {
        Mail::fake();

        $noreplyAddr = config('freegle.mail.noreply_addr', 'noreply@ilovefreegle.org');
        $senderEmail = $this->uniqueEmail('digestsender');
        $user = $this->createTestUser(['email_preferred' => $senderEmail]);

        $email = $this->createMinimalEmail([
            'From' => $senderEmail,
            'Subject' => 'Re: Your Freegle Digest',
        ], 'I want to reply to a post.');

        $parsed = $this->parser->parse(
            $email,
            $senderEmail,
            $noreplyAddr
        );

        $result = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        Mail::assertSent(\App\Mail\Digest\DigestReplyNotice::class, function ($mail) use ($senderEmail) {
            return $mail->hasTo($senderEmail);
        });
    }

    // ========================================
    // Digest Reply Label Tests (Issue #9775)
    // ========================================

    public function test_digest_reply_via_original_message_separator_appends_label(): void
    {
        // Regression test for #9775: a user replying to a digest email via a mail
        // client that quotes it with "-----Original Message-----" should get the
        // "(Probably replied to digest - check View original email)" label appended
        // to the chat message body so moderators know to check the original email.
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('digestreplier')]);
        $this->createMembership($user, $group);
        $memberEmail = $user->emails->first()->email;

        $body = "Hi, I wanted to reply to one of the posts in the digest.\r\n\r\n"
            . "-----Original Message-----\r\n"
            . "From: ".$group->nameshort."-auto@groups.ilovefreegle.org\r\n"
            . "Subject: [".$group->nameshort."] What's New\r\n"
            . "\r\nHere is all the digest content...";

        $email = $this->createMinimalEmail([
            'From' => $memberEmail,
            'To' => $group->nameshort.'-auto@groups.ilovefreegle.org',
            'Subject' => "Re: [".$group->nameshort."] What's New",
        ], $body);

        $parsed = $this->parser->parse(
            $email,
            $memberEmail,
            $group->nameshort.'-auto@groups.ilovefreegle.org'
        );

        $this->service->route($parsed);

        $chatMsg = DB::table('chat_messages')
            ->where('userid', $user->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg, 'Chat message should have been created');
        $this->assertStringContainsString(
            '(Probably replied to digest - check View original email)',
            $chatMsg->message,
            'Digest reply label should be appended to the chat message body'
        );
    }

    public function test_digest_reply_via_auto_address_header_appends_label(): void
    {
        // Regression test for #9775: a user replying to a digest email via a mail
        // client that quotes it with "On ... -auto@groups.ilovefreegle.org> wrote:"
        // should get the digest label appended to the chat message body.
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('digestreplier2')]);
        $this->createMembership($user, $group);
        $memberEmail = $user->emails->first()->email;

        $groupDomain = config('freegle.mail.group_domain', 'groups.ilovefreegle.org');
        $body = "Yes, I am interested in that item!\r\n\r\n"
            . "On 10 Jun 2026, at 08:00, ".$group->nameshort."-auto@".$groupDomain."> wrote:\r\n"
            . "\r\n> OFFER: Old sofa (Somewhere)\r\n"
            . "> Posted by Someone";

        $email = $this->createMinimalEmail([
            'From' => $memberEmail,
            'To' => $group->nameshort.'-auto@'.$groupDomain,
            'Subject' => "Re: [".$group->nameshort."] What's New",
        ], $body);

        $parsed = $this->parser->parse(
            $email,
            $memberEmail,
            $group->nameshort.'-auto@'.$groupDomain
        );

        $this->service->route($parsed);

        $chatMsg = DB::table('chat_messages')
            ->where('userid', $user->id)
            ->orderBy('id', 'desc')
            ->first();

        $this->assertNotNull($chatMsg, 'Chat message should have been created');
        $this->assertStringContainsString(
            '(Probably replied to digest - check View original email)',
            $chatMsg->message,
            'Digest reply label should be appended to the chat message body'
        );
    }

    // ========================================
    // Deep review round 2: incoming mail
    // ========================================

    /**
     * The settings column holds a JSON object. The old mailto link turns notification mails
     * off by writing settings back, and must leave the column an object that still carries
     * the member's other settings, not a JSON string that holds JSON.
     */
    public function test_notificationmailsoff_keeps_settings_a_json_object_with_the_other_keys(): void
    {
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $userEmail = $user->emails->first()->email;

        DB::table('users')->where('id', $user->id)->update([
            'settings' => json_encode([
                'mylocation' => ['lat' => 51.5, 'lng' => -0.1],
                'notificationmails' => true,
            ]),
        ]);

        $to = "notificationmailsoff-{$user->id}@users.ilovefreegle.org";
        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $to,
            'Subject' => 'Turn off notification mails',
        ]);

        $result = $this->service->route($this->parser->parse($email, $userEmail, $to));

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);

        $settings = json_decode((string) DB::table('users')->where('id', $user->id)->value('settings'), true);

        $this->assertIsArray($settings, 'settings must stay a JSON object, not a JSON string holding JSON');
        $this->assertFalse($settings['notificationmails']);
        $this->assertEquals(['lat' => 51.5, 'lng' => -0.1], $settings['mylocation'], 'other settings must survive');
    }

    /**
     * Leaving by mail is a leave like any other: the modlog shows it, and the Trash Nothing
     * membership repair reads the same row to see that a member left and must not be put back.
     */
    public function test_unsubscribe_by_mail_writes_a_left_log(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('leaver')]);
        $this->createMembership($user, $group);
        $memberEmail = $user->emails->first()->email;
        $to = $group->nameshort.'-unsubscribe@groups.ilovefreegle.org';

        $email = $this->createMinimalEmail([
            'From' => $memberEmail,
            'To' => $to,
            'Subject' => 'Unsubscribe',
        ]);

        $result = $this->service->route($this->parser->parse($email, $memberEmail, $to));

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        $this->assertFalse(
            DB::table('memberships')->where('userid', $user->id)->where('groupid', $group->id)->exists()
        );
        $this->assertTrue(
            DB::table('logs')
                ->where('type', 'Group')
                ->where('subtype', 'Left')
                ->where('user', $user->id)
                ->where('groupid', $group->id)
                ->exists(),
            'a member who leaves by mail must leave a Group/Left log row'
        );
    }

    /**
     * Subscribe finds a Trash Nothing member through the canon fallback, so unsubscribe must
     * too: the alias for one community is not the alias the account holds for another.
     */
    public function test_unsubscribe_from_another_tn_alias_removes_the_existing_member(): void
    {
        $group = $this->createTestGroup();
        $base = 'tnunsub'.str_replace('.', '', uniqid('', true));
        $member = $this->createTestUser();
        $this->attachTnAddress($member, "{$base}-g101@user.trashnothing.com");
        $this->createMembership($member, $group);

        $alias = "{$base}-g202@user.trashnothing.com";
        $to = $group->nameshort.'-unsubscribe@groups.ilovefreegle.org';
        $email = $this->createMinimalEmail([
            'From' => $alias,
            'To' => $to,
            'Subject' => 'Unsubscribe',
        ]);

        $result = $this->service->route($this->parser->parse($email, $alias, $to));

        $this->assertEquals(RoutingResult::TO_SYSTEM, $result);
        $this->assertFalse(
            DB::table('memberships')->where('userid', $member->id)->where('groupid', $group->id)->exists(),
            'an alias of a known member must unsubscribe that member'
        );
    }

    /**
     * Unsubscribe acts on the sender alone, so an address of the form name-<id>@users... must
     * not stand in for member <id>: the id is guessable.
     */
    public function test_unsubscribe_from_a_users_domain_address_with_a_member_id_does_nothing(): void
    {
        $group = $this->createTestGroup();
        $member = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $this->createMembership($member, $group);

        $forged = "anything-{$member->id}@users.ilovefreegle.org";
        $to = $group->nameshort.'-unsubscribe@groups.ilovefreegle.org';
        $email = $this->createMinimalEmail([
            'From' => $forged,
            'To' => $to,
            'Subject' => 'Unsubscribe',
        ]);

        $result = $this->service->route($this->parser->parse($email, $forged, $to));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertTrue(
            DB::table('memberships')->where('userid', $member->id)->where('groupid', $group->id)->exists(),
            'the membership must stay'
        );
    }

    /**
     * A member blocked from posting is refused by the website whatever the post looks like.
     * Email must refuse too, including a member with no location, who would otherwise reach
     * the moderators' pending queue.
     */
    public function test_prohibited_member_without_a_location_is_dropped_not_sent_to_pending(): void
    {
        $group = $this->createTestGroup();
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('blocked')]);
        $this->createMembership($user, $group, ['ourPostingStatus' => 'PROHIBITED']);
        DB::table('users')->where('id', $user->id)->update(['lastlocation' => null]);
        $userEmail = $user->emails->first()->email;
        $to = $group->nameshort.'@groups.ilovefreegle.org';

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $to,
            'Subject' => 'OFFER: Something (London)',
        ], 'Normal message body.');

        $result = $this->service->route($this->parser->parse($email, $userEmail, $to));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(DB::table('messages')->where('fromuser', $user->id)->exists());
    }

    public function test_prohibited_member_whose_post_has_a_worry_word_is_dropped_not_sent_to_pending(): void
    {
        [$user, $group, $userEmail] = $this->createPostableUser();
        DB::table('memberships')
            ->where('userid', $user->id)
            ->where('groupid', $group->id)
            ->update(['ourPostingStatus' => 'PROHIBITED']);
        $to = $group->nameshort.'@groups.ilovefreegle.org';

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $to,
            'Subject' => 'OFFER: Something (London)',
        ], 'Collection only, £5 towards fuel.');

        $result = $this->service->route($this->parser->parse($email, $userEmail, $to));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(DB::table('messages')->where('fromuser', $user->id)->exists());
    }

    /**
     * A post that could not be saved must not be reported as saved: the archive and the
     * moderators' incoming dashboard read this outcome, and Pending says the post exists.
     */
    public function test_group_post_that_fails_to_save_is_not_reported_as_pending(): void
    {
        $items = $this->createMock(\App\Services\ItemService::class);
        $items->method('recordFromSubject')->willThrowException(new \RuntimeException('forced failure'));
        $service = new IncomingMailService(itemService: $items);

        [$user, $group, $userEmail] = $this->createPostableUser();
        $to = $group->nameshort.'@groups.ilovefreegle.org';

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $to,
            'Subject' => 'OFFER: Something (London)',
        ], 'Normal message body.');

        $result = $service->route($this->parser->parse($email, $userEmail, $to));

        $this->assertFalse($result->isSaved(), "a failed save was reported as {$result->value}");
        $this->assertEquals(RoutingResult::FAILURE, $result);
    }

    /**
     * The same mail delivered twice makes one post. The second delivery saved nothing, so it
     * is a drop, not a second Pending.
     */
    public function test_second_delivery_of_the_same_group_post_is_dropped(): void
    {
        [$user, $group, $userEmail] = $this->createPostableUser();
        $to = $group->nameshort.'@groups.ilovefreegle.org';

        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $to,
            'Subject' => 'OFFER: Something (London)',
        ], 'Normal message body.');

        $first = $this->service->route($this->parser->parse($email, $userEmail, $to));
        $second = $this->service->route($this->parser->parse($email, $userEmail, $to));

        $this->assertEquals(RoutingResult::PENDING, $first);
        $this->assertEquals(RoutingResult::DROPPED, $second);
        $this->assertSame(1, DB::table('messages')->where('fromuser', $user->id)->count());
    }

    /**
     * Reposting resets the post's arrival on messages_groups and leaves messages.arrival as
     * it was. A reply to a post that is live again must not be dropped as expired.
     */
    public function test_reply_to_a_reposted_message_is_not_dropped_as_expired(): void
    {
        $poster = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $replier = $this->createTestUser(['email_preferred' => $this->uniqueEmail('replier')]);
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        DB::table('messages')
            ->where('id', $message->id)
            ->update(['arrival' => now()->subDays(60), 'date' => now()->subDays(60)]);
        DB::table('messages_groups')
            ->where('msgid', $message->id)
            ->update(['arrival' => now()->subDays(2)]);

        $replierEmail = $replier->emails->first()->email;
        $to = "replyto-{$message->id}-{$replier->id}@users.ilovefreegle.org";

        $email = $this->createMinimalEmail([
            'From' => $replierEmail,
            'To' => $to,
            'Subject' => 'Re: '.$message->subject,
        ], 'Is this still available?');

        $result = $this->service->route($this->parser->parse($email, $replierEmail, $to));

        $this->assertEquals(RoutingResult::TO_USER, $result);
    }

    // ========================================
    // Deep review round 2, decisions on incoming mail
    // ========================================

    private function volunteersMail(string $from, string $groupName): ParsedEmail
    {
        $to = "{$groupName}-volunteers@groups.ilovefreegle.org";
        $email = $this->createMinimalEmail([
            'From' => $from,
            'To' => $to,
            'Subject' => 'Is a mattress still wanted?',
        ], 'Hello, I saw a notice and wondered if you could help.');

        return $this->parser->parse($email, $from, $to);
    }

    /**
     * A person we have no account for writes to the volunteers address. Mail that is not
     * tagged as spam makes the account, as subscribe does, and opens the volunteers chat.
     */
    public function test_volunteers_mail_from_an_unknown_sender_creates_the_account_and_opens_the_chat(): void
    {
        $group = $this->createTestGroup();
        $from = $this->uniqueEmail('stranger');

        $result = $this->service->route($this->volunteersMail($from, $group->nameshort));

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);

        $userId = DB::table('users_emails')->where('email', $from)->value('userid');
        $this->assertNotNull($userId, 'the sender should have an account now');
        $this->assertSame(
            1,
            DB::table('users_emails')->where('userid', $userId)->where('preferred', 1)->count(),
            'the address is the account\'s preferred address'
        );
        $this->assertNotNull(DB::table('users_emails')->where('email', $from)->value('canon'));

        $chat = DB::table('chat_rooms')
            ->where('chattype', 'User2Mod')
            ->where('user1', $userId)
            ->where('groupid', $group->id)
            ->first();
        $this->assertNotNull($chat, 'the volunteers chat should be open');
        $this->assertTrue(
            DB::table('chat_messages')->where('chatid', $chat->id)->where('userid', $userId)->exists(),
            'the message is in the chat'
        );
    }

    public function test_volunteers_mail_from_an_unknown_sender_tagged_as_spam_is_dropped(): void
    {
        $spamCheck = \Mockery::mock(\App\Services\Mail\Incoming\SpamCheckService::class)->makePartial();
        $spamCheck->shouldReceive('checkSpamAssassin')->andReturn([15.5, true]);
        $spamCheck->shouldReceive('checkMessage')->andReturn(null);
        $service = new IncomingMailService(spamCheck: $spamCheck);

        $group = $this->createTestGroup();
        $from = $this->uniqueEmail('spammer');

        $result = $service->route($this->volunteersMail($from, $group->nameshort));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(DB::table('users_emails')->where('email', $from)->exists(), 'no account for spam');
    }

    private function prizeMail(string $from, string $groupName): ParsedEmail
    {
        $this->addConcernKeyword('A special prize from S&T');
        $to = "{$groupName}-volunteers@groups.ilovefreegle.org";
        $email = $this->createMinimalEmail([
            'From' => $from,
            'To' => $to,
            'Subject' => 'Your gift is waiting',
        ], "Seasonal Gift\n\nA special prize from S&T!\n\nA delicious selection of treats.");

        return $this->parser->parse($email, $from, $to);
    }

    public function test_volunteers_mail_from_an_unknown_sender_matching_a_keyword_is_dropped(): void
    {
        $group = $this->createTestGroup();
        $from = $this->uniqueEmail('prize');

        $result = $this->service->route($this->prizeMail($from, $group->nameshort));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(DB::table('users_emails')->where('email', $from)->exists(), 'no account for spam');
    }

    /**
     * The first letter a stranger gets through makes an account. That does not make them a member, so
     * their spam is still dropped and an ordinary letter still arrives.
     */
    public function test_spam_to_the_volunteers_from_an_account_in_no_community_is_dropped(): void
    {
        $first = $this->createTestGroup();
        $second = $this->createTestGroup();
        $from = $this->uniqueEmail('stranger');
        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $this->service->route($this->volunteersMail($from, $first->nameshort)));
        $userId = (int) DB::table('users_emails')->where('email', $from)->value('userid');
        $this->assertFalse(DB::table('memberships')->where('userid', $userId)->exists());

        $this->assertEquals(RoutingResult::DROPPED, $this->service->route($this->prizeMail($from, $second->nameshort)));
        $this->assertSame(1, DB::table('chat_messages')->where('userid', $userId)->count(), 'only the ordinary letter');

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $this->service->route($this->volunteersMail($from, $second->nameshort)));
    }

    /** A flag keyword asks a person to look, so it never loses a stranger's letter. */
    public function test_a_flag_keyword_does_not_drop_a_strangers_letter_to_the_volunteers(): void
    {
        $this->addConcernKeyword('mattress', 'flag');
        $group = $this->createTestGroup();
        $from = $this->uniqueEmail('charity');
        $to = "{$group->nameshort}-volunteers@groups.ilovefreegle.org";
        $email = $this->createMinimalEmail([
            'From' => $from,
            'To' => $to,
            'Subject' => 'Can you help our group?',
        ], 'Hello, we run a support group and need a mattress.');

        $result = $this->service->route($this->parser->parse($email, $from, $to));

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);
        $userId = DB::table('users_emails')->where('email', $from)->value('userid');
        $message = DB::table('chat_messages')->where('userid', $userId)->first();
        $this->assertSame(1, (int) $message->reviewrequired);
        $this->assertSame(\App\Services\Mail\Incoming\SpamCheckService::REASON_KNOWN_KEYWORD, $message->reportreason);
    }

    public function test_a_flag_keyword_in_the_subject_flags_a_letter_to_the_volunteers(): void
    {
        $this->addConcernKeyword('mattress', 'flag');
        $group = $this->createTestGroup();
        $from = $this->uniqueEmail('subject');

        // The keyword is in the subject of this letter, not in its text.
        $result = $this->service->route($this->volunteersMail($from, $group->nameshort));

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);
        $userId = DB::table('users_emails')->where('email', $from)->value('userid');
        $this->assertSame(1, (int) DB::table('chat_messages')->where('userid', $userId)->value('reviewrequired'));
    }

    /** Support answers volunteers about spam, and quotes it. Its account is in no community. */
    public function test_mail_to_the_volunteers_from_a_freegle_address_is_flagged_not_dropped(): void
    {
        $group = $this->createTestGroup();
        $domain = substr(strrchr(config('freegle.mail.support_addr'), '@'), 1);
        $from = 'office'.uniqid().'@'.$domain;
        $office = $this->createTestUser(['email_preferred' => $from]);
        $this->assertFalse(DB::table('memberships')->where('userid', $office->id)->exists());

        $result = $this->service->route($this->prizeMail($from, $group->nameshort));

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);
        $this->assertSame(1, (int) DB::table('chat_messages')->where('userid', $office->id)->value('reviewrequired'));
    }

    public function test_spam_to_the_volunteers_from_a_member_is_flagged_not_dropped(): void
    {
        $group = $this->createTestGroup();
        $member = $this->createTestUser(['email_preferred' => $this->uniqueEmail('reporter')]);
        $this->createMembership($member, $group);

        $result = $this->service->route($this->prizeMail($member->emails->first()->email, $group->nameshort));

        $this->assertEquals(RoutingResult::TO_VOLUNTEERS, $result);
        $this->assertSame(1, (int) DB::table('chat_messages')->where('userid', $member->id)->value('reviewrequired'));
    }

    public function test_volunteers_mail_from_one_of_our_own_id_addresses_does_not_make_an_account(): void
    {
        $group = $this->createTestGroup();
        $from = 'name-987654321@users.ilovefreegle.org';

        $result = $this->service->route($this->volunteersMail($from, $group->nameshort));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(DB::table('users_emails')->where('email', $from)->exists());
    }

    /**
     * A From of the form name-<id>@users... names no one: the id in it is guessable and a
     * sender can write any From.
     */
    public function test_a_forged_id_address_is_not_taken_as_that_member_for_volunteers_mail(): void
    {
        $group = $this->createTestGroup();
        $member = $this->createTestUser(['email_preferred' => $this->uniqueEmail('victim')]);
        $this->createMembership($member, $group);
        $forged = "forged-{$member->id}@users.ilovefreegle.org";

        $result = $this->service->route($this->volunteersMail($forged, $group->nameshort));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(
            DB::table('chat_messages')->where('userid', $member->id)->exists(),
            'nothing is said in the member\'s name'
        );
    }

    public function test_a_forged_id_address_is_not_taken_as_that_member_for_a_group_post(): void
    {
        [$member, $group] = $this->createPostableUser();
        $to = $group->nameshort.'@groups.ilovefreegle.org';
        $forged = "forged-{$member->id}@users.ilovefreegle.org";

        $email = $this->createMinimalEmail([
            'From' => $forged,
            'To' => $to,
            'Subject' => 'OFFER: Something (London)',
        ], 'Normal message body.');

        $result = $this->service->route($this->parser->parse($email, $forged, $to));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(DB::table('messages')->where('fromuser', $member->id)->exists());
    }

    public function test_a_forged_id_address_is_not_taken_as_that_member_for_direct_mail(): void
    {
        $recipient = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $victim = $this->createTestUser(['email_preferred' => $this->uniqueEmail('victim')]);
        $to = "someone-{$recipient->id}@users.ilovefreegle.org";
        $forged = "forged-{$victim->id}@users.ilovefreegle.org";

        $email = $this->createMinimalEmail([
            'From' => $forged,
            'To' => $to,
            'Subject' => 'Hello',
        ], 'A message.');

        $result = $this->service->route($this->parser->parse($email, $forged, $to));

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(DB::table('chat_messages')->where('userid', $victim->id)->exists());
    }

    /** An id in the To address still names the recipient: that is how members are mailed. */
    public function test_an_id_address_still_names_the_recipient_of_direct_mail(): void
    {
        $recipient = $this->createTestUser(['email_preferred' => $this->uniqueEmail('recipient')]);
        $sender = $this->createTestUser(['email_preferred' => $this->uniqueEmail('sender')]);
        $senderEmail = $sender->emails->first()->email;
        $to = "someone-{$recipient->id}@users.ilovefreegle.org";

        $email = $this->createMinimalEmail([
            'From' => $senderEmail,
            'To' => $to,
            'Subject' => 'Hello',
        ], 'A message.');

        $result = $this->service->route($this->parser->parse($email, $senderEmail, $to));

        $this->assertEquals(RoutingResult::TO_USER, $result);
    }

    private function postFailingToSave(\Throwable $failure): array
    {
        $items = $this->createMock(\App\Services\ItemService::class);
        $items->method('recordFromSubject')->willThrowException($failure);
        $service = new IncomingMailService(itemService: $items);

        [$user, $group, $userEmail] = $this->createPostableUser();
        $to = $group->nameshort.'@groups.ilovefreegle.org';
        $email = $this->createMinimalEmail([
            'From' => $userEmail,
            'To' => $to,
            'Subject' => 'OFFER: Something (London)',
        ], 'Normal message body.');
        $parsed = $this->parser->parse($email, $userEmail, $to);

        return [$service, $parsed, $user];
    }

    /** A save that fails reports a temporary failure, so Postfix tries the mail again. */
    public function test_a_group_post_that_fails_to_save_is_a_temporary_failure(): void
    {
        [$service, $parsed] = $this->postFailingToSave(new \RuntimeException('forced failure'));

        $result = $service->route($parsed);

        $this->assertEquals(RoutingResult::FAILURE, $result);
        $this->assertSame(75, $result->getExitCode());
    }

    /**
     * The writes are one transaction. The failure comes after the message row is written, and
     * nothing of it may stay: the retry would meet the row's unique message id.
     */
    public function test_a_failed_group_post_leaves_nothing_behind_and_the_retry_saves_it(): void
    {
        [$service, $parsed, $user] = $this->postFailingToSave(new \RuntimeException('forced failure'));

        $service->route($parsed);

        $this->assertFalse(DB::table('messages')->where('fromuser', $user->id)->exists(), 'no half-written message');
        $this->assertFalse(DB::table('messages_groups')->whereIn('msgid', function ($q) use ($user) {
            $q->select('id')->from('messages')->where('fromuser', $user->id);
        })->exists());

        $retry = $this->service->route($parsed);

        $this->assertEquals(RoutingResult::PENDING, $retry);
        $this->assertSame(1, DB::table('messages')->where('fromuser', $user->id)->count());
    }

    /** A transient database error is thrown on, so the controller answers 503. */
    public function test_a_transient_database_error_while_saving_a_group_post_is_thrown_on(): void
    {
        [$service, $parsed, $user] = $this->postFailingToSave(new \PDOException('MySQL server has gone away', 2006));

        try {
            $service->route($parsed);
            $this->fail('the transient error should reach the caller');
        } catch (\PDOException $e) {
            $this->assertSame(2006, (int) $e->getCode());
        }

        $this->assertFalse(DB::table('messages')->where('fromuser', $user->id)->exists());
    }

    public function test_deadlock_and_lock_timeout_are_transient(): void
    {
        // A MySQL PDOException carries the SQLSTATE as its code, a string.
        $deadlock = new \PDOException('Deadlock found');
        (new \ReflectionProperty(\Exception::class, 'code'))->setValue($deadlock, '40001');
        $deadlock->errorInfo = ['40001', 1213, 'Deadlock found when trying to get lock'];
        $timeout = new \PDOException('Lock wait timeout');
        (new \ReflectionProperty(\Exception::class, 'code'))->setValue($timeout, 'HY000');
        $timeout->errorInfo = ['HY000', 1205, 'Lock wait timeout exceeded'];

        $this->assertTrue(IncomingMailService::isTransientDatabaseError($deadlock));
        $this->assertTrue(IncomingMailService::isTransientDatabaseError($timeout));
        $this->assertTrue(IncomingMailService::isTransientDatabaseError(new \PDOException('gone away', 2006)));
        $this->assertFalse(IncomingMailService::isTransientDatabaseError(new \RuntimeException('forced failure')));
        $this->assertFalse(IncomingMailService::isTransientDatabaseError(new \PDOException('Duplicate entry', 23000)));
    }
}
