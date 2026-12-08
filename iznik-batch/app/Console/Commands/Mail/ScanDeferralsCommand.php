<?php

namespace App\Console\Commands\Mail;

use App\Services\Mail\Deferrals\DeferralCatchUpService;
use App\Services\Mail\Deferrals\DeferralProbe;
use App\Services\Mail\Deferrals\DeferralScanService;
use App\Services\Mail\Deferrals\RelayQueueRecorder;
use App\Services\Mail\Deferrals\RelayQueueSnapshot;
use App\Services\Mail\MailSuppressionService;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Find out whether a provider has stopped accepting our mail, and stop
 * generating into the hole if so.
 *
 * The gap this fills: our relay 250-accepts every message and only discovers
 * afterwards that the receiving provider will not take it. Nothing in the
 * sending path can see that. On 2026-08-15 Yahoo began deferring everything
 * from the relay's IP; three days later nobody had noticed, 85,537 messages
 * were queued and growing by about 1,300 an hour, and roughly 9,400 people
 * had received none of it.
 *
 * So this command goes and looks - reading the relay's own queue over ssh -
 * and then does the two things that were missing: it says so loudly, and it
 * stops the sending jobs generating mail that cannot be delivered.
 */
#[AsCommand(name: 'mail:deferrals:scan')]
class ScanDeferralsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Mail Deferrals';

    const CRON_TAB_CATEGORY = 'Email — Bounces';

    protected $signature = 'mail:deferrals:scan
        {--dry-run : Report what would change without writing anything}
        {--purge : Delete the queued backlog for suppressed relays (dry-run unless --force)}
        {--force : Actually delete when used with --purge}
        {--no-catchup : Skip the post-release catch-up pass}';

    protected $description = 'Read the outbound relay queue, suppress mail to providers deferring us, and release when they recover';

    /** Set when a requested purge could not be carried out. */
    private bool $purgeFailed = false;

    public function handle(
        DeferralProbe $probe,
        DeferralScanService $scan,
        DeferralCatchUpService $catchUp,
        RelayQueueRecorder $queue,
    ): int {
        $cfg = (array) config('freegle.mail.deferrals', []);

        if (! ($cfg['enabled'] ?? false)) {
            $this->info('Deferral scanning is disabled (FREEGLE_MAIL_DEFERRALS_ENABLED).');

            return self::SUCCESS;
        }

        $target = trim((string) ($cfg['host'] ?? ''));
        if ($target === '') {
            // Empty in dev and CI by design - the estate's topology lives only
            // in the environment - so this is information, not an error.
            $this->info('No relay host configured (FREEGLE_MAIL_DEFERRALS_HOST); nothing to scan.');

            return self::SUCCESS;
        }

        $dryRun = (bool) $this->option('dry-run');

        $snapshot = $probe->probe($target, (int) ($cfg['max_queue_bytes'] ?? 64 * 1024 * 1024));

        if ($snapshot === null) {
            // Being unable to see the relay is itself worth knowing: this
            // command running green while blind is how the original incident
            // stayed invisible for three days.
            $this->error('Could not read the relay queue.');
            $this->alertSentry('Mail deferral scan could not read the relay queue', [
                'target' => $target,
            ]);

            // A broken probe is exactly when a suppression is most likely to
            // get stuck on for ever, so the staleness fail-open still has to
            // run. Deliberately only the staleness rule: an empty snapshot is
            // not evidence that anything has recovered, so it must not count
            // as a clear scan.
            foreach ($scan->releaseStale($dryRun) as $r) {
                $this->warn(sprintf(
                    '%s RELEASED %s %s as stale - the probe has not confirmed it for too long',
                    $dryRun ? '[dry-run]' : '',
                    $r['scope'],
                    $r['value']
                ));
                // Only a whole provider is worth a Sentry event. Single addresses are released
                // here in dozens when the probe is down, and the unreadable relay was reported above.
                if ($r['scope'] === MailSuppressionService::SCOPE_MXGROUP) {
                    $this->alertSentry(
                        sprintf('Mail suppression released as stale while the relay was unreachable: %s %s', $r['scope'], $r['value']),
                        ['scope' => $r['scope'], 'value' => $r['value']]
                    );
                }
            }

            return self::FAILURE;
        }

        $this->reportSnapshot($snapshot);

        // Record the queue itself before deciding anything about it. A
        // provider refusing us is one reason mail is late; our own pacing is
        // the other, and it produces no error for anything else to notice.
        $recorded = $queue->record($snapshot, $dryRun);
        $this->line(sprintf(
            'Queue recorded: %d domains, %s waiting on us, %s refused by a provider.',
            $recorded['rows'],
            number_format($recorded['waiting']),
            number_format($recorded['deferred'])
        ));

        // Ask each suppressed provider directly whether it is taking our mail
        // again, rather than waiting to infer it from traffic we have
        // deliberately stopped generating.
        $accepting = $this->askProviders($probe, $target);

        foreach ($accepting as $group => $verdict) {
            $this->line(sprintf(
                '  %s: %s',
                $group,
                $verdict === true ? 'accepting again' : ($verdict === false ? 'still refusing us' : 'could not tell')
            ));
        }

        $result = $scan->apply($snapshot, $dryRun, $accepting);

        foreach ($result['suppressed'] as $s) {
            $line = sprintf(
                '%s SUPPRESSED %s %s (%d deferred, %d delivered/hr%s)',
                $dryRun ? '[dry-run]' : '',
                $s['scope'],
                $s['value'],
                $s['deferred'],
                $s['delivered'] ?? 0,
                ! empty($s['blind']) ? ', no delivery data' : ''
            );
            $this->warn(trim($line));

            if (($s['scope'] ?? '') === 'mxgroup') {
                // The whole reason this went unnoticed for three days is that
                // nothing shouted. Shout.
                $this->alertSentry(
                    sprintf(
                        'Mail suppressed: %s is not accepting our mail (%d messages deferred since %s)',
                        $s['provider'] ?? $s['value'],
                        $s['deferred'],
                        $s['deferred_since'] ?? 'unknown'
                    ),
                    [
                        'mxgroup' => $s['value'],
                        'provider' => $s['provider'],
                        'deferred' => $s['deferred'],
                        'delivered_last_hour' => $s['delivered'] ?? 0,
                        'domains' => $s['domains'] ?? [],
                        'reason' => $s['reason'] ?? '',
                    ]
                );
            }
        }

        foreach ($result['released'] as $r) {
            $this->info(sprintf(
                '%s RELEASED %s %s%s',
                $dryRun ? '[dry-run]' : '',
                $r['scope'],
                $r['value'],
                $r['stale'] ? ' (stale - probe had not confirmed it, failing open)' : ''
            ));

            // A provider released without confirmation is a person's business. A single address
            // leaving the queue is routine, and is not reported.
            if ($r['stale'] && $r['scope'] === MailSuppressionService::SCOPE_MXGROUP) {
                $this->alertSentry(
                    sprintf('Mail suppression released as stale: %s %s', $r['scope'], $r['value']),
                    ['scope' => $r['scope'], 'value' => $r['value']]
                );
            }
        }

        if ($this->option('purge')) {
            // --dry-run outranks --force. Someone reaching for --dry-run is
            // asking what would happen, and answering that by deleting mail
            // off a production relay would be the worst possible reply.
            if ($dryRun) {
                $this->warn('[dry-run] --purge ignored: --dry-run means change nothing.');
            } else {
                $this->purge($probe, $snapshot, $target);
            }
        }

        if (! $this->option('no-catchup')) {
            $catch = $catchUp->run($dryRun);
            $this->info(sprintf(
                'Catch-up: %d sent, %d dropped by policy, %d still waiting.',
                $catch['sent'],
                $catch['dropped'],
                $catch['skipped']
            ));
        }

        // A purge that was asked for and could not happen must fail the run.
        // Reporting success would leave an undeliverable queue to expire into a
        // bounce per message, which is the cascade --purge exists to prevent.
        return $this->purgeFailed ? self::FAILURE : self::SUCCESS;
    }

    private function reportSnapshot(RelayQueueSnapshot $snapshot): void
    {
        $total = array_sum(array_column($snapshot->groups, 'count'));
        $this->line(sprintf(
            'Relay queue: %d deferred recipients across %d relay families, %d distinct addresses.',
            $total,
            count($snapshot->groups),
            count($snapshot->addresses)
        ));

        if ($snapshot->unattributed > 0) {
            $this->line(sprintf('%d deferrals blamed no provider (local failures).', $snapshot->unattributed));
        }

        if (! $snapshot->hasDeliveryData()) {
            // Say it out loud rather than let a suppression decision quietly
            // rest on half the evidence.
            $this->warn('No delivery data from the relay: suppression will run on queue depth alone.');
        }

        if ($snapshot->truncated) {
            $this->warn('Relay queue listing was truncated at the byte cap; counts are a lower bound.');
        }

        foreach ($snapshot->groups as $group => $stats) {
            $this->line(sprintf(
                '  %-40s %6d deferred  %5d delivered/hr',
                $group,
                $stats['count'],
                $snapshot->deliveriesFor($group)
            ));
        }
    }

    /**
     * Delete the queued backlog for relays we have suppressed.
     *
     * Silent and irreversible, so it is dry-run unless --force, and it only
     * ever names ids we just read from the queue for a relay that is actually
     * suppressed right now.
     */
    private function purge(DeferralProbe $probe, RelayQueueSnapshot $snapshot, string $target): void
    {
        $suppressed = DB::table('mail_suppressions')
            ->where('scope', MailSuppressionService::SCOPE_MXGROUP)
            ->whereNull('released_at')
            ->pluck('value')
            ->all();

        if ($suppressed === []) {
            $this->info('Purge: nothing is suppressed, so nothing to purge.');

            return;
        }

        // Per instance: a queue id is only unique within one postfix instance,
        // and the relay runs more than one.
        $byInstance = [];
        foreach ($suppressed as $group) {
            foreach ($snapshot->queueIdsFor($group) as $instance => $groupIds) {
                foreach ($groupIds as $id) {
                    $byInstance[$instance][$id] = true;
                }
            }
        }
        $byInstance = array_map(static fn ($set) => array_keys($set), $byInstance);
        $ids = array_merge(...(array_values($byInstance) ?: [[]]));

        if ($ids === []) {
            $this->info('Purge: no queued messages found for the suppressed relays.');

            return;
        }

        if (! $this->option('force')) {
            $this->warn(sprintf(
                'Purge: %d queued message(s) for %s would be deleted. Re-run with --force to do it.',
                count($ids),
                implode(', ', $suppressed)
            ));
            $this->line('First 10 ids: '.implode(' ', array_slice($ids, 0, 10)));

            return;
        }

        // Ask before deleting. Without a sudoers grant postsuper refuses every
        // chunk, and the only symptom is a queue that never shrinks - so say
        // which host lacks which right, rather than leaving a bare "fatal" to
        // be decoded later.
        $can = $probe->canPurge($target);

        if ($can === false) {
            $this->purgeFailed = true;
            $this->error(sprintf(
                'Purge: %s cannot run postsuper, so %d message(s) CANNOT be deleted. '
                .'Grant the relay user sudo for /usr/sbin/postsuper.',
                $target,
                count($ids)
            ));
            $this->alertSentry('Mail deferral purge is not permitted on the relay', [
                'target' => $target,
                'queued' => count($ids),
                'fix' => 'grant the relay user NOPASSWD sudo for /usr/sbin/postsuper',
            ]);

            return;
        }

        try {
            $deleted = $probe->purge($target, $byInstance);
        } catch (\Throwable $e) {
            // purge() raises rather than counting ids it merely sent. Anything
            // reaching here means the relay did not confirm the deletions.
            $this->purgeFailed = true;
            $this->error('Purge: '.$e->getMessage());
            $this->alertSentry('Mail deferral purge failed on the relay', [
                'target' => $target,
                'queued' => count($ids),
                'error' => $e->getMessage(),
            ]);

            return;
        }

        $this->info(sprintf('Purge: the relay confirmed %d message(s) deleted.', $deleted));

        if ($deleted < count($ids)) {
            // Ids go stale between listing and deletion, so a shortfall is
            // normal - but a large one means something else is wrong.
            $this->warn(sprintf('Purge: %d of %d ids were no longer in the queue.', count($ids) - $deleted, count($ids)));
        }
    }

    /**
     * @param  array<string, mixed>  $context
     */
    private function alertSentry(string $message, array $context = []): void
    {
        Log::warning($message, $context);

        // Guarded because Sentry's helpers are not loaded in every
        // environment (e.g. tests).
        if (function_exists('\Sentry\captureMessage')) {
            \Sentry\withScope(function ($scope) use ($message, $context) {
                foreach ($context as $key => $value) {
                    $scope->setExtra($key, $value);
                }
                \Sentry\captureMessage($message);
            });
        }
    }

    /**
     * Ask every currently suppressed relay family whether it is accepting again.
     *
     * Read-only and safe in a dry run: EHLO + MAIL FROM + QUIT is an aborted
     * transaction that delivers nothing.
     *
     * Probed per DOMAIN rather than per relay family, because a family is a
     * pattern like am0.yahoodns.net which has no MX of its own - we need one of
     * the recipient domains sitting behind it.
     *
     * @return array<string, bool|null> family => accepting
     */
    private function askProviders(DeferralProbe $probe, string $target): array
    {
        $sender = (string) config('freegle.mail.noreply_addr');

        if ($sender === '') {
            return [];
        }

        $groups = DB::table('mail_suppressions')
            ->where('scope', MailSuppressionService::SCOPE_MXGROUP)
            ->whereNull('released_at')
            ->get(['id', 'value']);

        $accepting = [];

        foreach ($groups as $group) {
            $domain = DB::table('mail_suppressions')
                ->where('scope', MailSuppressionService::SCOPE_DOMAIN)
                ->where('parentid', $group->id)
                ->whereNull('released_at')
                ->orderBy('message_count', 'desc')
                ->value('value');

            if ($domain === null) {
                // No child domain recorded yet: nothing to resolve an MX from,
                // so leave it to the organic evidence rather than guess.
                continue;
            }

            $accepting[$group->value] = $probe->providerAccepting($target, (string) $domain, $sender);
        }

        return $accepting;
    }

}
