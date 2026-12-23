<?php

namespace App\Services;

use App\Models\Message;
use App\Models\Microaction;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * Resolves member reports against a post. Mirrors the quorum Go already
 * enforces when a report is recorded (RecordReportVerdict in
 * iznik-server-go/microvolunteering/microvolunteering.go): two member
 * reports, or one moderator report, is quorum. Run on a schedule
 * (routes/console.php, reports:resolve, every minute) rather than inline
 * with the report, so a burst of reports only ever resolves once and a
 * report made while this is mid-run is picked up on the next tick.
 *
 * Idempotent like its Go counterpart: a message already taken down is
 * left alone, so re-running never notifies twice.
 */
class ReportResolutionService
{
    public const APPROVAL_QUORUM = 2;

    public function __construct(private readonly TakedownService $takedown)
    {
    }

    /**
     * Reports older than this are settled: they either reached quorum or were answered
     * (answerUnresolved). Bounds the minute-by-minute scan to recent reports.
     */
    public const WINDOW_DAYS = 14;

    /** A report that has not reached quorum after this long is answered: the post stays up. */
    public const ANSWER_AFTER_DAYS = 7;

    private const STAYING_UP = 'It is staying up on Freegle.';

    /**
     * Resolve every message with enough outstanding reports to meet quorum, then answer the
     * reporters of posts that are staying up. Returns the ids of the messages taken down.
     */
    public function resolvePending(): array
    {
        $msgids = $this->reportsQuery()
            ->where('timestamp', '>=', now()->subDays(self::WINDOW_DAYS))
            ->distinct()
            ->pluck('msgid');

        $resolved = [];

        foreach ($msgids as $msgid) {
            // One post that cannot be decided must not keep every later one waiting. It is
            // tried again on the next run.
            try {
                if ($this->resolveOne((int) $msgid)) {
                    $resolved[] = (int) $msgid;
                } else {
                    $this->answerUnresolved((int) $msgid);
                }
            } catch (\Throwable $e) {
                Log::error("ReportResolutionService: could not decide post #{$msgid}: {$e->getMessage()}");
                report($e);
            }
        }

        return $resolved;
    }

    private function reportsQuery()
    {
        return Microaction::query()
            ->where('actiontype', 'CheckMessage')
            ->where('result', 'Reject')
            ->whereNotNull('comments')
            ->where(function ($q) {
                $q->whereNull('msgcategory')->orWhere('msgcategory', 'ShouldntBeHere');
            });
    }

    /**
     * Tell each reporter of a live post, once, that it is staying up: when their report is
     * more than ANSWER_AFTER_DAYS old without reaching quorum, or when a moderator put the
     * post back after their report.
     */
    private function answerUnresolved(int $msgid): void
    {
        $message = Message::find($msgid);

        // A post that has gone, or already has an outcome (given, taken, withdrawn), needs no
        // answer about staying up.
        if (! $message || $message->deleted !== null
            || DB::table('messages_outcomes')->where('msgid', $msgid)->exists()) {
            return;
        }

        $answerBefore = now()->subDays(self::ANSWER_AFTER_DAYS);

        $reports = $this->reportsQuery()
            ->where('msgid', $msgid)
            ->where('timestamp', '>=', now()->subDays(self::WINDOW_DAYS))
            ->where(function ($q) use ($answerBefore, $message) {
                $q->where('timestamp', '<', $answerBefore);
                if ($message->rejectedat !== null) {
                    $q->orWhere('timestamp', '<=', $message->rejectedat);
                }
            })
            ->pluck('userid')
            ->unique()
            ->values();

        if ($reports->isEmpty()) {
            return;
        }

        $text = "Thanks for reporting \"{$message->subject}\". ".self::STAYING_UP;

        foreach ($this->eligibleReporters($reports, (int) $message->fromuser) as $reporterId) {
            if (! $this->takedown->alreadyToldAbout((int) $reporterId, $msgid, self::STAYING_UP)) {
                $this->takedown->tell((int) $reporterId, $text, $msgid);
            }
        }
    }

    private function resolveOne(int $msgid): bool
    {
        $message = Message::find($msgid);

        if (! $message || $message->deleted !== null) {
            // Nothing to do, or already resolved — matches Go's guard in
            // ResolveReports, which is what keeps a third report from
            // sending anything twice.
            return false;
        }

        $reports = $this->reportsQuery()
            ->where('msgid', $msgid)
            ->where('userid', '!=', $message->fromuser);

        // Only reports made since the last decision on the post count. A moderator who restored
        // a taken-down post has decided, and the reports that took it down are not counted again.
        if ($message->rejectedat !== null) {
            $reports->where('timestamp', '>', $message->rejectedat);
        }

        $reports = $reports->get();

        if ($reports->isEmpty()) {
            return false;
        }

        // A report counts when its author is a real, current member who is not banned and not
        // another account of the poster, so two throwaway or linked accounts cannot take a post
        // down between them.
        $reporterIds = $this->eligibleReporters($reports->pluck('userid')->unique()->values(), (int) $message->fromuser);
        $reporters = User::whereIn('id', $reporterIds)->get()->keyBy('id');

        $quorumMet = $reporters->contains(fn (User $u) => $u->isModerator())
            || $this->distinctPeople($reporterIds) >= self::APPROVAL_QUORUM;

        if (! $quorumMet) {
            return false;
        }

        $why = 'Other members reported that it should not be on Freegle.';

        if (! $this->takedown->takeDown($msgid, $why)) {
            return false;
        }

        Log::info("ReportResolutionService: resolved message #{$msgid} on ".$reporterIds->count().' report(s)');

        foreach ($reporterIds as $reporterId) {
            $this->tellReporter((int) $reporterId, $message);
        }

        return true;
    }

    /**
     * How many people are behind these accounts: accounts linked to each other as the same
     * person, directly or through a chain (A-B and B-C is one person), count once. Only links
     * between accounts in this list are read, so two accounts linked only through a third
     * that did not report count as two. The Go API counts ChitChat reports and check answers
     * the same way (microvolunteering.DistinctPeople).
     *
     * @param  \Illuminate\Support\Collection<int, int>  $ids
     */
    private function distinctPeople($ids): int
    {
        $ids = $ids->map(fn ($id) => (int) $id)->unique()->values();

        if ($ids->count() < 2) {
            return $ids->count();
        }

        $parent = $ids->mapWithKeys(fn ($id) => [$id => $id])->all();
        $root = function (int $id) use (&$parent, &$root): int {
            return $parent[$id] === $id ? $id : ($parent[$id] = $root($parent[$id]));
        };

        foreach (DB::table('users_related')->whereIn('user1', $ids)->whereIn('user2', $ids)->get(['user1', 'user2']) as $pair) {
            $parent[$root((int) $pair->user1)] = $root((int) $pair->user2);
        }

        return count(array_unique(array_map($root, array_keys($parent))));
    }

    /**
     * The reporters whose reports count: not deleted, not banned, and not linked to the poster
     * as another account of the same person.
     *
     * @param  \Illuminate\Support\Collection<int, int>  $reporterIds
     * @return \Illuminate\Support\Collection<int, int>
     */
    private function eligibleReporters($reporterIds, int $posterId)
    {
        if ($reporterIds->isEmpty()) {
            return $reporterIds;
        }

        $linked = DB::table('users_related')
            ->where(function ($q) use ($posterId) {
                $q->where('user1', $posterId)->orWhere('user2', $posterId);
            })
            ->get(['user1', 'user2'])
            ->flatMap(fn ($r) => [(int) $r->user1, (int) $r->user2])
            ->unique();

        return User::whereIn('id', $reporterIds)
            ->whereNull('deleted')
            ->whereNull('banned')
            ->pluck('id')
            ->map(fn ($id) => (int) $id)
            ->reject(fn ($id) => $linked->contains($id))
            ->values();
    }

    /**
     * Thank a reporter and tell them the post has been taken down, from Freegle in their
     * chat with the volunteers (TakedownService::tell).
     */
    private function tellReporter(int $reporterId, Message $message): void
    {
        $this->takedown->tell(
            $reporterId,
            "Thanks for reporting \"{$message->subject}\". Enough people agreed with you that it has been taken down.",
            (int) $message->id
        );
    }
}
