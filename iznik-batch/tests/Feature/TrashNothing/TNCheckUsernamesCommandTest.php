<?php

namespace Tests\Feature\TrashNothing;

use App\Models\User;
use App\Models\UserEmail;
use App\Services\LokiService;
use App\Services\TrashNothing\Sync\TrashNothingRateLimiter;
use App\Services\TrashNothing\Sync\UserChangesSyncer;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/** tn:check-usernames asks TN for the username of each member whose account holds two. */
class TNCheckUsernamesCommandTest extends TestCase
{
    private const TN_DOMAIN = '@user.trashnothing.com';

    /** @var array<int, string|int> TN user id => the username TN gives, or the status it answers with */
    private array $tn = [];

    /** @var list<int> the TN user ids TN was asked about, in order */
    private array $asked = [];

    /** How many pictures TN was asked for. */
    private int $picturesAsked = 0;

    /** @var list<array> changes for the user-changes feed */
    private array $changes = [];

    private int $nextTnId = 99180001;

    protected function setUp(): void
    {
        parent::setUp();

        config([
            'freegle.trashnothing.public_api_key' => 'public-key',
            'freegle.trashnothing.min_request_interval_us' => 0,
        ]);
        $this->app->instance(TrashNothingRateLimiter::class, new TrashNothingRateLimiter(0));

        // ONE fake, because fakes merge and the first registered stub wins.
        Http::fake(function (Request $request) {
            if (str_contains($request->url(), '/user-changes')) {
                return Http::response(['changes' => $this->changes], 200);
            }

            if (str_contains($request->url(), '/profile-image')) {
                $this->picturesAsked++;

                return Http::response('', 302, ['Location' => 'https://gravatar.com/avatar/same']);
            }

            preg_match('#/users/(\d+)\?#', $request->url(), $m);
            $this->asked[] = (int) $m[1];
            $answer = $this->tn[(int) $m[1]] ?? 404;

            return is_int($answer) ? Http::response('no', $answer) : Http::response(['username' => $answer], 200);
        });
    }

    /** @return array{User, string, string} the account, its preferred username and the other one it holds */
    private function renamedMember(array $attributes = []): array
    {
        $old = 'old' . uniqid();
        $new = 'new' . uniqid();
        $user = User::create(['fullname' => 'Test Member', 'added' => now()]);
        $user->tnuserid = $this->nextTnId++;
        foreach ($attributes + ['lastaccess' => now()->addYear()] as $name => $value) {
            $user->$name = $value;
        }
        $user->save();

        $this->address($user, "{$old}-g1" . self::TN_DOMAIN, 1);
        $this->address($user, "{$new}-g2" . self::TN_DOMAIN, 0);

        return [$user->fresh(), $old, $new];
    }

    private function address(User $user, string $email, int $preferred): void
    {
        $canon = User::canonMail($email);
        UserEmail::create([
            'userid' => $user->id,
            'email' => $email,
            'preferred' => $preferred,
            'canon' => $canon,
            'backwards' => strrev($canon),
        ]);
    }

    private function assertStillCalled(string $username, User $user): void
    {
        $this->assertSame("{$username}-g1" . self::TN_DOMAIN, $user->fresh()->email_preferred);
        $this->assertSame('Test Member', $user->fresh()->fullname);
    }

    /** The feed never mentioned this rename: the account holding both usernames is what gives it away. */
    public function test_a_member_still_under_their_old_username_is_put_right(): void
    {
        [$user, $old, $new] = $this->renamedMember();
        $this->tn[$user->tnuserid] = strtoupper($new);

        $this->artisan('tn:check-usernames')
            ->expectsOutputToContain('applied: 1')
            ->doesntExpectOutputToContain('Dry run')
            ->assertExitCode(0);

        $this->assertSame("{$new}-g2" . self::TN_DOMAIN, $user->fresh()->email_preferred);
        $this->assertSame(User::tnDisplayName(strtoupper($new)), $user->fresh()->fullname);
        $this->assertSame(1, UserEmail::where('email', "{$old}-g1" . self::TN_DOMAIN)->where('userid', $user->id)->count(),
            'the old address stays, as TN may still use it');
    }

    public function test_a_dry_run_says_what_it_would_do_and_writes_nothing(): void
    {
        [$user, $old, $new] = $this->renamedMember();
        $this->tn[$user->tnuserid] = $new;

        $this->artisan('tn:check-usernames', ['--dry-run' => true])
            ->expectsOutputToContain('applied: 1')
            ->expectsOutputToContain('Dry run: nothing written')
            ->assertExitCode(0);

        $this->assertStillCalled($old, $user);
        $this->assertSame(0, $this->picturesAsked, 'nobody is told, so there is nothing to find out');

        // Nor does it stand in the way of the real run.
        $this->artisan('tn:check-usernames')->expectsOutputToContain('applied: 1')->assertExitCode(0);
        $this->assertSame("{$new}-g2" . self::TN_DOMAIN, $user->fresh()->email_preferred);
        $this->assertSame(2, $this->picturesAsked);
    }

    public function test_a_member_already_under_their_username_is_left(): void
    {
        [$user, $old] = $this->renamedMember();
        $this->tn[$user->tnuserid] = $old;

        $this->artisan('tn:check-usernames')
            ->expectsOutputToContain('already-right: 1')
            ->expectsOutputToContain('applied: 0')
            ->assertExitCode(0);

        $this->assertStillCalled($old, $user);
    }

    /** A TN id is the only thing that says who someone is, so without one there is nothing to ask. */
    public function test_only_a_live_tn_account_with_an_id_and_two_usernames_is_asked_about(): void
    {
        [$asked] = $this->renamedMember();
        $this->renamedMember(['tnuserid' => null]);
        $this->renamedMember(['deleted' => now()]);

        [$oneUsername, $name, $other] = $this->renamedMember();
        UserEmail::where('userid', $oneUsername->id)->where('email', 'like', "{$other}%")->delete();
        $this->address($oneUsername, "{$name}-g3" . self::TN_DOMAIN, 0);

        [$freegle] = $this->renamedMember();
        UserEmail::where('userid', $freegle->id)->update(['preferred' => 0]);
        $this->address($freegle, uniqid('real') . '@example.com', 1);

        $this->artisan('tn:check-usernames')
            ->expectsOutputToContain('not-tn-now: 1')
            ->assertExitCode(0);

        $this->assertSame([$asked->tnuserid], array_values(array_filter($this->asked, fn ($id) => $id >= 99180001)));
    }

    public function test_the_members_seen_most_recently_come_first(): void
    {
        [$earlier] = $this->renamedMember(['lastaccess' => now()->addYear()]);
        [$latest] = $this->renamedMember(['lastaccess' => now()->addYears(2)]);

        $this->artisan('tn:check-usernames')->assertExitCode(0);

        $this->assertSame([$latest->tnuserid, $earlier->tnuserid], array_slice($this->asked, 0, 2));
    }

    public function test_a_member_tn_no_longer_has_is_left(): void
    {
        [$user, $old] = $this->renamedMember();
        $this->tn[$user->tnuserid] = 404;

        $this->artisan('tn:check-usernames')
            ->expectsOutputToContain('not-on-tn: 1')
            ->assertExitCode(0);

        $this->assertStillCalled($old, $user);
    }

    public function test_one_member_tn_cannot_answer_for_does_not_stop_the_rest(): void
    {
        [$first, $firstOld] = $this->renamedMember(['lastaccess' => now()->addYears(2)]);
        [$second, , $new] = $this->renamedMember();
        $this->tn = [$first->tnuserid => 500, $second->tnuserid => $new];

        $this->artisan('tn:check-usernames')
            ->expectsOutputToContain('applied: 1')
            ->expectsOutputToContain('unanswered: 1')
            ->assertExitCode(0);

        $this->assertStillCalled($firstOld, $first);
        $this->assertSame("{$new}-g2" . self::TN_DOMAIN, $second->fresh()->email_preferred);
    }

    /** TN is down or has asked us to wait, and the key is the one the posts sync needs. */
    public function test_it_stops_when_tn_answers_nothing(): void
    {
        for ($i = 0; $i < 7; $i++) {
            [$user] = $this->renamedMember();
            $this->tn[$user->tnuserid] = 503;
        }

        $this->artisan('tn:check-usernames')
            ->expectsOutputToContain('unanswered: 5')
            ->expectsOutputToContain('not-reached: 2')
            ->assertExitCode(1);

        $this->assertCount(5, $this->asked);
    }

    public function test_an_account_that_fails_is_counted_and_the_rest_go_on(): void
    {
        [$first, , $firstNew] = $this->renamedMember(['lastaccess' => now()->addYears(2)]);
        [$second, , $secondNew] = $this->renamedMember();
        $this->tn = [$first->tnuserid => $firstNew, $second->tnuserid => $secondNew];
        User::saving(function (User $user) use ($first) {
            if ($user->id === $first->id) {
                throw new \RuntimeException('write failed');
            }
        });

        $this->artisan('tn:check-usernames')
            ->expectsOutputToContain('applied: 1')
            ->expectsOutputToContain('failed: 1')
            ->assertExitCode(1);

        $this->assertSame("{$secondNew}-g2" . self::TN_DOMAIN, $second->fresh()->email_preferred);
    }

    /** tn:sync reads a window more than once, so a change from before the rename comes round after it. */
    public function test_an_older_change_in_the_feed_does_not_bring_the_old_username_back(): void
    {
        [$user, $old, $new] = $this->renamedMember();
        $this->tn[$user->tnuserid] = $new;
        $this->artisan('tn:check-usernames')->assertExitCode(0);

        $change = ['fd_user_id' => $user->id, 'tn_user_id' => $user->tnuserid, 'username' => $old];
        $sync = fn () => (new UserChangesSyncer(false, false, 'key', 'https://example.test/fd/api', app(LokiService::class), new TrashNothingRateLimiter(0)))
            ->sync(now()->subHour()->toIso8601ZuluString(), now()->addHour()->toIso8601ZuluString());

        $this->changes = [$change + ['date' => now()->subMinutes(5)->utc()->format('Y-m-d\TH:i:s\Z')]];
        $sync();
        $this->assertSame("{$new}-g2" . self::TN_DOMAIN, $user->fresh()->email_preferred);

        // One made since is newer than TN's answer, so it counts.
        $this->changes = [$change + ['date' => now()->addMinutes(5)->utc()->format('Y-m-d\TH:i:s\Z')]];
        $sync();
        $this->assertSame("{$old}-g1" . self::TN_DOMAIN, $user->fresh()->email_preferred);
    }
}
