<?php

namespace Tests\Feature\Stories;

use App\Mail\Stories\StoriesNewsletterMail;
use App\Models\Group;
use App\Models\User;
use App\Services\Mail\MailSuppressionService;
use App\Services\StoriesNewsletterService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Tests\TestCase;

class StoriesNewsletterCommandTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        Mail::fake();

        // Other tests' users/groups can slip through DatabaseTransactions isolation.
        // Delete inside the current transaction so leaked rows are hidden without
        // affecting other test classes (the DELETE is rolled back with this test's transaction).
        \Tests\Support\ForeignKeyChecks::disable();
        foreach (['newsletters', 'users_stories_likes', 'users_stories_images', 'users_stories', 'memberships', 'users_emails', 'users', 'groups'] as $table) {
            DB::table($table)->delete();
        }
        \Tests\Support\ForeignKeyChecks::enable();
    }

    // ── Helpers ──────────────────────────────────────────────────────────────

    private function createStory(array $attributes = []): int
    {
        return DB::table('users_stories')->insertGetId(array_merge([
            'headline'             => 'A great story',
            'story'                => 'Something wonderful happened.',
            'public'               => 1,
            'reviewed'             => 1,
            'newsletterreviewed'   => 1,
            'newsletter'           => 1,
            'mailedtomembers'      => 0,
            'mailedtocentral'      => 0,
        ], $attributes));
    }

    private function createEligibleUser(): User
    {
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser(['newslettersallowed' => 1, 'bouncing' => 0]);
        $this->createMembership($user, $group);
        return $user->fresh();
    }

    private function minStories(): void
    {
        $this->createStory(['headline' => 'Story A']);
        $this->createStory(['headline' => 'Story B']);
        $this->createStory(['headline' => 'Story C']);
    }

    // ── Feature flag ──────────────────────────────────────────────────────────

    /**
     * The type gate that silently dropped this newsletter for three months in
     * 2026, when batch-prod's FREEGLE_MAIL_ENABLED_TYPES was missing it and the
     * cron reported "Processed: 0" every month.
     */
    public function test_sends_nothing_when_the_type_is_not_enabled(): void
    {
        config(['freegle.mail.enabled_types' => 'Welcome,ChatNotification']);
        $this->minStories();
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend();

        $this->assertSame(0, $result['sent']);
        $this->assertSame(0, $result['stories']);
        Mail::assertNothingSent();

        // And nothing was consumed, so the next enabled run still has them.
        $this->assertSame(3, DB::table('users_stories')->where('mailedtomembers', 0)->count());
    }

    // ── Threshold tests ───────────────────────────────────────────────────────

    public function test_returns_zero_when_no_stories(): void
    {
        $this->createEligibleUser();
        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_does_not_send_below_minimum_threshold(): void
    {
        $this->createStory();
        $this->createStory(['headline' => 'Second']);
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    // ── Sending tests ─────────────────────────────────────────────────────────

    public function test_sends_with_minimum_three_stories(): void
    {
        $this->minStories();
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(1, $result['sent']);
        Mail::assertSent(StoriesNewsletterMail::class, 1);
    }

    public function test_sends_one_email_per_eligible_user(): void
    {
        $this->minStories();
        $this->createEligibleUser();
        $this->createEligibleUser();
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(3, $result['sent']);
        Mail::assertSent(StoriesNewsletterMail::class, 3);
    }

    public function test_email_sent_to_correct_address(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser([
            'newslettersallowed' => 1,
            'bouncing'           => 0,
            'email_preferred'    => 'recipient@example.com',
        ]);
        $this->createMembership($user, $group);

        (new StoriesNewsletterService())->generateAndSend();

        Mail::assertSent(StoriesNewsletterMail::class, fn ($m) =>
            $m->recipientEmail === 'recipient@example.com'
        );
    }

    public function test_email_contains_story_data(): void
    {
        $this->createStory(['headline' => 'First tale', 'story' => 'It was great.']);
        $this->createStory(['headline' => 'Second tale', 'story' => 'Even better.']);
        $this->createStory(['headline' => 'Third tale', 'story' => 'The best yet.']);
        $this->createEligibleUser();

        (new StoriesNewsletterService())->generateAndSend();

        Mail::assertSent(StoriesNewsletterMail::class, function (StoriesNewsletterMail $mail) {
            $headlines = array_column($mail->stories, 'headline');
            return in_array('First tale', $headlines)
                && in_array('Second tale', $headlines)
                && in_array('Third tale', $headlines);
        });
    }

    // ── Database side-effects ─────────────────────────────────────────────────

    public function test_marks_stories_as_mailed_to_members(): void
    {
        $storyId = $this->createStory();
        $this->createStory(['headline' => 'B']);
        $this->createStory(['headline' => 'C']);
        $this->createEligibleUser();

        (new StoriesNewsletterService())->generateAndSend();

        $this->assertSame(1, (int) DB::table('users_stories')->where('id', $storyId)->value('mailedtomembers'));
    }

    public function test_creates_newsletter_record_with_stories_type(): void
    {
        $this->minStories();
        $this->createEligibleUser();

        (new StoriesNewsletterService())->generateAndSend();

        $newsletter = DB::table('newsletters')->where('type', 'Stories')->first();
        $this->assertNotNull($newsletter);
        $this->assertSame('Lovely stories from other freeglers!', $newsletter->subject);
    }

    public function test_skips_stories_already_mailed_to_members(): void
    {
        $this->createStory(['mailedtomembers' => 1]);
        $this->createStory(['headline' => 'B', 'mailedtomembers' => 1]);
        $this->createStory(['headline' => 'C', 'mailedtomembers' => 1]);
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_skips_stories_hidden_after_newsletter_approval(): void
    {
        $this->minStories();
        $hiddenId = $this->createStory(['headline' => 'Hidden later', 'public' => 0]);
        $this->createEligibleUser();

        (new StoriesNewsletterService())->generateAndSend();

        $this->assertSame(0, (int) DB::table('users_stories')->where('id', $hiddenId)->value('mailedtomembers'));
        Mail::assertSent(StoriesNewsletterMail::class, function (StoriesNewsletterMail $mail) {
            return !in_array('Hidden later', array_column($mail->stories, 'headline'));
        });
    }

    public function test_skips_unreviewed_stories(): void
    {
        $this->createStory(['reviewed' => 0]);
        $this->createStory(['headline' => 'B', 'reviewed' => 0]);
        $this->createStory(['headline' => 'C', 'reviewed' => 0]);
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_skips_stories_older_than_last_newsletter(): void
    {
        // Create old newsletter record dated now
        DB::table('newsletters')->insert([
            'subject'  => 'Old newsletter',
            'textbody' => 'old',
            'type'     => 'Stories',
            'created'  => now(),
        ]);

        // Create stories with updated = 1 hour ago (before last newsletter)
        DB::table('users_stories')->insertGetId([
            'headline'           => 'Old story A',
            'story'              => 'text',
            'public'             => 1,
            'reviewed'           => 1,
            'newsletterreviewed' => 1,
            'newsletter'         => 1,
            'mailedtomembers'    => 0,
            'mailedtocentral'    => 0,
            'updated'            => now()->subHour(),
        ]);
        DB::table('users_stories')->insertGetId([
            'headline'           => 'Old story B',
            'story'              => 'text',
            'public'             => 1,
            'reviewed'           => 1,
            'newsletterreviewed' => 1,
            'newsletter'         => 1,
            'mailedtomembers'    => 0,
            'mailedtocentral'    => 0,
            'updated'            => now()->subHour(),
        ]);
        DB::table('users_stories')->insertGetId([
            'headline'           => 'Old story C',
            'story'              => 'text',
            'public'             => 1,
            'reviewed'           => 1,
            'newsletterreviewed' => 1,
            'newsletter'         => 1,
            'mailedtomembers'    => 0,
            'mailedtocentral'    => 0,
            'updated'            => now()->subHour(),
        ]);
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    // ── Recipient filtering ───────────────────────────────────────────────────

    public function test_skips_users_with_newsletters_disabled(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser(['newslettersallowed' => 0]);
        $this->createMembership($user, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_skips_users_in_non_freegle_groups(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['type' => 'Other', 'publish' => 1]);
        $user  = $this->createTestUser(['newslettersallowed' => 1]);
        $this->createMembership($user, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_skips_users_in_unpublished_groups(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 0]);
        $user  = $this->createTestUser(['newslettersallowed' => 1]);
        $this->createMembership($user, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_skips_bouncing_users(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser(['newslettersallowed' => 1, 'bouncing' => 1]);
        $this->createMembership($user, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    /**
     * V1's Newsletter::send() called sendOurMails() per user, which refuses
     * anyone not seen for six months. This port dropped that check, so on
     * 2026-09-13 the monthly newsletter targeted 2.56M members of whom 2.41M
     * had not logged in for over six months - the median recipient had been
     * gone for ten years. Mailing decade-old addresses finds spam traps.
     */
    public function test_skips_trash_nothing_members(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);

        $stamped = $this->createTestUser(['newslettersallowed' => 1, 'bouncing' => 0]);
        DB::table('users')->where('id', $stamped->id)->update(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createMembership($stamped, $group);

        $tnEmail = $this->createTestUser([
            'email_preferred' => 'tn' . uniqid() . '-g1' . User::TN_EMAIL_SUFFIX,
            'newslettersallowed' => 1, 'bouncing' => 0,
        ]);
        $this->createMembership($tnEmail, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_skips_members_not_seen_for_six_months(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser(['newslettersallowed' => 1, 'bouncing' => 0]);
        $user->lastaccess = now()->subDays(200);
        $user->save();
        $this->createMembership($user, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_sends_to_members_just_inside_the_activity_window(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser(['newslettersallowed' => 1, 'bouncing' => 0]);
        $user->lastaccess = now()->subDays(100);
        $user->save();
        $this->createMembership($user, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(1, $result['sent']);
        Mail::assertSent(StoriesNewsletterMail::class, 1);
    }

    public function test_skips_members_who_asked_for_no_email_at_all(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser([
            'newslettersallowed' => 1,
            'bouncing'           => 0,
            'settings'           => ['simplemail' => User::SIMPLE_MAIL_NONE],
        ]);
        $this->createMembership($user, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_skips_members_on_holiday(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser(['newslettersallowed' => 1, 'bouncing' => 0]);
        $user->onholidaytill = now()->addDays(7);
        $user->save();
        $this->createMembership($user, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_skips_members_whose_provider_is_refusing_our_mail(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser([
            'newslettersallowed' => 1,
            'bouncing'           => 0,
            'email_preferred'    => 'held@suppressed-example.com',
        ]);
        $this->createMembership($user, $group);

        DB::table('mail_suppressions')->insert([
            'scope'          => 'domain',
            'value'          => 'suppressed-example.com',
            'reason'         => '421 4.7.0 temporarily deferred',
            'provider'       => 'Example',
            'deferred_since' => now()->subHour(),
            'first_seen'     => now(),
            'last_seen'      => now(),
            'message_count'  => 100,
        ]);
        app(MailSuppressionService::class)->flushCache();

        $result = (new StoriesNewsletterService())->generateAndSend();

        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();

        // Counted, so ModTools can show what the member missed.
        $this->assertDatabaseHas('mail_suppressed_counts', [
            'userid'    => $user->id,
            'emailtype' => 'storiesnewsletter',
        ]);
    }

    public function test_skips_members_with_no_address_to_send_to(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser(['newslettersallowed' => 1, 'bouncing' => 0]);
        $this->createMembership($user, $group);
        DB::table('users_emails')->where('userid', $user->id)->delete();

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_addresses_a_member_with_no_name_as_a_freegle_member(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1]);
        $user  = $this->createTestUser([
            'newslettersallowed' => 1,
            'bouncing'           => 0,
            'fullname'           => null,
            'firstname'          => null,
            'lastname'           => null,
        ]);
        $this->createMembership($user, $group);

        (new StoriesNewsletterService())->generateAndSend();

        Mail::assertSent(StoriesNewsletterMail::class, fn ($m) => $m->recipientName === 'Freegle Member');
    }

    public function test_skips_groups_with_newsletter_disabled_in_settings(): void
    {
        $this->minStories();
        $group = $this->createTestGroup(['publish' => 1, 'settings' => ['newsletter' => 0]]);
        $user  = $this->createTestUser(['newslettersallowed' => 1]);
        $this->createMembership($user, $group);

        $result = (new StoriesNewsletterService())->generateAndSend();
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    // ── Photo support ─────────────────────────────────────────────────────────

    public function test_includes_photo_url_for_story_with_image(): void
    {
        $storyId  = $this->createStory();
        $imageId  = DB::table('users_stories_images')->insertGetId([
            'storyid'     => $storyId,
            'contenttype' => 'image/jpeg',
        ]);
        $this->createStory(['headline' => 'B']);
        $this->createStory(['headline' => 'C']);
        $this->createEligibleUser();

        (new StoriesNewsletterService())->generateAndSend();

        Mail::assertSent(StoriesNewsletterMail::class, function (StoriesNewsletterMail $mail) use ($imageId) {
            foreach ($mail->stories as $story) {
                if ($story['photo'] !== null && str_contains($story['photo'], "simg_{$imageId}.jpg")) {
                    return true;
                }
            }
            return false;
        });
    }

    public function test_photo_is_null_for_story_without_image(): void
    {
        $this->minStories();
        $this->createEligibleUser();

        (new StoriesNewsletterService())->generateAndSend();

        Mail::assertSent(StoriesNewsletterMail::class, function (StoriesNewsletterMail $mail) {
            return $mail->stories[0]['photo'] === null;
        });
    }

    // ── Dry run ───────────────────────────────────────────────────────────────

    public function test_dry_run_does_not_send_emails(): void
    {
        $this->minStories();
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend(dryRun: true);
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_dry_run_does_not_mark_stories_as_mailed(): void
    {
        $storyId = $this->createStory();
        $this->createStory(['headline' => 'B']);
        $this->createStory(['headline' => 'C']);
        $this->createEligibleUser();

        (new StoriesNewsletterService())->generateAndSend(dryRun: true);

        $this->assertSame(0, (int) DB::table('users_stories')->where('id', $storyId)->value('mailedtomembers'));
    }

    public function test_dry_run_does_not_create_newsletter_record(): void
    {
        $this->minStories();
        $this->createEligibleUser();

        (new StoriesNewsletterService())->generateAndSend(dryRun: true);

        $this->assertSame(0, (int) DB::table('newsletters')->where('type', 'Stories')->count());
    }

    // ── Artisan command ───────────────────────────────────────────────────────

    public function test_command_runs_cleanly_with_no_stories(): void
    {
        $this->artisan('stories:newsletter')->assertExitCode(0);
    }

    public function test_command_dry_run_flag_accepted(): void
    {
        $this->artisan('stories:newsletter', ['--dry-run' => true])->assertExitCode(0);
    }

    public function test_one_story_with_three_images_does_not_pass_the_minimum(): void
    {
        $storyId = $this->createStory();
        for ($i = 0; $i < 3; $i++) {
            DB::table('users_stories_images')->insert(['storyid' => $storyId, 'contenttype' => 'image/jpeg']);
        }
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend();

        $this->assertSame(0, $result['stories']);
        $this->assertSame(0, $result['sent']);
        Mail::assertNothingSent();
    }

    public function test_a_story_with_several_images_appears_once(): void
    {
        $storyId = $this->createStory(['headline' => 'Story with pictures']);
        for ($i = 0; $i < 2; $i++) {
            DB::table('users_stories_images')->insert(['storyid' => $storyId, 'contenttype' => 'image/jpeg']);
        }
        $this->createStory(['headline' => 'Story B']);
        $this->createStory(['headline' => 'Story C']);
        $this->createEligibleUser();

        $result = (new StoriesNewsletterService())->generateAndSend();

        $this->assertSame(3, $result['stories']);
        Mail::assertSent(StoriesNewsletterMail::class, function (StoriesNewsletterMail $mail) {
            $ids = array_column($mail->stories, 'id');
            return count($ids) === 3 && count(array_unique($ids)) === 3;
        });
    }
}
