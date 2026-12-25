<?php

namespace Tests\Unit\Services\Ripple;

use App\Models\Membership;
use App\Services\Ripple\RippleMembershipBackfillService;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class RippleMembershipBackfillServiceTest extends TestCase
{
    private function service(): RippleMembershipBackfillService
    {
        return new RippleMembershipBackfillService();
    }

    /** Set up a member auto-joined BEFORE the mitigations: Rippled provenance log, rippled=0, immediate. */
    private function seedPreMitigationRippledMember(): array
    {
        $user = $this->createTestUser();
        $this->createTestUserEmail($user);
        $group = $this->createTestGroup();

        DB::table('memberships')->insert([
            'userid' => $user->id, 'groupid' => $group->id, 'role' => Membership::ROLE_MEMBER,
            'collection' => 'Approved', 'emailfrequency' => -1, 'rippled' => 0, 'added' => now(),
        ]);
        DB::table('logs')->insert([
            'timestamp' => now()->subDay(), 'type' => 'Group', 'subtype' => 'Joined',
            'user' => $user->id, 'groupid' => $group->id, 'text' => 'Rippled',
        ]);

        return [$user->id, $group->id];
    }

    public function test_dry_run_changes_nothing(): void
    {
        [$userId, $groupId] = $this->seedPreMitigationRippledMember();

        $stats = $this->service()->backfill(null, 0, send: false);

        $this->assertSame(1, $stats['users']);
        $this->assertSame(1, $stats['flagged']);
        $this->assertSame(1, $stats['downgraded']);
        $this->assertSame(1, $stats['intros']);

        // Nothing actually changed.
        $m = DB::table('memberships')->where('userid', $userId)->where('groupid', $groupId)->first();
        $this->assertSame(0, (int) $m->rippled, 'dry run does not flag');
        $this->assertSame(0, (int) $m->implicit, 'dry run does not flag implicit');
        $this->assertSame(-1, (int) $m->emailfrequency, 'dry run does not downgrade');
        $this->assertFalse(
            DB::table('logs')->where('user', $userId)->where('type', 'User')
                ->where('subtype', 'Mailed')->where('text', 'RippleIntro')->exists(),
            'dry run sends no intro'
        );
    }

    /** A TrashNothing poster is told about rippling only if they chose a community they posted on. */
    public function test_the_intro_goes_to_a_tn_poster_only_when_they_chose_the_community_they_posted_on(): void
    {
        foreach ([[1, 0], [0, 1]] as [$implicit, $intros]) {
            [$userId] = $this->seedPreMitigationRippledMember();
            DB::table('users')->where('id', $userId)->update(['tnuserid' => $userId]);
            $home = $this->createTestGroup();
            $this->createTestMessage(\App\Models\User::find($userId), $home);
            DB::table('memberships')->insert([
                'userid' => $userId, 'groupid' => $home->id, 'role' => Membership::ROLE_MEMBER,
                'collection' => Membership::COLLECTION_APPROVED, 'implicit' => $implicit, 'added' => now(),
            ]);

            $stats = $this->service()->backfill($userId, 0, send: true);

            $this->assertSame(1, $stats['memberships'], 'the membership is still put right');
            $this->assertSame($intros, $stats['intros'], $implicit ? 'never chose it' : 'chose it');
        }
    }

    public function test_send_flags_downgrades_and_sends_intro_once(): void
    {
        [$userId, $groupId] = $this->seedPreMitigationRippledMember();

        $stats = $this->service()->backfill(null, 0, send: true);
        $this->assertSame(1, $stats['intros']);

        $m = DB::table('memberships')->where('userid', $userId)->where('groupid', $groupId)->first();
        $this->assertSame(1, (int) $m->rippled, 'membership flagged rippled=1');
        $this->assertSame(1, (int) $m->implicit, 'and implicit=1 with it');
        $this->assertSame(24, (int) $m->emailfrequency, 'immediate downgraded to daily');
        $this->assertSame(
            1,
            DB::table('logs')->where('user', $userId)->where('type', 'User')
                ->where('subtype', 'Mailed')->where('text', 'RippleIntro')->count(),
            'one intro marker written'
        );

        // Idempotent: a second send re-flags nothing and re-sends no intro.
        $stats2 = $this->service()->backfill(null, 0, send: true);
        $this->assertSame(0, $stats2['intros'], 'no intro re-sent on re-run');
        $this->assertSame(0, $stats2['flagged'], 'nothing left to flag');
        $this->assertSame(0, $stats2['downgraded'], 'nothing left to downgrade');
        $this->assertSame(
            1,
            DB::table('logs')->where('user', $userId)->where('type', 'User')
                ->where('subtype', 'Mailed')->where('text', 'RippleIntro')->count(),
            'still exactly one intro marker'
        );
    }

    public function test_send_bundles_each_rippled_group_welcome_into_the_intro(): void
    {
        // A rippled member whose group has a welcome message configured here.
        $user = $this->createTestUser();
        $this->createTestUserEmail($user);
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)
            ->update(['onhere' => 1, 'welcomemail' => 'Welcome to our community!']);
        DB::table('memberships')->insert([
            'userid' => $user->id, 'groupid' => $group->id, 'role' => Membership::ROLE_MEMBER,
            'collection' => 'Approved', 'emailfrequency' => -1, 'rippled' => 0, 'added' => now(),
        ]);
        DB::table('logs')->insert([
            'timestamp' => now()->subDay(), 'type' => 'Group', 'subtype' => 'Joined',
            'user' => $user->id, 'groupid' => $group->id, 'text' => 'Rippled',
        ]);

        // Capture the mailable handed to the spooler.
        $captured = null;
        $this->mock(\App\Services\EmailSpoolerService::class, function ($mock) use (&$captured) {
            $mock->shouldReceive('spool')->once()->andReturnUsing(function ($mail) use (&$captured) {
                $captured = $mail;
            });
        });

        $this->service()->backfill($user->id, 0, send: true);

        $this->assertInstanceOf(\App\Mail\Ripple\RippleIntroMail::class, $captured);
        $this->assertCount(1, $captured->welcomeGroups, 'the rippled group welcome is bundled into the intro');
        $this->assertSame('Welcome to our community!', $captured->welcomeGroups[0]['welcome']);
    }

    public function test_a_membership_made_ordinary_since_its_ripple_join_is_not_flagged_again(): void
    {
        // The member later joined, moved into the area or dealt with the community, and the
        // flag was cleared. Re-running the backfill must not make them uncontactable again.
        [$userId, $groupId] = $this->seedPreMitigationRippledMember();
        DB::table('logs')->insert([
            'timestamp' => now(), 'type' => 'Group', 'subtype' => 'Joined',
            'user' => $userId, 'groupid' => $groupId, 'byuser' => $userId,
            'text' => 'Ripple-created membership became ordinary: joined',
        ]);

        $stats = $this->service()->backfill(null, 0, send: true);

        $this->assertSame(0, $stats['flagged']);
        $this->assertSame(0, (int) DB::table('memberships')
            ->where('userid', $userId)->where('groupid', $groupId)->value('rippled'));
    }

    public function test_a_member_who_left_and_joined_by_hand_is_not_flagged(): void
    {
        // Rippled in, left, and joined again themselves: the current row is the later join.
        [$userId, $groupId] = $this->seedPreMitigationRippledMember();
        DB::table('logs')->insert([
            'timestamp' => now(), 'type' => 'Group', 'subtype' => 'Joined',
            'user' => $userId, 'groupid' => $groupId, 'byuser' => $userId, 'text' => 'Manual',
        ]);

        $stats = $this->service()->backfill($userId, 0, send: true);

        $this->assertSame(0, $stats['flagged']);
        $this->assertSame(0, (int) DB::table('memberships')
            ->where('userid', $userId)->where('groupid', $groupId)->value('rippled'));
    }

    public function test_a_flagged_membership_is_given_the_rippled_origin(): void
    {
        [$userId, $groupId] = $this->seedPreMitigationRippledMember();

        $this->service()->backfill($userId, 0, send: true);

        $this->assertSame('rippled', DB::table('memberships')
            ->where('userid', $userId)->where('groupid', $groupId)->value('added_origin'));
    }

    /**
     * A row whose origin is known and is not rippled was made some other way since the Rippled
     * log, by a path that writes no join log (a moderator command, a group move). Its origin
     * is kept, and it is not flagged.
     */
    public function test_a_membership_with_a_known_other_origin_is_left_alone(): void
    {
        foreach ([Membership::ADDED_ORIGIN_MODERATOR, Membership::ADDED_ORIGIN_MANUAL] as $origin) {
            [$userId, $groupId] = $this->seedPreMitigationRippledMember();
            DB::table('memberships')->where('userid', $userId)->where('groupid', $groupId)
                ->update(['added_origin' => $origin]);

            $stats = $this->service()->backfill($userId, 0, send: true);

            $this->assertSame(0, $stats['flagged'], $origin);
            $m = DB::table('memberships')->where('userid', $userId)->where('groupid', $groupId)->first();
            $this->assertSame($origin, $m->added_origin);
            $this->assertSame([0, 0, -1], [(int) $m->rippled, (int) $m->implicit, (int) $m->emailfrequency], $origin);
        }
    }

    public function test_an_unknown_origin_is_still_flagged(): void
    {
        [$userId, $groupId] = $this->seedPreMitigationRippledMember();
        DB::table('memberships')->where('userid', $userId)->where('groupid', $groupId)
            ->update(['added_origin' => Membership::ADDED_ORIGIN_UNKNOWN]);

        $stats = $this->service()->backfill($userId, 0, send: true);

        $this->assertSame(1, $stats['flagged']);
        $this->assertSame(Membership::ADDED_ORIGIN_RIPPLED, DB::table('memberships')
            ->where('userid', $userId)->where('groupid', $groupId)->value('added_origin'));
    }

    public function test_user_filter_restricts_scope(): void
    {
        [$userId1] = $this->seedPreMitigationRippledMember();
        [$userId2] = $this->seedPreMitigationRippledMember();

        $stats = $this->service()->backfill($userId1, 0, send: true);

        $this->assertSame(1, $stats['users'], 'only the targeted user is processed');
        $this->assertSame(0, (int) DB::table('memberships')->where('userid', $userId2)
            ->value('rippled'), 'the other user is untouched');
    }
}
