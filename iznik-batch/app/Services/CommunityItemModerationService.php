<?php

namespace App\Services;

use App\Services\Judgement\Subject;
use App\Services\Lockdown\LockdownService;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * Decides pending events and volunteering opportunities, as posts are decided, so none waits
 * for a person.
 *
 * Each pending item (new, imported, or edited after it went live) gets the judge and the
 * known-spammer check:
 *   - clean: it goes live now;
 *   - the judge says it breaks a rule outright, or a known spammer wrote it: it is refused;
 *   - anything else (a milder judge flag, or the judge unavailable): it waits
 *     AutoApproveService::PENDING_HOURS + 1 from when it was first flagged, as a post does,
 *     then goes live. A moderator can still look at it, or hold it, in that time.
 * The member who submitted it is told the outcome. Imported items (externalid set) have
 * nobody to tell.
 *
 * Where a flagged item is in its wait is kept in the cache, keyed on the item's text, so the
 * judge is asked once per version of an item rather than on every run. Losing the cache only
 * means asking again.
 */
class CommunityItemModerationService
{
    public const KIND_EVENT = 'event';

    public const KIND_VOLUNTEERING = 'volunteering';

    private const TABLES = [
        self::KIND_EVENT => 'communityevents',
        self::KIND_VOLUNTEERING => 'volunteering',
    ];

    private const NAMES = [
        self::KIND_EVENT => 'event',
        self::KIND_VOLUNTEERING => 'volunteering opportunity',
    ];

    private const WAIT_CACHE_DAYS = 7;

    public function __construct(
        private readonly ContentCheckService $contentCheck,
        private readonly TakedownService $takedown,
        private readonly LockdownService $lockdown,
    ) {
    }

    /**
     * @return array{approved:int, refused:int, waiting:int}
     */
    public function process(): array
    {
        $stats = ['approved' => 0, 'refused' => 0, 'waiting' => 0];

        $this->lockdown->ack('content-check');

        // While posts are held by a lockdown nothing goes live; it all waits for the lift.
        if ($this->lockdown->held('posts')) {
            return $stats;
        }

        foreach (self::TABLES as $kind => $table) {
            $items = DB::table($table)
                ->where('pending', 1)
                ->where('deleted', 0)
                ->whereNull('heldby')
                ->when($kind === self::KIND_VOLUNTEERING, fn ($q) => $q->where('expired', 0))
                ->orderBy('id')
                ->get(['id', 'userid', 'title', 'description', 'location', 'externalid']);

            foreach ($items as $item) {
                $stats[$this->decide($kind, $item)]++;
            }
        }

        return $stats;
    }

    private function decide(string $kind, object $item): string
    {
        $text = trim(($item->description ?? '').' '.($item->location ?? ''));
        $waitKey = "community-moderation:{$kind}:{$item->id}:".md5($item->title.'|'.$text);
        $flaggedAt = Cache::get($waitKey);

        if ($flaggedAt === null) {
            $refusal = $this->refusal($kind, $item->title, $text);

            if ($refusal === false) {
                return $this->approve($kind, $item);
            }

            if (is_string($refusal)) {
                return $this->refuse($kind, $item, $refusal);
            }

            $flaggedAt = now()->getTimestamp();
            Cache::put($waitKey, $flaggedAt, now()->addDays(self::WAIT_CACHE_DAYS));
        }

        if ($flaggedAt <= now()->subHours(AutoApproveService::PENDING_HOURS + 1)->getTimestamp()) {
            Cache::forget($waitKey);

            return $this->approve($kind, $item);
        }

        return 'waiting';
    }

    /**
     * false when the item is clean, a reason when it must be refused, null when it is
     * flagged and waits.
     */
    private function refusal(string $kind, string $title, string $text): string|false|null
    {
        if ($this->contentCheck->checkKnownSpammer($text) !== null) {
            return 'It contains something we have seen in spam.';
        }

        $reason = $this->contentCheck->judgeSubject(new Subject(
            kind: $kind === self::KIND_EVENT ? Subject::KIND_EVENT : Subject::KIND_VOLUNTEERING,
            title: $title,
            body: $text,
        ));

        if ($reason === null) {
            return false;
        }

        return ($reason['action'] ?? null) === 'takedown' ? $reason['detail'] : null;
    }

    private function approve(string $kind, object $item): string
    {
        DB::table(self::TABLES[$kind])->where('id', $item->id)->update(['pending' => 0]);
        Log::info("CommunityItemModeration: approved {$kind} #{$item->id}");

        $this->tellSubmitter($item, 'Your '.self::NAMES[$kind]." \"{$item->title}\" is now on Freegle.");

        return 'approved';
    }

    private function refuse(string $kind, object $item, string $why): string
    {
        DB::table(self::TABLES[$kind])->where('id', $item->id)->update(['deleted' => 1]);
        Log::info("CommunityItemModeration: refused {$kind} #{$item->id}: {$why}");

        $this->tellSubmitter(
            $item,
            "We couldn't put your ".self::NAMES[$kind]." \"{$item->title}\" on Freegle. {$why} "
            .'If you think this is wrong, reply here.'
        );

        return 'refused';
    }

    private function tellSubmitter(object $item, string $text): void
    {
        if ($item->externalid !== null || ! $item->userid) {
            return;
        }

        $this->takedown->tell((int) $item->userid, $text);
    }
}
