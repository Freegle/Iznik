<?php

namespace App\Models;

use App\Services\TrashNothing\Sync\TnUserIdMergeConflict;
use App\Support\EloquentUtils;
use App\Support\NameSanitiser;
use App\Support\TransactionPolicy;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Database\Eloquent\Relations\HasOne;
use Illuminate\Database\QueryException;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log as Logger;
use OwenIt\Auditing\Contracts\Auditable;

/**
 * @see ../../database/migrations/2025_12_10_094529_create_users_table.php
 * @property int $id
 * @property string|null $yahooUserId Unique ID of user on Yahoo if known
 * @property string|null $firstname
 * @property string|null $lastname
 * @property string|null $fullname
 * @property string $systemrole System-wide roles
 * @property \Illuminate\Support\Carbon $added
 * @property \Illuminate\Support\Carbon $lastaccess
 * @property array<array-key, mixed>|null $settings JSON-encoded settings
 * @property int $gotrealemail Until migrated, whether polled FD/TN to get real email
 * @property string|null $yahooid Any known YahooID for this user
 * @property int $licenses Any licenses not added to groups
 * @property int $newslettersallowed Central mails
 * @property int $relevantallowed
 * @property string|null $onholidaytill
 * @property int $marketingconsent Whether we have PECR consent
 * @property int $publishconsent Can we republish posts to non-members
 * @property int|null $lastlocation
 * @property string|null $lastrelevantcheck
 * @property string|null $lastidlechaseup
 * @property int $bouncing Whether preferred email has been determined to be bouncing
 * @property string|null $permissions
 * @property int|null $invitesleft
 * @property string|null $source
 * @property string $chatmodstatus
 * @property \Illuminate\Support\Carbon|null $deleted
 * @property int $inventedname
 * @property string $newsfeedmodstatus
 * @property int $replyambit
 * @property string|null $engagement
 * @property string|null $trustlevel
 * @property string|null $lastupdated
 * @property int|null $tnuserid
 * @property int|null $ljuserid
 * @property \Illuminate\Support\Carbon|null $forgotten
 * @property-read \Illuminate\Database\Eloquent\Collection<int, \App\Models\ChatMessage> $chatMessages
 * @property-read int|null $chat_messages_count
 * @property-read \Illuminate\Database\Eloquent\Collection<int, \App\Models\ChatRoom> $chatRoomsAsUser1
 * @property-read int|null $chat_rooms_as_user1_count
 * @property-read \Illuminate\Database\Eloquent\Collection<int, \App\Models\ChatRoom> $chatRoomsAsUser2
 * @property-read int|null $chat_rooms_as_user2_count
 * @property-read \Illuminate\Database\Eloquent\Collection<int, \App\Models\UserDonation> $donations
 * @property-read int|null $donations_count
 * @property-read \Illuminate\Database\Eloquent\Collection<int, \App\Models\EmailTracking> $emailTracking
 * @property-read int|null $email_tracking_count
 * @property-read \Illuminate\Database\Eloquent\Collection<int, \App\Models\UserEmail> $emails
 * @property-read int|null $emails_count
 * @property-read string $display_name
 * @property-read string|null $email_preferred
 * @property-read string|null $first_name
 * @property-read \App\Models\GiftAid|null $giftAid
 * @property-read \App\Models\Location|null $lastLocation
 * @property-read \Illuminate\Database\Eloquent\Collection<int, \App\Models\Message> $messages
 * @property-read int|null $messages_count
 * @property-read \Illuminate\Database\Eloquent\Collection<int, \App\Models\Notification> $notifications
 * @property-read int|null $notifications_count
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User newModelQuery()
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User newQuery()
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User query()
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereAdded($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereBouncing($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereChatmodstatus($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereDeleted($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereEngagement($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereFirstname($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereForgotten($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereFullname($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereGotrealemail($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereId($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereInventedname($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereInvitesleft($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereLastaccess($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereLastidlechaseup($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereLastlocation($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereLastname($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereLastrelevantcheck($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereLastupdated($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereLicenses($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereLjuserid($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereMarketingconsent($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereNewsfeedmodstatus($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereNewslettersallowed($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereOnholidaytill($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User wherePermissions($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User wherePublishconsent($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereRelevantallowed($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereReplyambit($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereSettings($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereSource($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereSystemrole($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereTnuserid($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereTrustlevel($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereYahooUserId($value)
 * @method static \Illuminate\Database\Eloquent\Builder<static>|User whereYahooid($value)
 * @mixin \Eloquent
 */
class User extends Model implements Auditable
{
    use \OwenIt\Auditing\Auditable;

    protected $table = 'users';
    protected $guarded = ['id'];
    public $timestamps = FALSE;

    // The domain of a TrashNothing member's address.
    public const TN_EMAIL_SUFFIX = '@user.trashnothing.com';

    // System-wide roles.
    public const SYSTEMROLE_USER = 'User';
    public const SYSTEMROLE_MODERATOR = 'Moderator';
    public const SYSTEMROLE_SUPPORT = 'Support';
    public const SYSTEMROLE_ADMIN = 'Admin';

    // Login types.
    public const LOGIN_NATIVE = 'Native';

    /**
     * Skip users who haven't accessed in this many days when sending bulk
     * notification emails. Matches V1's Engage::USER_INACTIVE
     * (365*24*60*60/2 ≈ 182.5 days). Filtering on this protects deliverability:
     * a sustained send to a large dormant-mailbox population trips spam
     * filters and damages the sending domain reputation.
     */
    public const USER_INACTIVE_DAYS = 182;
    public const USER_INACTIVE = self::USER_INACTIVE_DAYS * 86400;

    // How long "don't ask me to donate" lasts. Twin of DonationAskOptOutDays in the Go API.
    public const DONATION_ASK_OPTOUT_DAYS = 365;

    // Gift aid period weights for merge comparison (lower = more favourable).
    public const GIFTAID_PERIOD_PAST_4_YEARS_AND_FUTURE = 'Past4YearsAndFuture';
    public const GIFTAID_PERIOD_SINCE = 'Since';
    public const GIFTAID_PERIOD_FUTURE = 'Future';
    public const GIFTAID_PERIOD_THIS = 'This';
    public const GIFTAID_PERIOD_DECLINED = 'Declined';

    protected $casts = [
        'added' => 'datetime',
        'lastaccess' => 'datetime',
        'deleted' => 'datetime',
        'forgotten' => 'datetime',
        'settings' => 'array',
    ];

    /**
     * Get user's email addresses.
     */
    public function emails(): HasMany
    {
        return $this->hasMany(UserEmail::class, 'userid');
    }

    /**
     * Get chat rooms where user is user1.
     */
    public function chatRoomsAsUser1(): HasMany
    {
        return $this->hasMany(ChatRoom::class, 'user1');
    }

    /**
     * Get chat rooms where user is user2.
     */
    public function chatRoomsAsUser2(): HasMany
    {
        return $this->hasMany(ChatRoom::class, 'user2');
    }

    /**
     * Get user's donations.
     */
    public function donations(): HasMany
    {
        return $this->hasMany(UserDonation::class, 'userid');
    }

    /**
     * Get user's gift aid declaration.
     */
    public function giftAid(): HasOne
    {
        return $this->hasOne(GiftAid::class, 'userid');
    }

    /**
     * Get user's messages.
     */
    public function messages(): HasMany
    {
        return $this->hasMany(Message::class, 'fromuser');
    }

    /**
     * Get user's notifications.
     */
    public function notifications(): HasMany
    {
        return $this->hasMany(Notification::class, 'touser');
    }

    /**
     * Get user's chat messages.
     */
    public function chatMessages(): HasMany
    {
        return $this->hasMany(ChatMessage::class, 'userid');
    }

    /**
     * Get user's email tracking records.
     */
    public function emailTracking(): HasMany
    {
        return $this->hasMany(EmailTracking::class, 'userid');
    }

    /**
     * Get the user's preferred email address.
     *
     * Excludes internal Freegle domains (users.ilovefreegle.org, groups.ilovefreegle.org, etc.)
     * and Yahoo Groups addresses, matching the legacy V1 PHP implementation's getEmailPreferred() behavior.
     */
    public function getEmailPreferredAttribute(): ?string
    {
        $emails = $this->emails()
            ->orderBy('preferred', 'desc')
            ->orderBy('validated', 'desc')
            ->pluck('email');

        foreach ($emails as $email) {
            if (!self::isInternalEmail($email)) {
                return $email;
            }
        }

        return NULL;
    }

    /**
     * Check if an email address is an internal Freegle domain that shouldn't receive external mail.
     *
     * Matches the legacy V1 PHP implementation's Mail::ourDomain() + GROUP_DOMAIN + yahoogroups filtering.
     */
    public static function isInternalEmail(string $email): bool
    {
        $email = strtolower($email);

        // Check against internal domains (users.ilovefreegle.org, groups.ilovefreegle.org, etc.)
        $internalDomains = config('freegle.mail.internal_domains', [
            'users.ilovefreegle.org',
            'groups.ilovefreegle.org',
            'direct.ilovefreegle.org',
            'republisher.freegle.in',
            // Keep in step with config/freegle.php - see the note there on why
            // modtools.org belongs in this list.
            'modtools.org',
        ]);

        foreach ($internalDomains as $domain) {
            if (str_contains($email, '@' . strtolower($domain))) {
                return TRUE;
            }
        }

        // Check against excluded domain patterns (e.g., @yahoogroups.)
        $excludedPatterns = config('freegle.mail.excluded_domain_patterns', [
            '@yahoogroups.',
        ]);

        foreach ($excludedPatterns as $pattern) {
            if (str_contains($email, strtolower($pattern))) {
                return TRUE;
            }
        }

        return FALSE;
    }

    /**
     * Get full name or display name.
     * Strips the "-gXXX" suffix from TrashNothing user names.
     * Rewrites misleading brand/authority names for non-mods on display
     * (Discourse #9587) — storage is untouched.
     */
    public function getDisplayNameAttribute(): string
    {
        $name = null;

        if ($this->fullname) {
            $name = $this->fullname;
        } elseif ($this->firstname || $this->lastname) {
            $name = trim("{$this->firstname} {$this->lastname}");
        }

        if (!$name) {
            return 'Freegle User';
        }

        $name = self::removeTNGroup($name);

        if (!NameSanitiser::isSuspicious($name)) {
            return $name;
        }

        return NameSanitiser::sanitize($name, $this->isNameExempt());
    }

    /**
     * A user is exempt from the display-name sanitiser when they are a
     * platform mod/support/admin, or one of
     * Freegle's own mailboxes.
     */
    public function isNameExempt(): bool
    {
        if (in_array($this->systemrole, [User::SYSTEMROLE_MODERATOR, User::SYSTEMROLE_SUPPORT, User::SYSTEMROLE_ADMIN], TRUE)) {
            return TRUE;
        }
        return $this->isModerator() || $this->isOfficialFreegleUser();
    }

    /**
     * Freegle's own mailboxes (support@, mentors@, ...), from the mail config.
     * iznik-server-go/user/namevalidation.go keeps the same list.
     *
     * @return string[]
     */
    public static function officialAddresses(): array
    {
        $mail = config('freegle.mail');
        $addrs = [];
        foreach ([
            'noreply_addr', 'geek_alerts_addr', 'geeks_addr', 'support_addr',
            'chitchat_support_addr', 'spam_addr', 'partnerships_addr', 'info_addr',
            'fundraising_addr', 'thanks_addr', 'mentors_addr', 'centralmods_addr',
            'treasurer_addr',
        ] as $key) {
            $addrs[] = $mail[$key] ?? NULL;
        }
        $addrs[] = config('freegle.communitynews.system_user_email');
        $addrs[] = config('freegle.firstreply.chat.system_user_email');

        return array_values(array_unique(array_filter($addrs)));
    }

    /**
     * Whether this user holds one of Freegle's own mailbox addresses. Those
     * users are genuine Freegle, so "Freegle Support" is not impersonation.
     */
    public function isOfficialFreegleUser(): bool
    {
        return $this->emails()->whereIn('email', self::officialAddresses())->exists();
    }

    /**
     * Remove TrashNothing group suffix from a name.
     * TN users often have names like "Alice-g298" - we hide the "-gXXX" part.
     */
    public static function removeTNGroup(string $name): string
    {
        return preg_replace('/^([\s\S]+?)-g[0-9]+$/', '$1', $name);
    }

    /**
     * Display name for a TN username: dots and underscores become spaces, then
     * title case ("tricia.hayes" -> "Tricia Hayes").
     *
     * Capitalises after any non-alphanumeric, not just whitespace ("mary-jane" ->
     * "Mary-Jane"), as Go's strings.Title does in CreatePartnerUser, so ucwords()
     * would give a different name for the same username.
     */
    public static function tnDisplayName(string $username): string
    {
        $name = str_replace(['.', '_'], ' ', $username);

        return preg_replace_callback(
            '/(?<![\p{L}\p{N}_])\p{Ll}/u',
            fn ($m) => mb_strtoupper($m[0]),
            $name
        );
    }

    /**
     * The bare TN address for a username. TN confirm it is deliverable.
     */
    public static function tnEmailForUsername(string $username): string
    {
        return $username . self::TN_EMAIL_SUFFIX;
    }

    /**
     * The TN username behind a TN address, bare or per-group alias:
     * "tricia.hayes-g298@user.trashnothing.com" and
     * "tricia.hayes@user.trashnothing.com" both give "tricia.hayes".
     *
     * Only a -g<digits> immediately before the domain is stripped, because
     * usernames can contain hyphens ("bibiana-gomes-g4840" is "bibiana-gomes").
     * Lowercased, as usernames are compared without regard to case. Returns NULL
     * for anything that is not a TN address.
     */
    public static function tnUsernameFromEmail(string $email): ?string
    {
        if (!preg_match('/^(.+?)(?:-g\d+)?@user\.trashnothing\.com$/i', trim($email), $m)) {
            return NULL;
        }

        return strtolower($m[1]);
    }

    /**
     * The distinct TN usernames among this user's addresses. More than one is two members sharing
     * the account or one member who renamed, and the account alone cannot say which.
     *
     * @return list<string>
     */
    public function tnUsernames(): array
    {
        return $this->emails()->pluck('email')
            ->map(fn ($email) => self::tnUsernameFromEmail((string) $email))
            ->filter()
            ->unique()
            ->values()
            ->all();
    }

    /**
     * Take a TN address from the account holding it, because TN's id says it is this member's.
     * users_emails.email is unique, so it cannot be on both. Posts and chats already filed stay
     * where they are. moveTNAlias in iznik-server-go/user/partner.go does the same.
     *
     * The address may have moved or gone since the caller looked. It is taken from whoever holds it
     * now, or added when nobody does, so this member is never left without it.
     *
     * The account it is taken from may hold another TN id. TN's word on whose address it is still
     * stands, so it moves, but the log line says so: either TN has given the username to someone
     * else, or one of the ids is wrong, and the other member has lost an address TN gave them
     * before. It is that account's id that is read, not the one the caller checked. The move is
     * logged, not sent to Sentry: it is the rule working, and nobody has anything to do about it.
     */
    public function takeTnAddress(string $email, int $fromUserId): void
    {
        $row = UserEmail::where('email', $email)->first();
        if ($row === NULL) {
            Logger::info("TN address {$email} was no longer on user {$fromUserId}, so it was added to user {$this->id}");
            $this->addEmail($email);

            return;
        }

        if ((int) $row->userid === (int) $this->id) {
            return;
        }

        $fromUserId = (int) $row->userid;
        $fromTnId = (int) DB::table('users')->where('id', $fromUserId)->value('tnuserid');

        Logger::info("TN-SYNC-TRACE [WRITE] table=users_emails op=update where=userid={$fromUserId} set=userid={$this->id}");

        TransactionPolicy::atomic(function () use ($row, $fromUserId) {
            $wasPreferred = (bool) $row->preferred;

            $row->userid = $this->id;
            $row->preferred = UserEmail::where('userid', $this->id)->where('preferred', 1)->exists() ? 0 : 1;
            $row->save();

            // isTN() reads the preferred address, so the account it left must keep one.
            if ($wasPreferred) {
                $next = UserEmail::where('userid', $fromUserId)->orderBy('id')->first();
                if ($next !== NULL) {
                    $next->preferred = 1;
                    $next->save();
                }
            }
        }, 'TN address move: the address and the preferred flag of the account it left go together');

        Logger::info(self::tnAddressMoveReport($fromUserId, $fromTnId, (int) $this->id, (int) $this->tnuserid));
    }

    /**
     * The report of a moved TN address, flagging a move off an account that holds another TN id.
     * It names ids, never the address. tnAliasMoveReport in iznik-server-go/user/partner.go words
     * it the same.
     */
    private static function tnAddressMoveReport(int $from, int $fromTnId, int $to, int $toTnId): string
    {
        if ($fromTnId !== 0 && $fromTnId !== $toTnId) {
            return "TN address moved from user {$from}, which holds another TN user id ({$fromTnId}), to user {$to}"
                . " (TN user id {$toTnId}), the member Trash Nothing named: TN has given the username to someone"
                . ' else, or one of the ids is wrong';
        }

        return "TN address moved from user {$from} to user {$to}, the member Trash Nothing named";
    }

    /**
     * The member's TrashNothing address: the preferred email when it is one, otherwise the
     * newest. Most members hold several, one per group TN has mailed for them
     * ("tricia.hayes-g298@user.trashnothing.com"). NULL when they hold none.
     */
    public function tnAddress(): ?string
    {
        return $this->emails()
            ->where('email', 'LIKE', '%' . self::TN_EMAIL_SUFFIX)
            ->orderByDesc('preferred')
            ->orderByDesc('id')
            ->value('email');
    }

    /**
     * Check if user is a national moderator (Moderator, Support or Admin
     * systemrole). Freegle has one moderator pool, not one per community.
     */
    public function isModerator(): bool
    {
        return in_array($this->systemrole, [
            self::SYSTEMROLE_MODERATOR,
            self::SYSTEMROLE_SUPPORT,
            self::SYSTEMROLE_ADMIN,
        ], TRUE);
    }

    /**
     * Get user's last known location.
     */
    public function lastLocation(): BelongsTo
    {
        return $this->belongsTo(Location::class, 'lastlocation');
    }

    /**
     * Get user's first name for personalization.
     */
    public function getFirstNameAttribute(): ?string
    {
        return $this->attributes['firstname'] ?? NULL;
    }

    /**
     * Check if this user is from TrashNothing.
     * TN users have email addresses ending in @user.trashnothing.com
     */
    public function isTN(): bool
    {
        $email = $this->email_preferred;
        return $email && str_ends_with($email, self::TN_EMAIL_SUFFIX);
    }

    /**
     * Check if this user is a LoveJunk proxy account.
     * LJ users have the ljuserid column set.
     */
    public function isLJ(): bool
    {
        return ! empty($this->attributes['ljuserid']);
    }

    /**
     * Remove an email address from this user.
     */
    public function removeEmail(string $email, bool $dryRun = false): void
    {
        Logger::info("TN-SYNC-TRACE [WRITE] table=users_emails op=delete where=userid={$this->id},email={$email}");

        $row = UserEmail::where('userid', $this->id)
            ->where('email', $email)
            ->first();
        if (!$dryRun) {
            $row?->delete();
        }
    }

    /**
     * Canonical form of an email address for duplicate detection.
     * Mirrors User::canonMail() in the legacy V1 PHP implementation.
     */
    public static function canonMail(string $email): string
    {
        # Googlemail is Gmail really in US and UK.
        $email = str_replace('@googlemail.', '@gmail.', $email);
        $email = str_replace('@googlemail.co.uk', '@gmail.co.uk', $email);

        # Canonicalise TN addresses: strip a per-group -g<digits> suffix, and only that.
        # Usernames can contain hyphens and a bare username@ address has no suffix, so
        # stripping after the last hyphen would give "mary-jane@" the canon of another
        # member's "mary-g12@". Go's CanonicalizePartnerEmail strips the same suffix.
        if (preg_match('/^(.+)-g\d+(@user\.trashnothing\.com)$/i', $email, $matches)) {
            $email = $matches[1] . $matches[2];
        }

        # Remove plus addressing, which is sometimes used by spammers as a trick, except for Facebook where it
        # appears to be genuinely used for routing to distinct users.
        #
        # O2 puts a + at the start of an email address.  That would lead to us canonicalising all emails the same.
        if (substr($email, 0, 1) !== '+' && preg_match('/(.*)\+(.*)(@.*)/', $email, $matches) && strpos($email, '@proxymail.facebook.com') === FALSE) {
            $email = $matches[1] . $matches[3];
        }

        # Remove dots in LHS, which are ignored by gmail and can therefore be used to give the appearance of separate
        # emails.
        $p = strpos($email, '@');

        if ($p !== FALSE) {
            $lhs = substr($email, 0, $p);
            $rhs = substr($email, $p);

            if (stripos($rhs, '@gmail') !== FALSE || stripos($rhs, '@googlemail') !== FALSE) {
                $lhs = str_replace('.', '', $lhs);
            }

            # Remove dots from the RHS - saves a little space and is the format we have historically used.
            # Very unlikely to introduce ambiguity.
            $email = $lhs . str_replace('.', '', $rhs);
        }

        return $email;
    }

    public function addEmail(string $email, int $primary = 1, bool $changeprimary = TRUE, bool $dryRun = false): ?int
    {
        $email = trim($email);

        $groupDomain = config('freegle.group_domain');

        if (
            stripos($email, '-owner@yahoogroups.co') !== FALSE ||
            stripos($email, "-volunteers@{$groupDomain}") !== FALSE ||
            stripos($email, "-auto@{$groupDomain}") !== FALSE
        ) {
            # We don't allow people to add Yahoo owner addresses as the address of an individual user, or
            # the volunteer addresses.
            $rc = NULL;
        } else if (stripos($email, 'replyto-') !== FALSE || stripos($email, 'notify-') !== FALSE) {
            # This can happen because of dodgy email clients replying to the wrong place.  We don't want to end up
            # with this getting added to the user.
            $rc = NULL;
        } else {
            # If the email already exists in the table, then that's fine.  But we don't want to use INSERT IGNORE as
            # that scales badly for clusters.
            $canon = self::canonMail($email);

            $emails = UserEmail::select('id', 'preferred')
                ->where('userid', $this->id)
                ->where('email', $email)
                ->get();

            if ($emails->isEmpty()) {
                Logger::info("TN-SYNC-TRACE [WRITE] table=users_emails op=insert where=userid={$this->id}");
                if (!$dryRun) {
                    $newEmail = UserEmail::create([
                        'userid' => $this->id,
                        'email' => $email,
                        'preferred' => $primary,
                        'canon' => $canon,
                        'backwards' => strrev($canon),
                    ]);
                    $rc = $newEmail->id;
                } else {
                    $rc = true;
                }

                if ($rc && $primary) {
                    Logger::info("TN-SYNC-TRACE [WRITE] table=users_emails op=update where=userid={$this->id},id!={$rc} set=preferred=0");
                    # Make sure no other email is flagged as primary
                    UserEmail::where('userid', $this->id)
                        ->where('id', '!=', $rc)
                        ->where('preferred', '!=', 0)
                        ->get()
                        ->each(function ($other) use ($dryRun) {
                            $other->preferred = 0;
                            if (!$dryRun) {
                                $other->save();
                            }
                        });
                }
            } else {
                $rc = $emails[0]->id;

                if ($changeprimary && $primary != $emails[0]->preferred) {
                    Logger::info("TN-SYNC-TRACE [WRITE] table=users_emails op=update where=id={$rc} set=preferred={$primary}");
                    # Change in status.
                    $existing = UserEmail::find($rc);
                    if ($existing) {
                        $existing->preferred = $primary;
                        if (!$dryRun) {
                            $existing->save();
                        }
                    }
                }

                if ($primary) {
                    Logger::info("TN-SYNC-TRACE [WRITE] table=users_emails op=update where=userid={$this->id},id!={$rc} set=preferred=0");
                    # Make sure no other email is flagged as primary
                    UserEmail::where('userid', $this->id)
                        ->where('id', '!=', $rc)
                        ->where('preferred', '!=', 0)
                        ->get()
                        ->each(function ($other) use ($dryRun) {
                            $other->preferred = 0;
                            if (!$dryRun) {
                                $other->save();
                            }
                        });

                    # If we've set an email we might no longer be bouncing.
                    $this->unbounce($rc, $dryRun);
                }
            }
        }

        $this->assignUserToToDonation($email, $this->id, $dryRun);

        return $rc;
    }

    /**
     * Haven't ported over logging behavior, add that if needed later.
     */
    public function unbounce(int $emailid, bool $dryRun = false): void
    {
        if ($emailid) {
            Logger::info("TN-SYNC-TRACE [WRITE] table=bounces_emails op=update where=emailid={$emailid} set=reset=1");
            BounceEmail::where('emailid', $emailid)
                ->where('reset', '!=', 1)
                ->get()
                ->each(function ($bounce) use ($dryRun) {
                    $bounce->reset = 1;
                    if (!$dryRun) {
                        $bounce->save();
                    }
                });
        }

        Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$this->id} set=bouncing=0");
        if ($this->bouncing != 0) {
            $this->bouncing = 0;
            if (!$dryRun) {
                $this->save();
            }
        }
    }

    public function assignUserToToDonation(string $email, int $userid, bool $dryRun = false): void
    {
        $email = trim($email);

        if (strlen($email)) {
            # We might have donations made via PayPal using this email address which we can now link to this user.  Do
            # SELECT first to avoid this having to replicate in the cluster.
            $donations = UserDonation::where('Payer', $email)
                ->whereNull('userid')
                ->get();

            foreach ($donations as $donation) {
                // Check if user exists before updating to avoid foreign key constraint violations
                $userExists = User::where('id', $userid)->exists();
                if ($userExists) {
                    Logger::info("TN-SYNC-TRACE [WRITE] table=users_donations op=update where=id={$donation->id} set=userid={$userid}");
                    $donation->userid = $userid;
                    if (!$dryRun) {
                        $donation->save();
                    }
                }
            }
        }
    }

    /**
     * Whether this user wants "encouragement" mail: donation asks, gift-aid chase-ups
     * and re-engagement nudges.
     *
     * Backs the "Encouragement emails" toggle in Settings (users.settings.engagement) and
     * the `engagement` unsubscribe category. Absent means on, as for the other settings.
     */
    public function wantsEngagementMail(): bool
    {
        $settings = $this->settings ?? [];

        return ($settings['engagement'] ?? TRUE) !== FALSE;
    }

    /**
     * Whether we may ask this user to donate, on the site or by email.
     *
     * A donor can turn donation requests off in Settings (users.settings.nodonationasks),
     * and support can set it for them. Absent means we may ask. The opt-out lapses on
     * users.settings.nodonationasksuntil, which the API sets a year ahead when it is turned on.
     */
    public function wantsDonationAsks(): bool
    {
        return self::settingsAllowDonationAsks($this->settings);
    }

    /**
     * The same check for a raw users.settings value, for queries that do not load a model.
     */
    public static function settingsAllowDonationAsks(array|string|null $settings): bool
    {
        if (is_string($settings)) {
            $settings = json_decode($settings, TRUE);
        }

        if (empty($settings['nodonationasks'] ?? FALSE)) {
            return TRUE;
        }

        // An opt-out with no date predates the lapse; donations:lapse-optouts dates it.
        $until = $settings['nodonationasksuntil'] ?? NULL;
        if (!is_string($until) || $until === '') {
            return FALSE;
        }

        try {
            return \Carbon\Carbon::parse($until)->isPast();
        } catch (\Throwable) {
            return FALSE;
        }
    }

    /**
     * Check if a notification type is enabled for this user.
     *
     * @param string $type The notification type (email, emailmine, push)
     */
    public function notifsOn(string $type): bool
    {
        // emailmine is never honoured for TN or LJ proxy users. Their "real"
        // inbox is the partner's proxy address, so a self-copy is delivered
        // back to themselves and looks like someone else is sending their
        // own words at them.
        if ($type === self::NOTIFS_EMAIL_MINE && ($this->isTN() || $this->isLJ())) {
            return FALSE;
        }

        // Default values for notification types.
        $defaults = [
            'email' => TRUE,
            'emailmine' => FALSE,
            'push' => TRUE,
        ];

        $settings = $this->settings ?? [];
        $notifs = $settings['notifications'] ?? [];

        return isset($notifs[$type]) ? (bool) $notifs[$type] : ($defaults[$type] ?? TRUE);
    }

    /**
     * Notification type constants matching the legacy V1 PHP implementation.
     */
    public const NOTIFS_EMAIL = 'email';
    public const NOTIFS_EMAIL_MINE = 'emailmine';
    public const NOTIFS_PUSH = 'push';

    /**
     * Simple mail setting constants matching the legacy V1 PHP implementation.
     *
     * SIMPLE_MAIL_NONE: Completely disables all emails.
     * SIMPLE_MAIL_BASIC: Daily digest, chat replies only.
     * SIMPLE_MAIL_FULL: Immediate notifications, all email types.
     */
    public const SIMPLE_MAIL_NONE = 'None';
    public const SIMPLE_MAIL_BASIC = 'Basic';
    public const SIMPLE_MAIL_FULL = 'Full';

    /**
     * Get the user's simple mail setting.
     *
     * @return string|null One of SIMPLE_MAIL_* constants or null if not set
     */
    public function getSimpleMail(): ?string
    {
        $settings = $this->settings ?? [];
        return $settings['simplemail'] ?? null;
    }

    /**
     * Apply the same filters V1's User::sendOurMails() applies, as SQL clauses
     * suitable for joining onto bulk-mail queries (events digest, volunteering
     * digest, etc). Restricts to:
     *
     *   - not soft-deleted
     *   - lastaccess within USER_INACTIVE_DAYS (default 182)
     *   - simplemail (in users.settings JSON) != 'None'
     *   - $checkHoliday: onholidaytill is null or in the past
     *   - $checkBouncing: bouncing = 0
     *
     * Use as a `whereHas` predicate or chained after a `join('users', …)`.
     * The simplemail check uses JSON_UNQUOTE/JSON_EXTRACT so it filters at the
     * database without materialising every user row in PHP.
     *
     * IMPORTANT: requires the join to alias the users table as `users`
     * (or use the qualified column names). For ambiguous joins, scope each
     * filter explicitly with `users.<column>`.
     */
    public function scopeReceivingOurMails(
        Builder $query,
        bool $checkHoliday = TRUE,
        bool $checkBouncing = TRUE,
    ): Builder {
        $query
            ->whereNull('users.deleted')
            ->where('users.lastaccess', '>=', now()->subDays(self::USER_INACTIVE_DAYS))
            ->where(function (Builder $q) {
                // simplemail in settings JSON is either absent (default = TRUE)
                // or any value other than 'None'. Unlike the = true/false and = 0/1
                // JSON comparisons documented elsewhere, a plain != string comparison
                // against a JSON path renders identically via the builder's JSON dot
                // syntax (json_unquote(json_extract(...)) != ?) - verified against
                // absent-key, JSON null, NULL column, and boolean-value rows, all of
                // which agree with the previous whereRaw byte-for-byte.
                $q->whereJsonDoesntContainKey('users.settings->simplemail')
                    ->orWhere('users.settings->simplemail', '!=', self::SIMPLE_MAIL_NONE);
            });

        if ($checkHoliday) {
            $query->where(function (Builder $q) {
                $q->whereNull('users.onholidaytill')
                    ->orWhere('users.onholidaytill', '<', now());
            });
        }

        if ($checkBouncing) {
            $query->where('users.bouncing', 0);
        }

        return $query;
    }

    /**
     * Leave out TrashNothing members: stamped with a tnuserid, or with a TrashNothing address
     * as their preferred email. Same definition as isTrashNothingAccount() and Go's
     * user.TrashNothingSQL. Freegle's own mailings (the Stories newsletter, the engage mails,
     * Community News) are not for them. Requires `users` in
     * the query under that name.
     */
    public function scopeNotTrashNothing(Builder $query): Builder
    {
        return $query
            ->whereNull('users.tnuserid')
            ->whereNotExists(function ($q) {
                $q->select(DB::raw(1))
                    ->from('users_emails as tne')
                    ->whereColumn('tne.userid', 'users.id')
                    ->where('tne.preferred', 1)
                    ->where('tne.email', 'LIKE', '%' . self::TN_EMAIL_SUFFIX);
            });
    }

    /**
     * A TrashNothing member, by the same definition as scopeNotTrashNothing(). Unlike isTN(),
     * a tnuserid stamp counts even when the preferred email is not a TrashNothing address.
     */
    public function isTrashNothingAccount(): bool
    {
        return $this->tnuserid !== NULL || $this->isTN();
    }

    /** Support and Admin, who act for Freegle as a whole rather than for one community. */
    public function isSupportOrAdmin(): bool
    {
        return in_array($this->systemrole, [self::SYSTEMROLE_SUPPORT, self::SYSTEMROLE_ADMIN], TRUE);
    }

    /**
     * Determine if user wants digest emails based on their simplemail setting.
     * Falls back to checking per-group emailfrequency if simplemail is not set.
     *
     * @return bool True if user should receive digest emails
     */
    public function wantsDigestEmails(): bool
    {
        $simpleMail = $this->getSimpleMail();

        if ($simpleMail !== null) {
            // User has a simplemail preference.
            return $simpleMail !== self::SIMPLE_MAIL_NONE;
        }

        // Fall back to the user's email frequency setting.
        return $this->emailfrequency != 0;
    }

    /**
     * Whether we should send our mails to this user.
     *
     * Ported from the legacy V1 PHP User::sendOurMails().
     *
     * @param bool $checkHoliday Whether to check if user is on holiday
     * @param bool $checkBouncing Whether to check if user's email is bouncing
     * @return bool TRUE if this user should receive emails
     */
    public function sendOurMails(bool $checkHoliday = TRUE, bool $checkBouncing = TRUE): bool
    {
        if ($this->deleted) {
            return FALSE;
        }

        // We have two kinds of email settings - the top-level Simple one, and more detailed per group ones.
        // Where present the Simple one overrides the group ones, so check that first.
        $simpleMail = $this->getSimpleMail();
        if ($simpleMail === self::SIMPLE_MAIL_NONE) {
            return FALSE;
        }

        // We don't want to send emails to people who haven't been active for more than six months.  This improves
        // our spam reputation, by avoiding honeytraps.
        // This time is also present on the client in ModMember, and in Engage.
        $sendIt = FALSE;
        $lastaccess = $this->lastaccess;

        if ($lastaccess !== NULL && $lastaccess->timestamp >= (time() - self::USER_INACTIVE)) {
            $sendIt = TRUE;

            if ($sendIt && $checkHoliday) {
                // We might be on holiday.
                $hol = $this->onholidaytill;
                $till = $hol ? strtotime($hol) : 0;

                $sendIt = time() > $till;
            }

            if ($sendIt && $checkBouncing) {
                // And don't send if we're bouncing.
                $sendIt = !$this->bouncing;
            }
        }

        return $sendIt;
    }

    /**
     * Determine if user wants immediate notifications based on their simplemail setting.
     *
     * @return bool True if user should receive immediate notifications
     */
    public function wantsImmediateNotifications(): bool
    {
        $simpleMail = $this->getSimpleMail();

        if ($simpleMail !== null) {
            return $simpleMail === self::SIMPLE_MAIL_FULL;
        }

        // Fall back to the user's email frequency setting.
        return $this->emailfrequency === -1;
    }

    /**
     * Get user's latitude and longitude from their last location.
     *
     * @return array [lat, lng] or [null, null] if not available
     */
    /**
     * The point a member chose in their settings (settings.mylocation), as [lat, lng], or
     * null when there is none. Callers fall back to lastlocation.
     *
     * Always null for a Trash Nothing member (tnuserid set): TN is the master for their
     * location and tn:sync keeps lastlocation in step with it, while their mylocation is
     * stale V1 data from before the account was linked to TN.
     *
     * @return array{0: float, 1: float}|null
     */
    public static function chosenLatLng(mixed $settings, mixed $tnuserid): ?array
    {
        if ($tnuserid !== null) {
            return null;
        }

        if (is_string($settings)) {
            $settings = json_decode($settings, true);
        }

        $myloc = is_array($settings) ? ($settings['mylocation'] ?? null) : null;
        if (!is_array($myloc) || !isset($myloc['lat'], $myloc['lng'])) {
            return null;
        }

        return [(float) $myloc['lat'], (float) $myloc['lng']];
    }

    public function getLatLng(): array
    {
        $location = $this->lastLocation;
        if (!$location) {
            return [NULL, NULL];
        }

        // Locations have a geometry column with a POINT.
        if ($location->lat && $location->lng) {
            return [$location->lat, $location->lng];
        }

        return [NULL, NULL];
    }

    /**
     * Get job ads for this user based on their location.
     *
     * @return array ['jobs' => Collection, 'location' => string|null]
     */
    public function getJobAds(): array
    {
        [$lat, $lng] = $this->getLatLng();

        // Suppress job ads for recent donors, matching the website (recentDonor
        // in useMe.js / ADFREE_PERIOD in iznik-server-go): ad-free for 31 days
        // after a donation, 41 for External (bank-transfer) ones that arrive late.
        if (!$lat || !$lng || $this->isAdFree()) {
            return [
                'jobs' => collect(),
                'location' => NULL,
            ];
        }

        $jobs = Job::nearLocation($lat, $lng, 4);

        return [
            'jobs' => $jobs,
            'location' => NULL,  // Not currently used.
        ];
    }

    /**
     * True when the user is within their ad-free period after a donation,
     * mirroring iznik-server-go ADFREE_PERIOD (31 days) + ADFREE_GRACE_PERIOD
     * (10 extra days for External / bank-transfer donations).
     */
    public function isAdFree(): bool
    {
        $latest = DB::table('users_donations')
            ->where('userid', $this->id)
            ->orderByDesc('timestamp')
            ->first(['timestamp', 'type']);

        if (!$latest || !$latest->timestamp) {
            return false;
        }

        $days = ($latest->type === 'External') ? 41 : 31;

        return strtotime($latest->timestamp) > (time() - $days * 86400);
    }

    /**
     * Get the user's profile image URL.
     *
     * Profile images are stored in users_images table with the image ID used in the URL.
     * Format: https://{IMAGE_DOMAIN}/tuimg_{image_id}.jpg (thumbnail)
     *
     * @param bool $thumbnail Whether to get thumbnail (tuimg_) or full size (uimg_)
     * @return string|null The profile image URL or null if no profile image
     */
    public function getProfileImageUrl(bool $thumbnail = TRUE): ?string
    {
        // Users can turn off "use profile picture" (settings.useprofile), which the
        // website honours by showing a generated avatar instead.  Emails must honour
        // it too — the stored image is often harvested from their Google/Gravatar
        // account, which an anonymous user never chose to publish.  Deleted users'
        // profiles are suppressed as well, matching iznik-server-go.
        $settings = $this->settings ?? [];
        if (!($settings['useprofile'] ?? TRUE) || $this->deleted) {
            return NULL;
        }

        // Find the user's profile image, preferring the default one.
        $profileImage = $this->profileImagePreloaded
            ? $this->preloadedProfileImage
            : UserImage::where('userid', $this->id)
                ->orderByDesc('default')
                ->orderBy('id')
                ->first(['id', 'url']);

        if (!$profileImage) {
            return NULL;
        }

        // If there's an external URL, use it directly.
        if (!empty($profileImage->url)) {
            return $profileImage->url;
        }

        // Build URL from image domain.
        $imagesDomain = config('freegle.images.domain', 'https://images.ilovefreegle.org');
        $prefix = $thumbnail ? 'tuimg_' : 'uimg_';

        return "{$imagesDomain}/{$prefix}{$profileImage->id}.jpg";
    }

    /**
     * The row preloadProfileImages() found for getProfileImageUrl(), null when it found
     * none. Read only when $profileImagePreloaded is set. Not attributes: never persisted.
     */
    protected ?object $preloadedProfileImage = null;

    protected bool $profileImagePreloaded = false;

    /**
     * Look up the profile image of every user given in one query, so a mail that shows many
     * posters' avatars does not ask once per poster. getProfileImageUrl() then answers from
     * the row found here, chosen the same way: the default image first, then the lowest id.
     * Users already preloaded are skipped.
     *
     * @param iterable<User|null> $users
     */
    public static function preloadProfileImages(iterable $users): void
    {
        $pending = [];
        foreach ($users as $user) {
            if ($user instanceof self && $user->id && !$user->profileImagePreloaded) {
                $pending[(int) $user->id][] = $user;
            }
        }

        if ($pending === []) {
            return;
        }

        $ids = array_keys($pending);
        // keep-raw: a window function picks one row per user; the builder cannot express it.
        $rows = DB::select(
            'SELECT id, url, userid FROM (
                SELECT id, url, userid,
                       ROW_NUMBER() OVER (PARTITION BY userid ORDER BY `default` DESC, id ASC) AS rn
                  FROM users_images
                 WHERE userid IN (' . implode(',', array_fill(0, count($ids), '?')) . ')
             ) ranked WHERE rn = 1',
            $ids
        );

        $first = [];
        foreach ($rows as $row) {
            $first[(int) $row->userid] = $row;
        }

        foreach ($pending as $userid => $models) {
            foreach ($models as $model) {
                $model->preloadedProfileImage = $first[$userid] ?? null;
                $model->profileImagePreloaded = true;
            }
        }
    }

    /**
     * Login type for one-click unsubscribe links.
     */
    public const LOGIN_LINK = 'Link';

    /**
     * Memo for getUserKey(). Not an attribute — must never be persisted.
     */
    protected ?string $cachedUserKey = null;

    /**
     * Get user's key for one-click unsubscribe/login links.
     * Creates one if it doesn't exist.
     *
     * @return string The user key
     */
    public function getUserKey(): string
    {
        // Memoised on the instance: an email can want the key more than once
        // (the unsubscribe footer and now the donate link), and the key never
        // changes within the life of one model. Instance-scoped rather than
        // static so a long-running digest worker doesn't accumulate keys for
        // every user it has ever rendered.
        if ($this->cachedUserKey !== null) {
            return $this->cachedUserKey;
        }

        // Delegates to LoginLinkService so there is exactly one implementation of
        // get-or-create: this used to be a second copy, which both drifted (it never
        // set uid) and raced the service's copy on the (userid, type) unique key.
        return $this->cachedUserKey = app(\App\Services\LoginLinkService::class)
            ->getOrCreateKey((int) $this->id);
    }

    /**
     * Build an auto-login link, mirroring the legacy V1 PHP User::loginLink($auto=TRUE).
     *
     * Produces `https://{userSite}{url}?u={id}&k={key}&src={src}` using the same
     * users_logins (type='Link') 32-char key the Go API validates for ?u=&k= links.
     *
     * @param  string  $url   Path on the user site (may already contain a query string).
     * @param  string|null  $src  Optional source tag (V1 src= param).
     * @param  bool  $auto  When true (default) include the login key for passwordless login.
     */
    public function loginLink(string $url = '/', ?string $src = NULL, bool $auto = TRUE): string
    {
        $userSite = rtrim(config('freegle.sites.user', 'https://www.ilovefreegle.org'), '/');
        $sep = str_contains($url, '?') ? '&' : '?';

        $query = 'u=' . $this->id;
        if ($auto) {
            $query .= '&k=' . $this->getUserKey();
        }
        if ($src) {
            $query .= '&src=' . $src;
        }

        return $userSite . $url . $sep . $query;
    }

    /**
     * The account-level unsubscribe link used in email bodies: it lands on the page that
     * offers leaving communities and deleting the account.
     *
     * This is NOT what goes in the List-Unsubscribe header - that is built by
     * MjmlMailable::addListUnsubscribeHeaders() and turns off one category of email
     * rather than removing the account. See docs/developers/reference/unsubscribe.md.
     *
     * @return string The unsubscribe URL
     */
    public function listUnsubscribeUrl(): string
    {
        $key = $this->getUserKey();
        $userSite = config('freegle.sites.user', 'https://www.ilovefreegle.org');

        return "{$userSite}/one-click-unsubscribe/{$this->id}/{$key}";
    }

    /**
     * Generate the marketing opt-out URL for marketing/non-essential admin emails.
     *
     * Uses the same getUserKey() mechanism as unsubscribe for authentication.
     *
     * @return string The marketing opt-out URL
     */
    public function marketingOptOutUrl(): string
    {
        $key = $this->getUserKey();
        $userSite = config('freegle.sites.user', 'https://www.ilovefreegle.org');

        return "{$userSite}/marketing-optout?u={$this->id}&k={$key}";
    }

    /**
     * Check if this user allows merging.
     * Users can set canmerge=false in their settings to prevent being merged.
     */
    public function canMerge(): bool
    {
        $settings = $this->settings ?? [];
        return $settings['canmerge'] ?? TRUE;
    }

    /**
     * Return the highest system role between two roles.
     * Order: Admin > Support > Moderator > User
     */
    public static function systemRoleMax(string $role1, string $role2): string
    {
        $role = self::SYSTEMROLE_USER;

        if ($role1 === self::SYSTEMROLE_MODERATOR || $role2 === self::SYSTEMROLE_MODERATOR) {
            $role = self::SYSTEMROLE_MODERATOR;
        }

        if ($role1 === self::SYSTEMROLE_SUPPORT || $role2 === self::SYSTEMROLE_SUPPORT) {
            $role = self::SYSTEMROLE_SUPPORT;
        }

        if ($role1 === self::SYSTEMROLE_ADMIN || $role2 === self::SYSTEMROLE_ADMIN) {
            $role = self::SYSTEMROLE_ADMIN;
        }

        return $role;
    }

    /** How a merge refusal names an account's TN id. */
    private static function tnIdDetail(self $user): string
    {
        return $user->tnuserid ? "tnuserid {$user->tnuserid}" : 'no tnuserid';
    }

    /**
     * Merge two user accounts, consolidating $id2 into $id1.
     *
     * Merges emails, chat rooms, user attributes, logs, gift aid, and 40+ foreign key tables.
     * The secondary user ($id2) is deleted after a successful merge.
     *
     * Ported from the legacy V1 PHP User::merge().
     *
     * @param int $id1 The user ID to keep (merge target)
     * @param int $id2 The user ID to absorb and delete
     * @param string $reason Human-readable reason for the merge
     * @param bool $forceMerge If TRUE, bypass canMerge() checks. A TrashNothing account, or two
     *                         TN usernames, are refused whatever this says
     * @param int|null $byUserId The user performing the merge (for logging)
     * @return bool TRUE on success, FALSE on failure or if merge is blocked
     */
    public static function merge(int $id1, int $id2, string $reason, bool $forceMerge = FALSE, ?int $byUserId = NULL, bool $dryRun = false): bool
    {
        Logger::info("Merge {$id2} into {$id1}, {$reason}");

        if ($id1 === $id2) {
            return FALSE;
        }

        $u1 = self::find($id1);
        $u2 = self::find($id2);

        if (!$u1 || !$u2) {
            return FALSE;
        }

        if (!$forceMerge && (!$u1->canMerge() || !$u2->canMerge())) {
            return FALSE;
        }

        // TrashNothing accounts are never merged, with each other or with a Freegle account
        // (.claude/rules/conventions.md), and forcing does not change that. Only a TN id says who a
        // TN member is, and the merge below keeps id1 and deletes id2 with whatever it held.
        // MergeUsersTx in iznik-server-go refuses the same. Reported, because a caller asking for
        // this at all means something upstream decided a TN account is somebody else's too.
        if ($u1->isTrashNothingAccount() || $u2->isTrashNothingAccount()) {
            report(new TnUserIdMergeConflict('Refused merge of a Trash Nothing account: '
                . "user {$id2} (" . self::tnIdDetail($u2) . ") into user {$id1} (" . self::tnIdDetail($u1) . "), reason: {$reason}"));

            return FALSE;
        }

        // Neither is a TrashNothing account, but either can still hold a TN address that is not its
        // preferred one. Two different usernames may be two members, and nothing here can prove they
        // are one who renamed. MergeUsersTx in iznik-server-go refuses the same.
        if (count(array_unique([...$u1->tnUsernames(), ...$u2->tnUsernames()])) > 1) {
            report(new TnUserIdMergeConflict("Refused merge of two TN usernames: user {$id2} into user {$id1}, reason: {$reason}"));

            return FALSE;
        }

        try {

            # We want to merge two users.  At present we just merge the comments, emails and logs; we don't try to
            # merge any conflicting settings.
            #
            # Both users might have membership of the same group, including at different levels.
            #
            # A useful query to find foreign key references is of this form:
            #
            # USE information_schema; SELECT * FROM KEY_COLUMN_USAGE WHERE TABLE_SCHEMA = 'iznik' AND REFERENCED_TABLE_NAME = 'users';
            #
            # We avoid too much use of quoting in preQuery/preExec because quoted numbers can't use a numeric index and therefore
            # perform slowly.

            DB::beginTransaction();

            // --- Merge emails ---
            // Both might have a primary (preferred) address; id1 wins.
            $primary = NULL;
            $foundPrim = FALSE;

            $id2PrimaryEmail = UserEmail::where('userid', $id2)
                ->where('preferred', 1)
                ->first();

            if ($id2PrimaryEmail) {
                $primary = $id2PrimaryEmail->id;
                $foundPrim = TRUE;
            }

            $id1PrimaryEmail = UserEmail::where('userid', $id1)
                ->where('preferred', 1)
                ->first();

            if ($id1PrimaryEmail) {
                $primary = $id1PrimaryEmail->id;
                $foundPrim = TRUE;
            }

            if (!$foundPrim) {
                // No primary — use whatever getEmailPreferred would choose for id1.
                $preferredEmail = $u1->email_preferred;
                if ($preferredEmail) {
                    $emailRow = UserEmail::where('email', $preferredEmail)
                        ->first();
                    if ($emailRow) {
                        $primary = $emailRow->id;
                    }
                }
            }

            // Move all id2 emails to id1, clearing preferred.
            Logger::info("TN-SYNC-TRACE [WRITE] table=users_emails op=update where=userid={$id2} set=userid={$id1},preferred=0");
            UserEmail::where('userid', $id2)->get()->each(function ($emailRow) use ($id1, $dryRun) {
                $emailRow->userid = $id1;
                $emailRow->preferred = 0;
                if (!$dryRun) {
                    $emailRow->save();
                }
            });

            if ($primary) {
                Logger::info("TN-SYNC-TRACE [WRITE] table=users_emails op=update where=id={$primary} set=preferred=1");
                $primaryRow = UserEmail::find($primary);
                if ($primaryRow) {
                    $primaryRow->preferred = 1;
                    if (!$dryRun) {
                        $primaryRow->save();
                    }
                }
            }

            // Merge other foreign keys where success is less important.  For some of these there might already
            // be entries, so we do an IGNORE.
            EloquentUtils::reparentRow(LocationExcluded::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(ChatRoster::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserSession::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(SpamUser::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(SpamUser::class, 'byuserid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserAddress::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRow(UserComment::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRow(UserComment::class, 'byuserid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserDonation::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserImage::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserInvitation::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRow(UserLogin::class, 'userid', $id2, $id1, $dryRun);
            // Update Native login uid to match new userid.
            Logger::info("TN-SYNC-TRACE [WRITE] table=users_logins op=update where=userid={$id1},type=" . self::LOGIN_NATIVE . " set=uid={$id1}");
            UserLogin::where('userid', $id1)
                ->where('type', self::LOGIN_NATIVE)
                ->where('uid', '!=', (string) $id1)
                ->get()
                ->each(function ($nativeLogin) use ($id1, $dryRun) {
                    try {
                        $nativeLogin->uid = (string) $id1;
                        if (!$dryRun) {
                            $nativeLogin->save();
                        }
                    } catch (QueryException $e) {
                        Logger::warning("Native login uid update conflict for {$nativeLogin->getKey()}: " . $e->getMessage());
                    }
                });
            EloquentUtils::reparentRowIgnore(UserNearby::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(Notification::class, 'fromuser', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(Notification::class, 'touser', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserNudge::class, 'fromuser', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserNudge::class, 'touser', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserPushNotification::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserRequest::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserRequest::class, 'completedby', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserSearch::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(Newsfeed::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(MessageReneged::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserStory::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserStoryLike::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserStoryRequested::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserThanks::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(ModNotif::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(TeamMember::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserAboutMe::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(Rating::class, 'rater', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(Rating::class, 'ratee', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(UserReplyTime::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(MessagePromise::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(MessageBy::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(Tryst::class, 'user1', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(Tryst::class, 'user2', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(IsochroneUser::class, 'userid', $id2, $id1, $dryRun);
            EloquentUtils::reparentRowIgnore(Microaction::class, 'userid', $id2, $id1, $dryRun);
            // The record of which experiment arm a send used. A merge must not depend on an analytics
            // table, so a table that has not been created yet is skipped. A row that clashes with one the
            // surviving account already has stays where it is.
            if (UxExperimentExposure::tableExists()) {
                EloquentUtils::reparentRowIgnore(UxExperimentExposure::class, 'userid', $id2, $id1, $dryRun);
            }

            // --- Handle bans (keep the earliest ban; carry it over if id1 isn't banned) ---
            if ($u2->banned && (!$u1->banned || $u2->banned < $u1->banned)) {
                $u1->banned = $u2->banned;
                $u1->bannedby = $u2->bannedby;
                Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$id1} set=banned={$u2->banned},bannedby=" . ($u2->bannedby ?? 'NULL'));
                if (!$dryRun) {
                    $u1->save();
                }
            }

            // --- Handle posting status: a restriction on the absorbed account is not lost ---
            // PROHIBITED beats MODERATED, which beats anything else.
            $restriction = fn (?string $s) => match ($s) {
                'PROHIBITED' => 2,
                'MODERATED' => 1,
                default => 0,
            };
            if ($restriction($u2->postingstatus) > $restriction($u1->postingstatus)) {
                $u1->postingstatus = $u2->postingstatus;
                if (!$dryRun) {
                    $u1->save();
                }
            }

            // --- Merge chat rooms ---
            $rooms = ChatRoom::where(function ($q) use ($id2) {
                $q->where('user1', $id2)->orWhere('user2', $id2);
            })
                ->whereIn('chattype', [ChatRoom::TYPE_USER2MOD, ChatRoom::TYPE_USER2USER])
                ->get();

            foreach ($rooms as $room) {
                $existing = NULL;

                if ($room->chattype === ChatRoom::TYPE_USER2MOD) {
                    $existing = ChatRoom::where('user1', $id1)
                        ->where('chattype', ChatRoom::TYPE_USER2MOD)
                        ->first();
                } elseif ($room->chattype === ChatRoom::TYPE_USER2USER) {
                    $other = ($room->user1 == $id2) ? $room->user2 : $room->user1;
                    $existing = ChatRoom::where(function ($q) use ($id1, $other) {
                        $q->where(function ($q2) use ($id1, $other) {
                            $q2->where('user1', $id1)->where('user2', $other);
                        })->orWhere(function ($q2) use ($id1, $other) {
                            $q2->where('user2', $id1)->where('user1', $other);
                        });
                    })
                        ->first();
                }

                if ($existing) {
                    // Room already exists for id1 — move messages into it.
                    Logger::info("TN-SYNC-TRACE [WRITE] table=chat_messages op=update where=chatid={$room->id} set=chatid={$existing->id}");
                    ChatMessage::where('chatid', $room->id)->get()->each(function ($chatMessage) use ($existing, $dryRun) {
                        $chatMessage->chatid = $existing->id;
                        if (!$dryRun) {
                            $chatMessage->save();
                        }
                    });

                    // Keep the latest message timestamp.
                    Logger::info("TN-SYNC-TRACE [WRITE] table=chat_rooms op=update where=id={$existing->id} set=latestmessage=" . (is_string($room->latestmessage) && strlen($room->latestmessage) > 50 ? ('len=' . strlen($room->latestmessage)) : $room->latestmessage));
                    if ($room->latestmessage && (!$existing->latestmessage || $room->latestmessage > $existing->latestmessage)) {
                        $existing->latestmessage = $room->latestmessage;
                        if (!$dryRun) {
                            $existing->save();
                        }
                    }
                } else {
                    // No existing room — just reassign user reference.
                    $col = ($room->user1 == $id2) ? 'user1' : 'user2';
                    $room->$col = $id1;
                    Logger::info("TN-SYNC-TRACE [WRITE] table=chat_rooms op=update where=id={$room->id} set={$col}={$id1}");
                    if (!$dryRun) {
                        $room->save();
                    }
                }
            }

            // Move all remaining chat messages from id2.
            EloquentUtils::reparentRow(ChatMessage::class, 'userid', $id2, $id1, $dryRun);

            // --- Merge user attributes (keep non-NULL from id2 if id1 is NULL) ---
            // Refresh models after membership changes.
            $u1->refresh();
            $u2->refresh();

            foreach (['fullname', 'firstname', 'lastname', 'yahooid'] as $att) {
                $id2Value = $u2->$att;

                // Skip early continue during dry run to get identical logs as tn_sync.
                if (!$dryRun) {
                    if ($id2Value === NULL) {
                        continue;
                    }
                }

                // Clear id2's attribute first (unique key safety for yahooid).
                $u2->$att = NULL;
                Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$id2} set={$att}=NULL");
                if (!$dryRun) {
                    $u2->save();
                }

                // Don't overwrite a name with FBUser or a -owner address.
                $isDodgyName = $att === 'fullname'
                    && (stripos($id2Value, 'fbuser') !== FALSE || stripos($id2Value, '-owner') !== FALSE);

                if ($u1->$att === NULL && !$isDodgyName) {
                    $u1->$att = $id2Value;
                    Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=" . ($att !== 'fullname' ? "id={$id1},{$att}=NULL" : "id={$id1}") . " set={$att}=" . (is_string($id2Value) && strlen($id2Value) > 50 ? ('len=' . strlen($id2Value)) : $id2Value));
                    if (!$dryRun) {
                        $u1->save();
                    }
                }

                $u1->refresh();
            }

            // --- Merge logs ---
            EloquentUtils::reparentRow(Log::class, 'user', $id2, $id1, $dryRun);
            EloquentUtils::reparentRow(Log::class, 'byuser', $id2, $id1, $dryRun);

            // --- Merge messages ---
            EloquentUtils::reparentRow(Message::class, 'fromuser', $id2, $id1, $dryRun);

            // --- Merge history ---
            EloquentUtils::reparentRow(MessageHistory::class, 'fromuser', $id2, $id1, $dryRun);

            // --- Merge system role (take highest) ---
            $u1->refresh();
            $u2->refresh();

            $mergedSystemRole = self::systemRoleMax($u1->systemrole, $u2->systemrole);
            $u1->systemrole = $mergedSystemRole;
            Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$id1} set=systemrole={$mergedSystemRole}");
            if (!$dryRun) {
                $u1->save();
            }

            // --- Merge added date (keep oldest) ---
            $earlierAdded = ($u1->added < $u2->added) ? $u1->added : $u2->added;
            $u1->added = $earlierAdded;
            Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$id1} set=added={$earlierAdded}");
            $u1->lastupdated = now();
            Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$id1} set=lastupdated=NOW()");
            if (!$dryRun) {
                $u1->save();
            }

            // tnuserid never moves: an account holding one is a TrashNothing account, refused above.

            // --- Merge gift aid (keep most favourable declaration) ---
            $giftAids = GiftAid::whereIn('userid', [$id1, $id2])
                ->orderBy('id')
                ->get();

            if ($giftAids->isNotEmpty()) {
                $weights = [
                    self::GIFTAID_PERIOD_PAST_4_YEARS_AND_FUTURE => 0,
                    self::GIFTAID_PERIOD_SINCE => 1,
                    self::GIFTAID_PERIOD_FUTURE => 2,
                    self::GIFTAID_PERIOD_THIS => 3,
                    self::GIFTAID_PERIOD_DECLINED => 4,
                ];

                $best = NULL;
                foreach ($giftAids as $giftAid) {
                    $weight = $weights[$giftAid->period] ?? 999;
                    $bestWeight = $best ? ($weights[$best->period] ?? 999) : 999;

                    if ($best === NULL || $weight < $bestWeight) {
                        $best = $giftAid;
                    }
                }

                // Delete all except the best.
                foreach ($giftAids as $giftAid) {
                    if ($giftAid->id !== $best->id) {
                        Logger::info("TN-SYNC-TRACE [WRITE] table=giftaid op=delete where=id={$giftAid->id}");
                        if (!$dryRun) {
                            $giftAid->delete();
                        }
                    }
                }

                // Assign the best to id1.
                Logger::info("TN-SYNC-TRACE [WRITE] table=giftaid op=update where=id={$best->id} set=userid={$id1}");
                if ($best->userid !== $id1) {
                    $best->userid = $id1;
                    if (!$dryRun) {
                        $best->save();
                    }
                }
            }

            // --- Log the merge (before deleting id2) ---
            $mergeText = "Merged {$id2} into {$id1} ({$reason})";

            $logId2 = new Log();
            $logId2->timestamp = now();
            $logId2->type = 'User';
            $logId2->subtype = 'Merged';
            $logId2->user = $id2;
            $logId2->byuser = $byUserId;
            $logId2->text = $mergeText;
            Logger::info("TN-SYNC-TRACE [WRITE] table=logs op=insert set=type=User,subtype=Merged,user={$id2},byuser=" . ($byUserId ?? 'NULL') . ",text=len=" . strlen($mergeText));
            if (!$dryRun) {
                $logId2->save();
            }

            $logId1 = new Log();
            $logId1->timestamp = now();
            $logId1->type = 'User';
            $logId1->subtype = 'Merged';
            $logId1->user = $id1;
            $logId1->byuser = $byUserId;
            $logId1->text = $mergeText;
            Logger::info("TN-SYNC-TRACE [WRITE] table=logs op=insert set=type=User,subtype=Merged,user={$id1},byuser=" . ($byUserId ?? 'NULL') . ",text=len=" . strlen($mergeText));
            if (!$dryRun) {
                $logId1->save();
            }

            DB::commit();
        } catch (\Exception $e) {
            DB::rollBack();
            Logger::error("Merge exception: " . $e->getMessage());
            return FALSE;
        }

        # Finally, delete id2.  We used to this inside the transaction, but the result was that
        # fromuser sometimes got set to NULL on messages owned by id2, despite them having been set to
        # id1 earlier on.  Either we're dumb, or there's a subtle interaction between transactions,
        # foreign keys and Percona clusters.  This is safer and proves to be more reliable.
        #
        # Make sure we don't pick up an old cached version, as we've just changed it quite a bit.
        try {
            Logger::info("Merged {$id1} < {$id2}, {$reason}");
            Logger::info("TN-SYNC-TRACE [WRITE] table=users op=delete where=id={$id2}");
            if (!$dryRun) {
                User::find($id2)?->delete();
            }
        } catch (\Exception $e) {
            Logger::error("Failed to delete merged user {$id2}: " . $e->getMessage());
            // The merge itself succeeded — the user data is consolidated in id1.
            // A dangling id2 row is less harmful than rolling back the entire merge.
        }

        return TRUE;
    }

    /**
     * Wipe a user of personal data for the GDPR right to be forgotten.
     *
     * The user record itself is retained (marked as forgotten) so that message
     * statistics remain accurate.  All identifiable content is removed:
     * - Name, settings and Yahoo ID cleared
     * - External email addresses deleted (internal Freegle addresses kept)
     * - All login credentials deleted
     * - Message content cleared; messages without an outcome are withdrawn
     * - Chat message content cleared
     * - Community events, volunteering, newsfeed posts, stories, searches,
     *   about-me entries and ratings deleted
     * - Postal addresses and profile images deleted
     * - Message promises deleted
     * - Sessions deleted
     * - Deletion logged
     *
     * Ported from the legacy V1 PHP User::forget().
     *
     * @param string $reason Human-readable reason for the deletion (e.g. 'GDPR request')
     */
    public function forget(string $reason, bool $dryRun = false): void
    {
        // --- Clear personal attributes ---
        Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$this->id} set=firstname=NULL");
        $this->firstname = NULL;
        Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$this->id} set=lastname=NULL");
        $this->lastname = NULL;
        Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$this->id} set=fullname=Deleted User #{$this->id}");
        $this->fullname = 'Deleted User #' . $this->id;
        Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$this->id} set=settings=NULL");
        $this->settings = NULL;
        Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$this->id} set=yahooid=NULL");
        $this->yahooid = NULL;
        if (!$dryRun) {
            $this->save();
        }

        // --- Delete external emails (keep internal Freegle addresses) ---
        foreach ($this->emails()->get() as $email) {
            if (!self::isInternalEmail($email->email)) {
                Logger::info("TN-SYNC-TRACE [WRITE] table=users_emails op=delete where=userid={$this->id},email={$email->email}");
                $this->removeEmail($email->email, $dryRun);
            }
        }

        // --- Delete all login credentials ---
        Logger::info("TN-SYNC-TRACE [WRITE] table=users_logins op=delete where=userid={$this->id}");
        if (!$dryRun) {
            UserLogin::where('userid', $this->id)->get()->each->delete();
        }

        // --- Clear message content and withdraw messages without an outcome ---
        $msgIds = Message::where('fromuser', $this->id)
            ->whereIn('type', [Message::TYPE_OFFER, Message::TYPE_WANTED])
            ->pluck('id');

        foreach ($msgIds as $msgId) {
            // Update the field of the message
            $message = Message::find($msgId);
            $message->fromip = NULL;
            $message->message = NULL;
            $message->envelopefrom = NULL;
            $message->fromname = NULL;
            $message->fromaddr = NULL;
            $message->messageid = NULL;
            $message->textbody = NULL;
            $message->htmlbody = NULL;
            $message->deleted = now();
            Logger::info("TN-SYNC-TRACE [WRITE] table=messages op=update where=id={$msgId} set=fromip=NULL,message=NULL,envelopefrom=NULL,fromname=NULL,fromaddr=NULL,messageid=NULL,textbody=NULL,htmlbody=NULL,deleted=NOW()");
            if (!$dryRun) {
                $message->save();
            }

            // Clear any outcome comments that might contain personal data.
            foreach ($message->outcomes()->get() as $messageOutcome) {
                $messageOutcome->comments = NULL;
                Logger::info("TN-SYNC-TRACE [WRITE] table=messages_outcomes op=update where=msgid={$msgId} set=comments=NULL");
                if (!$dryRun) {
                    $messageOutcome->save();
                }
            }

            // Withdraw if no outcome has been recorded yet.
            if (!$message->hasOutcome()) {
                $message->withdraw('Withdrawn on user unsubscribe', NULL, NULL, $dryRun);
            }
        }

        // --- Clear chat message content ---
        foreach ($this->chatMessages()->get() as $chatMessage) {
            $chatMessage->message = NULL;
            Logger::info("TN-SYNC-TRACE [WRITE] table=chat_messages op=update where=id={$chatMessage->id} set=message=NULL");
            if (!$dryRun) {
                $chatMessage->save();
            }
        }

        // --- Delete user-generated content ---
        Logger::info("TN-SYNC-TRACE [WRITE] table=communityevents op=delete where=userid={$this->id}");
        if (!$dryRun) {
            CommunityEvent::where('userid', $this->id)->get()->each->delete();
        }
        Logger::info("TN-SYNC-TRACE [WRITE] table=volunteering op=delete where=userid={$this->id}");
        if (!$dryRun) {
            Volunteering::where('userid', $this->id)->get()->each->delete();
        }
        Logger::info("TN-SYNC-TRACE [WRITE] table=newsfeed op=delete where=userid={$this->id}");
        if (!$dryRun) {
            Newsfeed::where('userid', $this->id)->get()->each->delete();
        }
        Logger::info("TN-SYNC-TRACE [WRITE] table=users_stories op=delete where=userid={$this->id}");
        if (!$dryRun) {
            UserStory::where('userid', $this->id)->get()->each->delete();
        }
        Logger::info("TN-SYNC-TRACE [WRITE] table=users_searches op=delete where=userid={$this->id}");
        if (!$dryRun) {
            UserSearch::where('userid', $this->id)->get()->each->delete();
        }
        Logger::info("TN-SYNC-TRACE [WRITE] table=users_aboutme op=delete where=userid={$this->id}");
        if (!$dryRun) {
            UserAboutMe::where('userid', $this->id)->get()->each->delete();
        }
        Logger::info("TN-SYNC-TRACE [WRITE] table=ratings op=delete where=rater={$this->id}");
        if (!$dryRun) {
            Rating::where('rater', $this->id)->get()->each->delete();
        }
        Logger::info("TN-SYNC-TRACE [WRITE] table=ratings op=delete where=ratee={$this->id}");
        if (!$dryRun) {
            Rating::where('ratee', $this->id)->get()->each->delete();
        }

        // --- Delete postal addresses and profile images ---
        Logger::info("TN-SYNC-TRACE [WRITE] table=users_addresses op=delete where=userid={$this->id}");
        if (!$dryRun) {
            UserAddress::where('userid', $this->id)->get()->each->delete();
        }
        Logger::info("TN-SYNC-TRACE [WRITE] table=users_images op=delete where=userid={$this->id}");
        if (!$dryRun) {
            UserImage::where('userid', $this->id)->get()->each->delete();
        }

        // --- Delete message promises ---
        Logger::info("TN-SYNC-TRACE [WRITE] table=messages_promises op=delete where=userid={$this->id}");
        if (!$dryRun) {
            MessagePromise::where('userid', $this->id)->get()->each->delete();
        }

        // --- Delete the posts they marked "I'm interested" in ---
        Logger::info("TN-SYNC-TRACE [WRITE] table=messages_interested op=delete where=userid={$this->id}");
        if (!$dryRun) {
            MessageInterested::where('userid', $this->id)->delete();
        }

        // --- Delete experiment exposures (skipped while the table does not exist) ---
        Logger::info("TN-SYNC-TRACE [WRITE] table=ux_experiment_exposures op=delete where=userid={$this->id}");
        if (!$dryRun && UxExperimentExposure::tableExists()) {
            UxExperimentExposure::where('userid', $this->id)->delete();
        }

        // --- Mark user as forgotten ---
        $this->forgotten = now();
        $this->tnuserid = NULL;
        Logger::info("TN-SYNC-TRACE [WRITE] table=users op=update where=id={$this->id} set=forgotten=NOW(),tnuserid=NULL");
        if (!$dryRun) {
            $this->save();
        }

        // --- Delete sessions ---
        Logger::info("TN-SYNC-TRACE [WRITE] table=sessions op=delete where=userid={$this->id}");
        if (!$dryRun) {
            UserSession::where('userid', $this->id)->get()->each->delete();
        }

        // --- Log the deletion ---
        $log = new Log();
        $log->timestamp = now();
        $log->type = 'User';
        $log->subtype = 'Deleted';
        $log->user = $this->id;
        $log->text = $reason;
        Logger::info("TN-SYNC-TRACE [WRITE] table=logs op=insert set=type=User,subtype=Deleted,user={$this->id},text=len=" . strlen($reason));
        if (!$dryRun) {
            $log->save();
        }

        // --- Tell partners, who mirror our users and can only find out by polling ---
        Logger::info("TN-SYNC-TRACE [WRITE] table=users_deletions op=insert set=userid={$this->id},type=Forgotten");
        if (!$dryRun) {
            UserDeletion::record($this->id, UserDeletion::TYPE_FORGOTTEN, $reason);
        }
    }
}
