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
 * Each pending item (new, imported, or edited after it went live) gets the judge, the
 * known-spammer check and the post link checks, over its words and its contact details:
 *   - clean: it goes live now;
 *   - the judge says it breaks a rule outright, or a known spammer wrote it: it is refused;
 *   - anything else (a milder judge flag, an untrusted or messaging-app link, or the judge
 *     unavailable): it waits
 *     AutoApproveService::PENDING_HOURS + 1 from when it was first flagged, as a post does,
 *     then goes live. A moderator can still look at it, or hold it, in that time.
 * The member who submitted it is told the outcome. Imported items (externalid set) have
 * nobody to tell, and an item whose owner is banned or gone is refused without a word.
 *
 * Photos are not judged: posts' photos are fetched per message (ContentCheckService::
 * fetchPhotosForJudge), and items have no equivalent yet.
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

    /** Longest a new item takes to be decided (the flagged wait), plus a day's margin. */
    private const ANNOUNCE_HOURS = AutoApproveService::PENDING_HOURS + 1 + 24;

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
            $items = DB::table("{$table} as i")
                ->leftJoin('users as u', 'u.id', '=', 'i.userid')
                ->where('i.pending', 1)
                ->where('i.deleted', 0)
                ->whereNull('i.heldby')
                ->when($kind === self::KIND_VOLUNTEERING, fn ($q) => $q->where('i.expired', 0))
                ->orderBy('i.id')
                ->get(['i.id', 'i.userid', 'i.title', 'i.description', 'i.location', 'i.externalid', 'i.added',
                    'i.contactname', 'i.contactphone', 'i.contactemail', 'i.contacturl', 'i.lat', 'i.lng',
                    'i.reachminutes', 'u.id as ownerid', 'u.deleted as ownerdeleted', 'u.banned as ownerbanned']);

            foreach ($items as $item) {
                // An owner who is banned or has gone does not get an item put up, and is not
                // written to: the same members AutoApproveService will not approve for.
                if ($item->userid && (! $item->ownerid || $item->ownerdeleted || $item->ownerbanned)) {
                    DB::table($table)->where('id', $item->id)->update(['deleted' => 1]);
                    $stats['refused']++;

                    continue;
                }

                $stats[$this->decide($kind, $item)]++;
            }
        }

        return $stats;
    }

    private function decide(string $kind, object $item): string
    {
        // Everything the owner can change that sends the item back here (Go's
        // localreach.RecheckColumns) is in what is checked or in the wait key, so a new contact
        // link is checked and does not inherit an earlier wait.
        $text = implode("\n", array_filter([
            $item->description, $item->location, $item->contactname, $item->contactphone,
            $item->contactemail, $item->contacturl,
        ], fn ($v) => $v !== null && $v !== ''));
        $waitKey = "community-moderation:{$kind}:{$item->id}:"
            .md5(implode('|', [$item->title, $text, $item->lat, $item->lng, $item->reachminutes]));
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

        // The same link checks as a post's: an untrusted link or a messaging-app link waits as a
        // flagged post does, and the judge still sees it below for an outright scam.
        $linkFlag = $this->contentCheck->checkUrls($title, $text) ?? $this->contentCheck->checkMessagingLinks($title, $text);

        $reason = $this->contentCheck->judgeSubject(new Subject(
            kind: $kind === self::KIND_EVENT ? Subject::KIND_EVENT : Subject::KIND_VOLUNTEERING,
            title: $title,
            body: $text,
        ));

        if (($reason['action'] ?? null) === 'takedown') {
            return $reason['detail'];
        }

        return ($reason === null && $linkFlag === null) ? false : null;
    }

    private function approve(string $kind, object $item): string
    {
        DB::table(self::TABLES[$kind])->where('id', $item->id)->update(['pending' => 0]);
        Log::info("CommunityItemModeration: approved {$kind} #{$item->id}");

        // Announced only the first time it goes live: a new item is decided within
        // ANNOUNCE_HOURS of being added, and an edit of a live item later than that comes back
        // here without a second "now on Freegle". An event with no date still to come is not
        // announced; nobody would see it.
        $new = $item->added !== null && strtotime($item->added) >= now()->subHours(self::ANNOUNCE_HOURS)->getTimestamp();
        $upcoming = $kind !== self::KIND_EVENT || DB::table('communityevents_dates')
            ->where('eventid', $item->id)
            ->where('end', '>=', now())
            ->exists();

        if ($new && $upcoming) {
            $this->tellSubmitter($item, 'Your '.self::NAMES[$kind]." \"{$item->title}\" is now on Freegle.");
        }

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
