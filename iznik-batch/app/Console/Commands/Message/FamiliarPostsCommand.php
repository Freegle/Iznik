<?php

namespace App\Console\Commands\Message;

use App\Mail\Message\FamiliarPosts;
use App\Models\Message;
use App\Models\User;
use App\Services\EmailSpoolerService;
use App\Services\FamiliarPostsService;
use App\Traits\GracefulShutdown;
use App\Traits\LogsBatchJob;
use Carbon\Carbon;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Tell a member about new posts from people they have recently chatted with, without it going badly,
 * because knowing the poster makes them more likely to reply (the experiment familiar-poster showed it).
 *
 * Hourly, unless familiar_posts.enabled is off. It reads the new posts since the last run (config row
 * familiar_posts_cursor, at most window_hours back) and, for each member who knows a poster
 * (FamiliarPostsService), sends one email naming those posts, at most max_posts_per_email of them. Each post
 * a member is told about is a row in messages_familiar_notified, written before the send, so nobody hears
 * about the same post twice.
 *
 * Not too many: a member is reached at most once in min_gap_hours and on at most max_days_per_week of
 * the last seven days, counted from messages_familiar_notified. A member who is deleted, inactive,
 * bouncing, on holiday or has our mail off is not reached at all.
 *
 * docs/developers/reference/familiar-posts-email.md.
 */
#[AsCommand(name: 'messages:familiar-posts')]
class FamiliarPostsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Familiar Posts Mail';

    const CRON_TAB_CATEGORY = 'Email — Engagement';

    use GracefulShutdown, LogsBatchJob;

    public const LEDGER = 'messages_familiar_notified';

    /** Ledger rows are needed for the seven-day limit and a run's window, so older ones are deleted. */
    public const KEEP_DAYS = 14;

    public const CURSOR_KEY = 'familiar_posts_cursor';

    protected $signature = 'messages:familiar-posts
                            {--dry-run : List what would be sent without sending or writing anything}';

    protected $description = 'Email members new posts from people they have chatted with';

    public function handle(EmailSpoolerService $spooler, FamiliarPostsService $service): int
    {
        $this->registerShutdownHandlers();

        if (! config('freegle.familiar_posts.enabled', true)) {
            $this->info('Familiar posts mail is switched off (FREEGLE_FAMILIAR_POSTS_ENABLED), so nothing to do.');

            return Command::SUCCESS;
        }

        $dryRun = (bool) $this->option('dry-run');
        if ($dryRun) {
            $this->warn('DRY RUN MODE - nothing sent, nothing written.');
        }

        return $this->runWithLogging(function () use ($spooler, $service, $dryRun) {
            $now = Carbon::now('UTC');
            $from = $this->from($now);
            $totals = ['posts' => 0, 'members' => 0, 'mailed' => 0, 'capped' => 0, 'no_mail' => 0];

            $byMember = [];
            $maxPosts = max(1, (int) config('freegle.familiar_posts.max_posts_per_email', 3));
            foreach ($service->newPosts($from, $now) as $post) {
                if ($this->shouldStop()) {
                    break;
                }
                $totals['posts']++;
                foreach ($service->recipientsFor($post->id, $post->fromuser, $now) as $member) {
                    if (count($byMember[$member] ?? []) < $maxPosts) {
                        $byMember[$member][$post->id] = $post->fromuser;
                    }
                }
            }

            foreach ($byMember as $member => $posts) {
                if ($this->shouldStop()) {
                    break;
                }
                $this->reach((int) $member, $posts, $now, $spooler, $dryRun, $totals);
            }

            if (! $dryRun && ! $this->shouldStop()) {
                DB::table('config')->updateOrInsert(['key' => self::CURSOR_KEY], ['value' => $now->format('Y-m-d H:i:s')]);
                DB::table(self::LEDGER)->where('mailed_at', '<', $now->copy()->subDays(self::KEEP_DAYS)->format('Y-m-d H:i:s'))->delete();
            }

            $prefix = $dryRun ? 'Would ' : '';
            $this->table(['Operation', 'Count'], [
                ['New posts read', number_format($totals['posts'])],
                ['Members who know a poster', number_format($totals['members'])],
                [$prefix.'Email', number_format($totals['mailed'])],
                ['Skipped, reached too recently', number_format($totals['capped'])],
                ['Skipped, no mail wanted', number_format($totals['no_mail'])],
            ]);
            Log::info('Familiar posts completed', $totals + ['dry_run' => $dryRun]);

            return Command::SUCCESS;
        });
    }

    /** Where this run starts: the last run's end, but never more than window_hours ago. */
    private function from(Carbon $now): Carbon
    {
        $floor = $now->copy()->subHours(max(1, (int) config('freegle.familiar_posts.window_hours', 6)));
        $cursor = DB::table('config')->where('key', self::CURSOR_KEY)->value('value');
        if (! $cursor) {
            return $now->copy()->subHour();
        }

        $at = Carbon::parse($cursor, 'UTC');

        return $at->greaterThan($floor) ? $at : $floor;
    }

    /**
     * One member: check the limits and their mail settings, record the posts in the ledger and mail them.
     *
     * @param  array<int, int>  $posts  post id => poster id
     * @param  array<string, int>  $totals
     */
    private function reach(int $member, array $posts, Carbon $now, EmailSpoolerService $spooler, bool $dryRun, array &$totals): void
    {
        $totals['members']++;

        if ($this->tooSoon($member, $now)) {
            $totals['capped']++;

            return;
        }

        $user = User::find($member);
        $email = ($user && $user->sendOurMails()) ? $user->email_preferred : null;
        if (! $email) {
            $totals['no_mail']++;

            return;
        }

        if ($dryRun) {
            $already = DB::table(self::LEDGER)->where('userid', $member)->whereIn('msgid', array_keys($posts))->pluck('msgid')->map(fn ($id) => (int) $id)->all();
            $new = array_diff(array_map('intval', array_keys($posts)), $already);
            if ($new) {
                $totals['mailed']++;
                $this->line("Would mail member $member about ".implode(', ', $new));
            }

            return;
        }

        // Written before the send, like the matched-posts ledger: a post already recorded for this member is
        // left out, so a rerun never mails it twice.
        $written = [];
        $at = $now->format('Y-m-d H:i:s');
        foreach (array_keys($posts) as $msgid) {
            if (DB::table(self::LEDGER)->insertOrIgnore(['msgid' => (int) $msgid, 'userid' => $member, 'mailed_at' => $at])) {
                $written[] = (int) $msgid;
            }
        }
        if (! $written) {
            return;
        }

        $messages = Message::query()->whereIn('id', $written)->with(['attachments', 'fromUser'])->get()->all();
        try {
            $spooler->spool(new FamiliarPosts($user, $email, $messages));
            $totals['mailed']++;
        } catch (\Throwable $e) {
            DB::table(self::LEDGER)->where('userid', $member)->whereIn('msgid', $written)->delete();
            throw $e;
        }
    }

    /** Reached in the last min_gap_hours, or on max_days_per_week of the last seven days. */
    private function tooSoon(int $member, Carbon $now): bool
    {
        $gap = max(1, (int) config('freegle.familiar_posts.min_gap_hours', 24));
        $perWeek = max(1, (int) config('freegle.familiar_posts.max_days_per_week', 2));

        $rows = fn () => DB::table(self::LEDGER)->where('userid', $member);

        if ($rows()->where('mailed_at', '>=', $now->copy()->subHours($gap)->format('Y-m-d H:i:s'))->exists()) {
            return true;
        }

        $days = $rows()->where('mailed_at', '>=', $now->copy()->subDays(7)->format('Y-m-d H:i:s'))
            ->pluck('mailed_at')
            ->map(fn ($at) => substr((string) $at, 0, 10))
            ->unique()
            ->count();

        return $days >= $perWeek;
    }
}
