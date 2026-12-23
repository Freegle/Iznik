<?php

namespace App\Services\TrashNothing\Ingestion;

use App\Models\User;
use App\Models\UserAboutMe;
use App\Models\UserEmail;
use App\Models\UserReplyTime;
use App\Services\LokiService;
use App\Services\TrashNothing\Sync\PostSyncer;
use App\Services\TrashNothing\Sync\TrashNothingRateLimiter;
use App\Support\TransactionPolicy;
use Illuminate\Database\QueryException;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\Response;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use OpenAPI\Client\Configuration;

/**
 * The Freegle user behind a TN user id, creating one when Freegle has never met
 * the poster.
 *
 * users.tnuserid is the mapping, written by the partner membership-add flow, so
 * nearly every TN member who has touched Freegle already resolves. For the rest
 * TN's public API (GET /users/{id}) gives a username, and
 * username@user.trashnothing.com is a deliverable address (TN confirmed both),
 * so a reply to the post can reach them.
 *
 * Only a TN id says who someone is. A member we have not met gets an account of
 * their own, whatever accounts hold their username, because TN does not promise a
 * username is unique and an address can sit on the wrong account.
 *
 * It writes user data only: the user, its address, and the about-me and reply
 * time TN reports. Group membership is not its business. GroupPostIngestionService
 * gives the poster the one membership their post needs, as it does for every
 * poster, and TN's partner flow adds the rest if the member joins other
 * communities. No lastlocation either, so a new user's first post goes Pending
 * as an unmapped user.
 *
 * With $dryRun = true nothing is written. Every would-be write emits a
 * TN-SYNC-TRACE [WRITE] line, and a would-be new user comes back unsaved.
 */
class TnUserProvisioner
{
    /**
     * TN has no user with this id (404), or gives no usable username for it. TN
     * answered, so this is final: the post is skipped and the sync moves on. The answer is
     * remembered for ANSWER_TTL_MINUTES, so TN is not asked again for each of the poster's posts.
     */
    public const REASON_NOT_FOUND = 'tn-user-not-found';

    /**
     * TN could not be asked (network error, timeout, 408, 429, 5xx, a challenge), so
     * nothing is known about the poster. This is transient: the post sync stops
     * at the post and the next run asks again (PostSyncer::sync()), until the poster has gone
     * unanswered for LOOKUP_GIVE_UP_AFTER_MINUTES and the reason becomes REASON_LOOKUP_GAVE_UP.
     */
    public const REASON_LOOKUP_FAILED = 'tn-user-lookup-failed';

    /**
     * TN answered with a client error other than 404 that no retry will change (400, 410,
     * 422, 451 and the like). It is about this poster, so it is final like a 404: the post
     * is skipped and the sync moves on. Reported to Sentry once a day for each status. Remembered
     * for ANSWER_TTL_MINUTES like a 404.
     */
    public const REASON_LOOKUP_REFUSED = 'tn-user-lookup-refused';

    /**
     * The lookups for this post's poster kept failing for LOOKUP_GIVE_UP_AFTER_MINUTES.
     * Final: the post is skipped so that one poster cannot hold up every post behind it.
     */
    public const REASON_LOOKUP_GAVE_UP = 'tn-user-lookup-gave-up';

    /**
     * TN rejected the public API key (401 or 403 without a Cloudflare challenge). That fails
     * every lookup until the key is fixed and says nothing about the poster, so holding the
     * window would only hold up the posts behind. The sync skips the post as a miss, which the
     * coverage check's backfill asks about again once the key works; the backfill itself
     * treats it as "try later". Never counted towards LOOKUP_GIVE_UP_AFTER_MINUTES. Sentry hears about
     * the key at most once an hour.
     */
    public const REASON_LOOKUP_KEY_REJECTED = 'tn-user-lookup-key-rejected';

    /**
     * A deleted Freegle account still holds this tnuserid. users.tnuserid is unique, so no
     * live account can be given it, and a post must not go to a deleted one. Deleting is a
     * decision (the member leaving, or a merge), and it is not this class's to undo by
     * taking the id back. The id is released when the account is forgotten (User::forget()
     * and UserManagementService::forgetUser() both clear it), after which the poster's next
     * post finds or makes a live account.
     */
    public const REASON_ACCOUNT_DELETED = 'tn-account-deleted';

    // MySQL ER_DUP_ENTRY.
    private const DUPLICATE_KEY = 1062;

    // A lookup holds up the whole post sync, so it gives up quickly. Laravel's defaults
    // are 30 seconds and 10.
    private const LOOKUP_TIMEOUT_SECONDS = 10;

    private const LOOKUP_CONNECT_TIMEOUT_SECONDS = 5;

    /**
     * How long one post's poster can go unanswered, from the first failed lookup, before
     * Sentry hears of it. A run stops at the first post it cannot look up, so every post
     * behind it waits: a blip of a minute or two is not worth a report.
     *
     * In minutes, not runs, so it does not change with how often tn:sync runs.
     */
    public const LOOKUP_WARN_AFTER_MINUTES = 5;

    /**
     * How long one post's poster can go unanswered, from the first failed lookup, before the
     * post is skipped for good (REASON_LOOKUP_GAVE_UP). In minutes, not runs, like the warning.
     */
    public const LOOKUP_GIVE_UP_AFTER_MINUTES = 30;

    private const FIRST_FAILED_KEY_PREFIX = 'tn-user-lookup:poster-first-failed-at:';

    private const WARNED_KEY_PREFIX = 'tn-user-lookup:warned:';

    private const GAVE_UP_REPORTED_KEY_PREFIX = 'tn-user-lookup:gave-up-reported:';

    // The first failure is remembered well past the half hour it takes to give up, so a post
    // read again after it gave up is not given a fresh half hour straight away.
    private const FAILED_TTL_HOURS = 24;

    private const ANSWER_KEY_PREFIX = 'tn-user-lookup:final-answer:';

    // TN's final answer about a poster is remembered this long, so a run that meets several of
    // their posts asks once. It is short because the answer can be wrong (a bad base URL, a 404
    // from an edge, a user too new to be on TN's replica): until it expires every post by the
    // poster is skipped, and fixing the cause does not bring them back. The cost of asking
    // again is one lookup for each poster an hour, within the rate limit the posts sync shares.
    private const ANSWER_TTL_MINUTES = 60;

    // The only answers worth remembering: TN replied, and a retry would get the same reply.
    private const REMEMBERED_REASONS = [self::REASON_NOT_FOUND, self::REASON_LOOKUP_REFUSED];

    private const REJECTED_KEY_REPORTED_KEY = 'tn-user-lookup:rejected-key-reported';

    private const REFUSED_REPORTED_KEY_PREFIX = 'tn-user-lookup:refused-reported:';

    // Client errors that say nothing about the poster: 401/403 are the key (or a block),
    // 408 and 429 are TN being slow or busy. Every other 4xx is about this poster.
    private const TRANSIENT_CLIENT_ERRORS = [401, 403, 408, 429];

    private ?string $lastFailureReason = null;

    // The TN post being resolved, so a failed lookup is counted against it. Null when the
    // caller has no post (nothing is counted then).
    private ?string $tnPostId = null;

    public function __construct(
        private readonly bool $dryRun,
        private readonly bool $localTesting,
        private readonly string $publicApiKey,
        private readonly LokiService $loki,
        // Shared with the TN syncers - TN rate-limits per key, and this calls
        // the public API with the same key as the posts sync.
        private readonly ?TrashNothingRateLimiter $rateLimiter = null,
    ) {}

    /**
     * Why the last resolveOrCreate() returned null: one of the REASON_*
     * constants, or null after a success.
     */
    public function lastFailureReason(): ?string
    {
        return $this->lastFailureReason;
    }

    /**
     * @param  string|null  $tnPostId  The TN post this poster is wanted for. A failed lookup is
     *                                 counted against it, across runs, so that a poster TN keeps
     *                                 failing for stops holding up the sync (LOOKUP_GIVE_UP_AFTER_MINUTES).
     */
    public function resolveOrCreate(int $tnUserId, ?string $tnPostId = null): ?User
    {
        $this->lastFailureReason = null;
        $this->tnPostId = $tnPostId === '' ? null : $tnPostId;

        $user = $this->findByTnUserId($tnUserId);
        if ($user !== null) {
            return $user;
        }

        // Checked before TN is asked: whatever TN says, this id cannot go to a live account
        // while a deleted one holds it.
        if ($this->deletedAccountHolds($tnUserId)) {
            $this->trace($tnUserId, 'account-deleted');
            return $this->fail(self::REASON_ACCOUNT_DELETED);
        }

        $remembered = $this->rememberedAnswer($tnUserId);
        if ($remembered !== null) {
            $this->trace($tnUserId, 'remembered result=' . $remembered);
            return $this->fail($remembered);
        }

        $tnUser = $this->fetchTnUser($tnUserId);
        if ($tnUser === null) {
            // fetchTnUser() set the reason.
            return null;
        }

        $username = trim((string) ($tnUser['username'] ?? ''));
        $email    = $username === '' ? '' : User::tnEmailForUsername($username);
        if ($username === '' || !filter_var($email, FILTER_VALIDATE_EMAIL)) {
            $this->clearFailureClock($tnUserId);
            $this->trace($tnUserId, 'no-usable-username');
            return $this->failFinal($tnUserId, self::REASON_NOT_FOUND);
        }

        try {
            $user = $this->provision($tnUserId, $username, $email, $tnUser);
        } catch (QueryException $e) {
            if (($e->errorInfo[1] ?? null) !== self::DUPLICATE_KEY) {
                throw $e;
            }

            $user = $this->afterLostRace($tnUserId, $e);
        }

        // Only a poster who now has an account is past the failures: TN answering and Freegle
        // then failing to write (a lost race with no winner) is still a failed lookup.
        if ($user !== null) {
            $this->clearFailureClock($tnUserId);
        }

        return $user;
    }

    /**
     * The username TN gives this member now, by their TN user id, or null with the reason set. It
     * only asks: no account is looked for, made or changed.
     */
    public function currentUsername(int $tnUserId): ?string
    {
        $this->lastFailureReason = null;
        $this->tnPostId = null;

        $tnUser = $this->fetchTnUser($tnUserId);
        if ($tnUser === null) {
            // fetchTnUser() set the reason.
            return null;
        }

        $username = trim((string) ($tnUser['username'] ?? ''));

        return $username === '' ? $this->fail(self::REASON_NOT_FOUND) : $username;
    }

    /**
     * TN has just said this id has this username, so the bare address is this member's, and
     * users_emails.email is unique: it moves here from whichever account holds it. A deleted one
     * proves no more than a live one, and only keeps an address until it is forgotten.
     */
    private function provision(int $tnUserId, string $username, string $email, array $tnUser): ?User
    {
        $holder = UserEmail::where('email', $email)->value('userid');

        $user = $this->create($tnUserId, $username, $email, $tnUser, $holder === null ? null : (int) $holder);

        $this->trace($tnUserId, 'created user_id=' . ($user->id ?? 'dry-run'));
        $this->loki->logEvent('tn-sync', 'user-create-from-tn', [
            'tn_user_id' => $tnUserId,
            'user_id'    => $user->id,
        ]);

        return $user;
    }

    /**
     * A duplicate key while writing means another process got there first:
     * tn:sync and the hourly tn:verify-email-coverage backfill can provision
     * the same poster at the same moment. Its user is the answer.
     */
    private function afterLostRace(int $tnUserId, QueryException $e): ?User
    {
        // findByTnUserId() reads the primary, where the winner's row is.
        $user = $this->findByTnUserId($tnUserId);
        if ($user === null) {
            Log::warning('TN user provisioning: duplicate key without a tnuserid winner', [
                'tn_user_id' => $tnUserId,
                'error'      => $e->getMessage(),
            ]);
            return $this->lookupFailed($tnUserId);
        }

        $this->trace($tnUserId, 'lost-race user_id=' . $user->id);

        return $user;
    }

    private function trace(int $tnUserId, string $result): void
    {
        Log::info('TN-SYNC-TRACE [TN-USER] tn_user_id=' . $tnUserId . ' result=' . $result);
    }

    /**
     * Read from the primary: a poster created a moment ago, by this run or another, may
     * not have reached the replica yet. Missing them there asks TN again, tries to create
     * them and fails on the unique tnuserid index.
     */
    private function findByTnUserId(int $tnUserId): ?User
    {
        return User::where('tnuserid', $tnUserId)->whereNull('deleted')->orderBy('id')->useWritePdo()->first();
    }

    /**
     * Whether a deleted account holds this tnuserid. Read from the primary, like the live
     * lookup, so the two always agree about who holds the id.
     */
    private function deletedAccountHolds(int $tnUserId): bool
    {
        return User::where('tnuserid', $tnUserId)->whereNotNull('deleted')->useWritePdo()->exists();
    }

    private function fail(string $reason): null
    {
        $this->lastFailureReason = $reason;

        return null;
    }

    /**
     * TN's own final answer about this poster (REMEMBERED_REASONS): remembered for
     * ANSWER_TTL_MINUTES so that the same poster is not asked about again for every post they
     * make, in every sync window that overlaps. Only an answer is remembered, never a
     * failure to get one, and nothing is written by a dry run or from fixtures.
     */
    private function failFinal(int $tnUserId, string $reason): null
    {
        if (!$this->dryRun && !$this->localTesting) {
            Cache::put(self::ANSWER_KEY_PREFIX . $tnUserId, $reason, now()->addMinutes(self::ANSWER_TTL_MINUTES));
        }

        return $this->fail($reason);
    }

    private function rememberedAnswer(int $tnUserId): ?string
    {
        if ($this->localTesting) {
            return null;
        }

        $reason = Cache::get(self::ANSWER_KEY_PREFIX . $tnUserId);

        return in_array($reason, self::REMEMBERED_REASONS, true) ? $reason : null;
    }

    /**
     * TN's record for the user, or null with the reason set.
     *
     * TN answering is final. A 404 is REASON_NOT_FOUND, and a client error that no retry
     * would change (400, 410, 422, 451...) is REASON_LOOKUP_REFUSED. Anything that says
     * nothing about the poster is REASON_LOOKUP_FAILED and is retried: a network error or
     * timeout, 408, 429, 5xx, a Cloudflare challenge, and a 200 that is not JSON. The key
     * being rejected (401/403) is REASON_LOOKUP_KEY_REJECTED and is reported, since every
     * lookup fails until it is fixed.
     */
    private function fetchTnUser(int $tnUserId): ?array
    {
        if ($this->localTesting) {
            $file = base_path("tests/fixtures/tn_sync/users/{$tnUserId}.json");
            if (!file_exists($file)) {
                Log::info('TN-SYNC-TRACE [TN-USER] missing fixture file=' . $file);
                return $this->fail(self::REASON_NOT_FOUND);
            }

            $payload = json_decode(file_get_contents($file), true);
            return is_array($payload) ? $payload : $this->lookupFailed($tnUserId);
        }

        $limiter = $this->rateLimiter ?? app(TrashNothingRateLimiter::class);
        if (!$limiter->await()) {
            // Not asked, as after a 429: a failure to ask, retried on the next run.
            $this->trace($tnUserId, 'held');
            return $this->lookupFailed($tnUserId);
        }

        // The generated client has no getUser, but its host is this API's.
        $base = rtrim(Configuration::getDefaultConfiguration()->getHost(), '/');

        try {
            // The key is only accepted as ?api_key= - a header gives 401.
            $response = Http::timeout(self::LOOKUP_TIMEOUT_SECONDS)
                ->connectTimeout(self::LOOKUP_CONNECT_TIMEOUT_SECONDS)
                ->get("{$base}/users/{$tnUserId}", ['api_key' => $this->publicApiKey]);
        } catch (ConnectionException $e) {
            Log::warning('TN user provisioning: lookup failed', [
                'tn_user_id' => $tnUserId,
                'error'      => PostSyncer::redactApiKey($e->getMessage()),
            ]);
            return $this->lookupFailed($tnUserId);
        }

        // TN's errors are text/html, not JSON, so check the status before
        // decoding. A Cloudflare challenge is a block, not an answer.
        $challenged = (bool) $response->header('cf-mitigated');
        $status     = $response->status();
        $limiter->noteStatus($status, $response->header('Retry-After'));

        if ($status === 404 && !$challenged) {
            $this->clearFailureClock($tnUserId);
            $this->trace($tnUserId, 'not-found');
            return $this->failFinal($tnUserId, self::REASON_NOT_FOUND);
        }

        if (!$challenged && $status >= 400 && $status < 500 && !in_array($status, self::TRANSIENT_CLIENT_ERRORS, true)) {
            $this->clearFailureClock($tnUserId);

            return $this->lookupRefused($tnUserId, $response);
        }

        $payload = $response->successful() && !$challenged
            ? $response->json()
            : null;

        if (!is_array($payload)) {
            Log::warning('TN user provisioning: lookup failed', [
                'tn_user_id'  => $tnUserId,
                'status'      => $status,
                'retry_after' => $response->header('Retry-After') ?: null,
                'body'        => PostSyncer::redactApiKey(mb_substr($response->body(), 0, 200)),
            ]);

            if (in_array($status, [401, 403], true) && !$challenged) {
                $this->reportRejectedKey($status);

                return $this->fail(self::REASON_LOOKUP_KEY_REJECTED);
            }

            return $this->lookupFailed($tnUserId);
        }

        return $payload;
    }

    /**
     * TN answered about this poster, so what went before was a blip and the next failure starts
     * the clock again. Not in a dry run, which keeps nothing.
     */
    private function clearFailureClock(int $tnUserId): void
    {
        if (!$this->dryRun && !$this->localTesting) {
            Cache::forget(self::FIRST_FAILED_KEY_PREFIX . $tnUserId);
        }
    }

    /**
     * TN answered with a client error about this poster that a retry would not change. Logged
     * every time; Sentry hears of each status once a day, enough to learn that TN says it
     * without a burst of reports when a run meets several.
     */
    private function lookupRefused(int $tnUserId, Response $response): null
    {
        $status = $response->status();

        Log::warning('TN user provisioning: lookup refused', [
            'tn_user_id' => $tnUserId,
            'status'     => $status,
            'body'       => PostSyncer::redactApiKey(mb_substr($response->body(), 0, 200)),
        ]);
        $this->trace($tnUserId, 'refused status=' . $status);

        if (Cache::add(self::REFUSED_REPORTED_KEY_PREFIX . $status, true, now()->addDay())) {
            $this->report("TrashNothing refused the lookup of a member with HTTP {$status} (TN user {$tnUserId}):"
                . ' that is final for the member, so any posts of theirs are skipped. Reported once a day for each status');
        }

        return $this->failFinal($tnUserId, self::REASON_LOOKUP_REFUSED);
    }

    /**
     * TN could not be asked about this poster. Timed against the poster from their first failed
     * lookup, because the post sync stops at each of their posts and asks again next run, and a
     * poster that always fails would otherwise hold up every post behind them for ever. An
     * answer from TN, of any kind, stops the clock.
     *
     * Sentry hears of it for each post once the poster has waited LOOKUP_WARN_AFTER_MINUTES, so a
     * wedge is seen while it is still short. After LOOKUP_GIVE_UP_AFTER_MINUTES the poster's posts
     * are given up (REASON_LOOKUP_GAVE_UP): skipped, and Sentry hears of that for each post too.
     * After that every further failure is a give-up with no new report, and a lookup that works
     * still ingests the post.
     *
     * Nothing is timed without a post, or in a dry run, which must not change what the next
     * real run sees.
     */
    private function lookupFailed(int $tnUserId): null
    {
        $minutes = $this->minutesSinceFirstFailedLookup($tnUserId);

        if ($minutes !== null && $minutes >= self::LOOKUP_GIVE_UP_AFTER_MINUTES) {
            if ($this->firstTimeFor(self::GAVE_UP_REPORTED_KEY_PREFIX)) {
                $this->report("TrashNothing post {$this->tnPostId} was skipped after its poster (TN user {$tnUserId})"
                    . ' could not be looked up for ' . self::LOOKUP_GIVE_UP_AFTER_MINUTES . ' minutes: the sync moves on without it');
            }

            return $this->fail(self::REASON_LOOKUP_GAVE_UP);
        }

        if ($minutes !== null && $minutes >= self::LOOKUP_WARN_AFTER_MINUTES
            && $this->firstTimeFor(self::WARNED_KEY_PREFIX)) {
            $this->report("TrashNothing post {$this->tnPostId} has been held up for " . self::LOOKUP_WARN_AFTER_MINUTES
                . " minutes because its poster (TN user {$tnUserId}) cannot be looked up: the post sync stops at the"
                . ' post, so later posts are waiting. It is skipped after ' . self::LOOKUP_GIVE_UP_AFTER_MINUTES . ' minutes');
        }

        return $this->fail(self::REASON_LOOKUP_FAILED);
    }

    /**
     * Whole minutes since this poster first failed a lookup, without an answer since. A first
     * failure starts the clock and answers 0. Null when nothing is timed: no post, or a dry run.
     */
    private function minutesSinceFirstFailedLookup(int $tnUserId): ?int
    {
        if ($this->tnPostId === null || $this->dryRun) {
            return null;
        }

        $key = self::FIRST_FAILED_KEY_PREFIX . $tnUserId;
        $now = now()->getTimestamp();
        Cache::add($key, $now, now()->addHours(self::FAILED_TTL_HOURS));
        $since = Cache::get($key);

        // Missing when the entry expired between the add and the read.
        return is_numeric($since) ? intdiv($now - (int) $since, 60) : 0;
    }

    /**
     * True the first time it is asked for this post and this prefix, so each report is sent
     * once however many runs come after it.
     */
    private function firstTimeFor(string $prefix): bool
    {
        return Cache::add($prefix . $this->tnPostId, true, now()->addHours(self::FAILED_TTL_HOURS));
    }

    /**
     * At most once an hour: the sync runs every few seconds and a rejected key fails every run.
     */
    private function reportRejectedKey(int $status): void
    {
        if (!Cache::add(self::REJECTED_KEY_REPORTED_KEY, true, now()->addHour())) {
            return;
        }

        $this->report("TrashNothing user lookup was rejected with HTTP {$status}: every poster Freegle has not"
            . ' met is waiting until the public API key is accepted. Reported at most once an hour');
    }

    private function report(string $message): void
    {
        Log::error($message);

        if (app()->bound('sentry')) {
            app('sentry')->captureMessage($message, \Sentry\Severity::error());
        }
    }

    private function create(int $tnUserId, string $username, string $email, array $tnUser, ?int $takeAddressFrom): User
    {
        $attributes = [
            'fullname'     => User::tnDisplayName($username),
            'systemrole'   => User::SYSTEMROLE_USER,
            'added'        => now(),
            'lastaccess'   => now(),
            'tnuserid'     => $tnUserId,
            // Unmapped by decision, and set explicitly because the caller reads
            // it: a model built from attributes has no key for an unset column,
            // so $user->lastlocation would resolve the lastLocation() relation
            // and throw instead of giving null.
            'lastlocation' => null,
        ];
        foreach (['firstname', 'lastname'] as $field) {
            $value = trim((string) ($tnUser[$field] ?? ''));
            if ($value !== '') {
                $attributes[$field] = $value;
            }
        }

        $aboutMe = isset($tnUser['about_me']) ? (string) $tnUser['about_me'] : null;
        // isset() not !empty(): a reply time of 0 is legitimate.
        $replyTime = isset($tnUser['reply_time']) ? (int) $tnUser['reply_time'] : null;

        Log::info('TN-SYNC-TRACE [WRITE] table=users op=insert set=tnuserid=' . $tnUserId . ',fullname=' . $attributes['fullname']);

        if ($this->dryRun) {
            // Not addEmail(dryRun: true): it reads $this->id, which an unsaved
            // user does not have (assignUserToToDonation takes an int).
            $user = new User($attributes);
            Log::info('TN-SYNC-TRACE [WRITE] table=users_emails op=' . ($takeAddressFrom === null ? 'insert' : 'update') . ' where=userid=new set=email=' . $email . ',preferred=1');
            $this->traceAboutMeAndReplyTime($user, $aboutMe, $replyTime);
            return $user;
        }

        return TransactionPolicy::atomic(function () use ($attributes, $email, $takeAddressFrom, $aboutMe, $replyTime) {
            $user = User::create($attributes);
            if ($takeAddressFrom === null) {
                $user->addEmail($email);
            } else {
                $user->takeTnAddress($email, $takeAddressFrom);
            }
            $this->traceAboutMeAndReplyTime($user, $aboutMe, $replyTime);

            if ($aboutMe !== null) {
                UserAboutMe::create(['userid' => $user->id, 'timestamp' => now(), 'text' => $aboutMe]);
            }
            if ($replyTime !== null) {
                UserReplyTime::create(['userid' => $user->id, 'replytime' => $replyTime, 'timestamp' => now()]);
            }

            return $user;
        }, 'TN user create: the user, its address, about-me and reply time exist together');
    }

    private function traceAboutMeAndReplyTime(User $user, ?string $aboutMe, ?int $replyTime): void
    {
        if ($aboutMe !== null) {
            Log::info('TN-SYNC-TRACE [WRITE] table=users_aboutme op=insert where=userid=' . $user->id . ' set=text=len=' . strlen($aboutMe));
        }
        if ($replyTime !== null) {
            Log::info('TN-SYNC-TRACE [WRITE] table=users_replytime op=insert where=userid=' . $user->id . ' set=replytime=' . $replyTime);
        }
    }
}
