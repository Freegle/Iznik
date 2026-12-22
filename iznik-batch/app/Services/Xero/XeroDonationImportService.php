<?php

namespace App\Services\Xero;

use App\Models\GiftAid;
use App\Models\User;
use App\Models\UserDonation;
use App\Models\XeroBankTransaction;
use App\Services\ConfigTableStore;
use App\Services\DonationUserIdBackfillService;
use Carbon\Carbon;
use Carbon\CarbonInterface;
use Illuminate\Database\QueryException;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Str;

/**
 * Pulls donations from Freegle's Xero into users_donations.
 *
 * A received bank transaction counts as a donation by the amount on its lines coded
 * to a donation account (XERO_DONATION_ACCOUNT_CODES). Each one gets a row in
 * xero_bank_transactions saying what became of it. It is matched to a member by:
 *
 * 1. its Xero contact, when earlier gifts from that contact were all matched to
 *    one member (by this import or by a person with xero:link); then
 * 2. the contact's email address, the same way the PayPal and Stripe handlers match.
 *
 * A gift already recorded (keyed in by hand, or recorded from a Xero transaction
 * that was since voided and entered again) for the same member and amount, close
 * in date, is linked rather than recorded again; that is checked again just before
 * anything is written. CAF-tagged gifts are never recorded: Gift Aid on them is
 * claimed by the Charities Aid Foundation. With XERO_WRITE_DONATIONS off, which is
 * the default, the rows are written and users_donations is not touched.
 *
 * Only transactions the treasurer has reconciled count. One entered by hand and not
 * yet reconciled is left alone, and read again every day until it is.
 */
class XeroDonationImportService
{
    // Where the last run got to, as the newest UpdatedDateUTC it saw.
    public const SINCE_KEY = 'xero.donations_modified_since';

    // Re-read this much before the last change seen, so a transaction updated in
    // the same second as the high-water mark is never skipped. Rows are keyed on
    // Xero's id, so reading one twice changes nothing.
    private const OVERLAP_MINUTES = 60;

    private const LIVE_STATUSES = ['AUTHORISED'];

    // users_donations holds pounds and has nowhere to say otherwise.
    private const CURRENCY = 'GBP';

    // Outcomes that hold a users_donations row.
    private const HOLDS_DONATION = [XeroBankTransaction::RECORDED, XeroBankTransaction::ALREADY_RECORDED];

    /** @var array<int, true> donations claimed by rows considered in this run, saved or not */
    private array $claimed = [];

    /** @var string[] what a person has to look at, reported when the run ends */
    private array $problems = [];

    public function __construct(
        private readonly XeroClient $client,
        private readonly ConfigTableStore $config,
        private readonly DonationUserIdBackfillService $donors,
    ) {
    }

    /**
     * @param  CarbonInterface|null  $since  read changes since this instead of since the last run
     * @return array{skipped:bool, seen:int, donations:int, excluded:int, unreconciled:int, outcomes:array<string,int>, recorded:int}
     */
    public function import(?CarbonInterface $since = null, bool $dryRun = false): array
    {
        $stats = ['skipped' => false, 'seen' => 0, 'donations' => 0, 'excluded' => 0, 'unreconciled' => 0, 'outcomes' => [], 'recorded' => 0];
        $this->claimed = [];
        $this->problems = [];

        // A run asked to start later than the last run got to must not move the mark
        // past what it skipped.
        $mark = $this->storedMark();
        $mayAdvance = $since === null || $mark === null || $since->lessThanOrEqualTo($mark);

        // Read before checking the account codes: the read is what refreshes the
        // login, and a login left unrefreshed for 60 days dies.
        $since ??= $mark ?? now()->subDays((int) config('freegle.xero.first_run_days', 30));
        $transactions = $this->inOrderOfChange($this->client->receivedBankTransactions($since));
        $stats['seen'] = count($transactions);

        if ($this->accountCodes() === []) {
            Log::warning('XeroDonationImportService: XERO_DONATION_ACCOUNT_CODES is blank, so no transaction counts as a donation. Skipping.');
            $stats['skipped'] = true;

            return $stats;
        }

        $contacts = $this->client->contacts($this->contactsNeedingEmail($transactions));

        try {
            return $this->importAll($transactions, $contacts, $dryRun, $mayAdvance, $stats);
        } finally {
            if (! $dryRun) {
                $this->reportProblems();
            }
        }
    }

    private function importAll(array $transactions, array $contacts, bool $dryRun, bool $mayAdvance, array $stats): array
    {
        $newest = null;
        $firstWaiting = null;
        foreach ($transactions as $transaction) {
            $updated = XeroClient::parseDate($transaction['UpdatedDateUTC'] ?? null);
            if ($updated && (! $newest || $updated->greaterThan($newest))) {
                $newest = $updated;
            }

            try {
                if ($this->awaitsReconciling($transaction)) {
                    $stats['unreconciled']++;
                    $firstWaiting ??= $updated;

                    continue;
                }

                $row = $dryRun
                    ? $this->consider($transaction, $contacts, $stats)
                    : $this->considerAndSave($transaction, $contacts, $stats);
            } catch (QueryException $e) {
                // The saved position has not moved, so the next run reads this one again.
                throw new XeroException($this->databaseRefused((string) ($transaction['BankTransactionID'] ?? ''), $e));
            }
            if ($row === null) {
                continue;
            }

            $stats['donations']++;
            $stats['outcomes'][$row->outcome] = ($stats['outcomes'][$row->outcome] ?? 0) + 1;
        }

        if (! $dryRun) {
            $stats['recorded'] = $this->recordMatched();
            // A gift waiting to be reconciled holds the mark at its own last change, so it is read
            // again until it is. Xero does not document whether reconciling one counts as a change to it.
            $reached = $firstWaiting ?? $newest;
            if ($reached && $mayAdvance) {
                $this->config->writePlain(self::SINCE_KEY, ['at' => $reached->toIso8601String()]);
            }
        }

        return $stats;
    }

    /**
     * Link a transaction to a member by hand. Later transactions from the same Xero
     * contact then match that member without help, while every match for that
     * contact agrees.
     */
    public function link(string $xeroId, int $userId): XeroBankTransaction
    {
        $row = DB::transaction(fn () => $this->linkRow($xeroId, $userId));

        if (config('freegle.xero.write_donations')) {
            $this->problems = [];
            $this->recordMatched();
            $this->reportProblems();
            $row = XeroBankTransaction::onWriteConnection()->findOrFail($row->id);
        }

        return $row;
    }

    private function linkRow(string $xeroId, int $userId): XeroBankTransaction
    {
        $row = XeroBankTransaction::where('xero_id', $xeroId)->lockForUpdate()->first();
        if (! $row) {
            throw new XeroException("No Xero transaction {$xeroId} has been imported.");
        }

        if (in_array($row->outcome, self::HOLDS_DONATION, true)) {
            throw new XeroException("Transaction {$xeroId} is already a donation (id {$row->donationid}); change it in ModTools instead.");
        }

        if ($row->outcome === XeroBankTransaction::FOREIGN_CURRENCY) {
            throw new XeroException("Transaction {$xeroId} is not in pounds. Record it in ModTools by hand, in pounds.");
        }

        if (in_array($row->outcome, [XeroBankTransaction::CAF, XeroBankTransaction::VOIDED, XeroBankTransaction::NOT_DONATION], true)) {
            throw new XeroException("Transaction {$xeroId} is {$row->outcome} and is never recorded as a donation.");
        }

        if (! $this->isLive($userId)) {
            throw new XeroException("There is no live member {$userId}.");
        }

        $this->claimed = [];
        $this->assign($row, $userId, 'manual');
        $this->save($row);

        return $row;
    }

    private function isLive(int $userId): bool
    {
        return User::whereKey($userId)->whereNull('deleted')->exists();
    }

    /**
     * Decide about one transaction and save it, in one database transaction. That also sends every
     * read to the write node: what this run has just saved may not be on the read node yet.
     */
    private function considerAndSave(array $transaction, array $contacts, array &$stats): ?XeroBankTransaction
    {
        return DB::transaction(function () use ($transaction, $contacts, &$stats) {
            $row = $this->consider($transaction, $contacts, $stats);
            if ($row !== null) {
                $this->save($row);
            }

            return $row;
        });
    }

    /**
     * A database error in words that can be logged. A QueryException's own message repeats the
     * statement with its values, which here are a donor's name and address.
     */
    private function databaseRefused(string $xeroId, QueryException $e): string
    {
        $code = $e->errorInfo[1] ?? $e->getCode();

        return "The database refused to save Xero gift {$xeroId} (error {$code}). The next run will try again.";
    }

    /**
     * The donation-coded transaction as a row (unsaved), or null when it is not a
     * donation we keep.
     */
    private function consider(array $transaction, array $contacts, array &$stats): ?XeroBankTransaction
    {
        $xeroId = (string) ($transaction['BankTransactionID'] ?? '');
        if ($xeroId === '' || ($transaction['Type'] ?? '') !== 'RECEIVE') {
            return null;
        }

        $existing = XeroBankTransaction::where('xero_id', $xeroId)->first();

        if (! in_array($transaction['Status'] ?? '', self::LIVE_STATUSES, true)) {
            return $existing ? $this->dropOut($existing, XeroBankTransaction::VOIDED, 'voided in Xero') : null;
        }

        $amount = $this->donationAmount($transaction);
        if ($amount <= 0) {
            return $existing ? $this->dropOut($existing, XeroBankTransaction::NOT_DONATION, 'not coded as a donation') : null;
        }

        $contact = $transaction['Contact'] ?? [];
        $contactName = trim((string) ($contact['Name'] ?? ''));
        if ($this->isExcluded($contactName)) {
            $stats['excluded']++;

            return $existing ? $this->dropOut($existing, XeroBankTransaction::NOT_DONATION, 'from an excluded contact') : null;
        }

        // The treasurer could not say who it was from, so the contact on it is a
        // placeholder: it must neither match anyone nor teach a later match.
        $unidentified = $this->hasTag($transaction, (string) config('freegle.xero.unidentified_tag'));
        $contactId = $unidentified ? null : ((string) ($contact['ContactID'] ?? '') ?: null);
        $email = $unidentified ? null : (trim((string) ($contacts[(string) ($contact['ContactID'] ?? '')]['EmailAddress'] ?? $contact['EmailAddress'] ?? '')) ?: null);

        $row = $existing ?? new XeroBankTransaction(['xero_id' => $xeroId]);
        $previousOutcome = $existing?->outcome;
        $held = in_array($previousOutcome, self::HOLDS_DONATION, true);
        $byHand = ! $held && $existing?->match_rule === 'manual' && $this->isLive((int) $existing->userid);

        // A row that keeps its member says nothing about a contact put on it since. Stored with that
        // member, the new contact would bring them its later gifts, and so would its address.
        $changed = [];
        if (($held || $byHand) && $existing->contact_id !== $contactId) {
            if ($existing->contact_id !== null) {
                $changed[] = 'contact';
            }
            $contactId = null;
            $email = null;
        }

        $row->fill([
            'contact_id' => $contactId,
            'payer_name' => Str::limit($contactName !== '' ? $contactName : (string) ($transaction['Reference'] ?? 'Unknown'), 250, ''),
            'payer_email' => $email,
            'reference' => Str::limit((string) ($transaction['Reference'] ?? ''), 250, '') ?: null,
            'amount' => $amount,
            'transaction_date' => $this->transactionDate($transaction),
            'xero_updated_at' => XeroClient::parseDate($transaction['UpdatedDateUTC'] ?? null),
        ]);

        // CAF first, whatever happened before: a tag added after the gift was
        // recorded must still keep it out of a Gift Aid claim.
        if ($this->hasTag($transaction, (string) config('freegle.xero.caf_tag'))) {
            if ($held) {
                $this->needsPerson($row, 'was recorded and is now tagged CAF');
            }
            $row->outcome = XeroBankTransaction::CAF;
            $row->userid = null;
            $row->match_rule = null;

            return $row;
        }

        // The amount is in the transaction's own currency, so recording it would claim that many pounds.
        if (! $held && $this->isForeign($transaction)) {
            $row->outcome = XeroBankTransaction::FOREIGN_CURRENCY;
            $row->userid = null;
            $row->match_rule = null;

            return $row;
        }

        // A row an earlier write has settled keeps its outcome; Xero re-sends it
        // when the treasurer edits something unrelated.
        if ($held) {
            foreach (['amount' => 'amount', 'transaction_date' => 'date'] as $column => $word) {
                if ($row->isDirty($column)) {
                    $changed[] = $word;
                }
            }
            if ($changed !== []) {
                $this->needsPerson($row, 'was recorded and has since changed in Xero (' . implode(', ', $changed) . ')');
            }
            $this->claim($row);

            return $row;
        }

        if ($byHand) {
            if ($changed !== []) {
                $this->problems[] = "Xero gift {$xeroId} was matched by hand and has since changed contact in Xero. Check that member {$existing->userid} is still right.";
            }
            $this->assign($row, (int) $existing->userid, 'manual');

            return $row;
        }

        [$userId, $rule] = $unidentified ? [null, null] : $this->match($contactId, $email, $existing?->id);

        if ($userId) {
            $this->assign($row, $userId, $rule);
        } else {
            $row->outcome = XeroBankTransaction::UNMATCHED;
            $row->userid = null;
            $row->match_rule = null;
            $row->donationid = null;
        }

        return $row;
    }

    /**
     * A row Xero no longer counts as a donation. A donation already recorded from it
     * is left for a person: it may be in a Gift Aid claim.
     */
    private function dropOut(XeroBankTransaction $row, string $outcome, string $why): ?XeroBankTransaction
    {
        if (in_array($row->outcome, [XeroBankTransaction::VOIDED, XeroBankTransaction::NOT_DONATION], true)) {
            return null;
        }

        if (in_array($row->outcome, self::HOLDS_DONATION, true)) {
            $this->needsPerson($row, "was recorded and is now {$why}");
        }
        $row->outcome = $outcome;

        return $row;
    }

    private function needsPerson(XeroBankTransaction $row, string $what): void
    {
        $this->problems[] = "Xero gift {$row->xero_id} {$what}. Check donation {$row->donationid} by hand.";
    }

    /**
     * Tell somebody about the donations that no longer agree with Xero. They are reported, which
     * reaches Sentry as well as the log, because the run itself has not failed and nobody reads
     * the log of a run that worked.
     *
     * Ids only, and from here, not from where each was found: Sentry keeps the arguments of every
     * function on the stack, and there they hold the donor's name and address.
     */
    private function reportProblems(): void
    {
        foreach ($this->problems as $problem) {
            report(new XeroException($problem));
        }
        $this->problems = [];
    }

    /**
     * @return array{0:?int, 1:?string}
     */
    private function match(?string $contactId, ?string $email, ?int $exceptRowId): array
    {
        if ($contactId) {
            // Only while every match for this contact agrees: a contact shared by
            // two donors, or a placeholder, must not hand one member the other's gifts.
            $members = XeroBankTransaction::where('contact_id', $contactId)
                ->whereNotNull('userid')
                ->where('xero_bank_transactions.id', '!=', (int) $exceptRowId)
                ->whereIn('outcome', [XeroBankTransaction::RECORDED, XeroBankTransaction::MATCHED, XeroBankTransaction::ALREADY_RECORDED])
                ->distinct()
                ->pluck('userid');
            if ($members->count() === 1 && $this->isLive((int) $members->first())) {
                return [(int) $members->first(), 'contact'];
            }
        }

        if ($email) {
            [$userId, $how] = $this->donors->resolve($email);
            if ($userId) {
                return [$userId, $how];
            }
        }

        return [null, null];
    }

    /**
     * Matched to $userId: either the gift is already recorded, or it is waiting to be.
     *
     * Already recorded means a BankTransfer donation for the same member and amount,
     * close in date, that no live row holds: keyed in by hand, or recorded from a
     * Xero transaction since voided and entered again. The nearest in date is taken: somebody who
     * gives the same amount every week has several in the window, and taking another week's leaves
     * the gift it belongs to looking new.
     */
    private function assign(XeroBankTransaction $row, int $userId, string $rule): void
    {
        $row->userid = $userId;
        $row->match_rule = $rule;

        $date = Carbon::parse($row->transaction_date);
        $window = (int) config('freegle.xero.duplicate_window_days', 7);

        $existing = UserDonation::where('userid', $userId)
            ->where('source', UserDonation::SOURCE_BANK_TRANSFER)
            ->where('GrossAmount', $row->amount)
            ->whereBetween('timestamp', [$date->copy()->subDays($window)->startOfDay(), $date->copy()->addDays($window)->endOfDay()])
            ->whereNotIn('id', XeroBankTransaction::whereNotNull('donationid')
                ->where('id', '!=', (int) $row->id)
                ->whereNotIn('outcome', [XeroBankTransaction::VOIDED, XeroBankTransaction::NOT_DONATION])
                ->select('donationid'))
            ->when($this->claimed !== [], fn ($q) => $q->whereNotIn('id', array_keys($this->claimed)))
            ->orderBy('timestamp')->orderBy('id')
            ->get(['id', 'timestamp'])
            ->sortBy(fn (UserDonation $d) => abs($d->timestamp->getTimestamp() - $date->getTimestamp()))
            ->first()?->id;

        if ($existing) {
            $row->outcome = XeroBankTransaction::ALREADY_RECORDED;
            $row->donationid = (int) $existing;
            $this->claim($row);
        } else {
            $row->outcome = XeroBankTransaction::MATCHED;
            $row->donationid = null;
        }
    }

    private function claim(XeroBankTransaction $row): void
    {
        if ($row->donationid) {
            $this->claimed[(int) $row->donationid] = true;
        }
    }

    /**
     * Save a row. A donation it now holds is taken off any voided row that held it,
     * so the gift is not counted against both.
     */
    private function save(XeroBankTransaction $row): void
    {
        DB::transaction(function () use ($row) {
            $row->save();
            if ($row->donationid && in_array($row->outcome, self::HOLDS_DONATION, true)) {
                XeroBankTransaction::where('donationid', $row->donationid)
                    ->where('id', '!=', $row->id)
                    ->whereIn('outcome', [XeroBankTransaction::VOIDED, XeroBankTransaction::NOT_DONATION])
                    ->update(['donationid' => null]);
            }
        });
    }

    /**
     * Write every matched row to users_donations, when writing is switched on. One the
     * database refuses stays matched and is tried again next time; it does not stop the rest.
     */
    private function recordMatched(): int
    {
        if (! config('freegle.xero.write_donations')) {
            return 0;
        }

        // The write node, or a gift voided or tagged CAF a moment ago could still look matched.
        $waiting = XeroBankTransaction::onWriteConnection()
            ->where('outcome', XeroBankTransaction::MATCHED)->whereNotNull('userid')
            ->orderBy('id')->pluck('xero_id', 'id');

        $recorded = 0;
        foreach ($waiting as $id => $xeroId) {
            try {
                $recorded += DB::transaction(fn () => $this->recordOne((int) $id)) ? 1 : 0;
            } catch (QueryException $e) {
                $this->problems[] = $this->databaseRefused((string) $xeroId, $e);
            }
        }

        return $recorded;
    }

    /**
     * Record one matched row: the donation, the Gift Aid question and the row together or not
     * at all.
     *
     * The row may have sat matched for weeks, so what it was matched on is checked again: that
     * nobody has settled it since, that its member still exists, and that the same gift has not
     * been keyed in by hand.
     */
    private function recordOne(int $id): bool
    {
        $row = XeroBankTransaction::whereKey($id)->lockForUpdate()->first();
        if ($row?->outcome !== XeroBankTransaction::MATCHED) {
            return false;
        }

        [$userId, $rule] = $this->isLive((int) $row->userid)
            ? [(int) $row->userid, (string) $row->match_rule]
            : $this->match($row->contact_id, $row->payer_email, $row->id);
        if (! $userId) {
            $row->fill(['outcome' => XeroBankTransaction::UNMATCHED, 'userid' => null, 'match_rule' => null])->save();

            return false;
        }

        $this->claimed = [];
        $this->assign($row, $userId, $rule);
        if ($row->outcome !== XeroBankTransaction::MATCHED) {
            $this->save($row);

            return false;
        }

        $donation = UserDonation::firstOrCreate(
            ['TransactionID' => 'Xero ' . $row->xero_id],
            [
                'type' => 'External',
                'source' => UserDonation::SOURCE_BANK_TRANSFER,
                'userid' => $row->userid,
                'Payer' => Str::limit($this->payer($row), 80, ''),
                'PayerDisplayName' => Str::limit($row->payer_name, 80, ''),
                'timestamp' => Carbon::parse($row->transaction_date)->startOfDay(),
                'GrossAmount' => $row->amount,
            ],
        );
        $row->outcome = XeroBankTransaction::RECORDED;
        $row->donationid = $donation->id;

        if ($donation->wasRecentlyCreated) {
            $this->promptForGiftAid((int) $row->userid);
        } elseif ((int) $donation->userid !== (int) $row->userid || round((float) $donation->GrossAmount, 2) !== round((float) $row->amount, 2)) {
            // Recorded, taken out in Xero, then put back with a different donor or amount.
            $this->needsPerson($row, 'was recorded before for a different member or amount');
        }
        $this->save($row);

        return $donation->wasRecentlyCreated;
    }

    /**
     * Who paid, as an address, the way a bank transfer keyed in through ModTools has it. Never the
     * payer's name: donations are matched to members by this field (the IPN handlers and
     * DonationUserIdBackfillService), and two donors can have the same name.
     */
    private function payer(XeroBankTransaction $row): string
    {
        return $row->payer_email ?: User::find($row->userid)?->email_preferred ?: 'Xero ' . $row->xero_id;
    }

    /**
     * Ask the donor about Gift Aid, as a bank transfer keyed in through ModTools does
     * (donations.triggerGiftAidNotification in the Go API): when they have no live
     * declaration, or only one for a single payment.
     */
    private function promptForGiftAid(int $userId): void
    {
        $period = GiftAid::where('userid', $userId)->whereNull('deleted')->orderByDesc('id')->value('period');
        if ($period === null || $period === GiftAid::PERIOD_THIS) {
            DB::table('users_notifications')->insertOrIgnore([
                'fromuser' => null, 'touser' => $userId, 'type' => 'GiftAid', 'timestamp' => now(), 'seen' => 0,
            ]);
        }
    }

    /**
     * Contacts whose email we need: those not already tied to a member.
     *
     * @return string[]
     */
    private function contactsNeedingEmail(array $transactions): array
    {
        $ids = [];
        foreach ($transactions as $t) {
            $id = (string) ($t['Contact']['ContactID'] ?? '');
            if ($id !== '' && empty($t['Contact']['EmailAddress']) && $this->donationAmount($t) > 0) {
                $ids[$id] = true;
            }
        }

        return array_keys($ids);
    }

    /**
     * Each transaction once, oldest change first. Xero is read in order of its id, and one
     * can come back twice when another is added while the pages are being read.
     *
     * @param  iterable<array>  $transactions
     * @return array[]
     */
    private function inOrderOfChange(iterable $transactions): array
    {
        $byId = [];
        foreach ($transactions as $transaction) {
            $byId[(string) ($transaction['BankTransactionID'] ?? '')] = $transaction;
        }

        $changed = fn (array $t) => XeroClient::parseDate($t['UpdatedDateUTC'] ?? null)?->getTimestampMs() ?? 0;
        $sorted = array_values($byId);
        usort($sorted, fn (array $a, array $b) => $changed($a) <=> $changed($b));

        return $sorted;
    }

    private function storedMark(): ?Carbon
    {
        $last = $this->config->readPlain(self::SINCE_KEY);

        return empty($last['at']) ? null : Carbon::parse($last['at'])->subMinutes(self::OVERLAP_MINUTES);
    }

    private function donationAmount(array $transaction): float
    {
        $codes = $this->accountCodes();
        $total = 0.0;
        foreach ($transaction['LineItems'] ?? [] as $line) {
            if (in_array(strtolower(trim((string) ($line['AccountCode'] ?? ''))), $codes, true)) {
                $total += (float) ($line['LineAmount'] ?? 0);
            }
        }

        return round($total, 2);
    }

    /**
     * A gift entered in Xero but not yet reconciled with the bank: the money is not known to have
     * arrived, and the same gift may also be coming in on a bank feed line. One already stored is
     * not held back here, so that later edits to it are still followed.
     */
    private function awaitsReconciling(array $transaction): bool
    {
        return filter_var($transaction['IsReconciled'] ?? true, FILTER_VALIDATE_BOOLEAN) === false
            && ($transaction['Type'] ?? '') === 'RECEIVE'
            && in_array($transaction['Status'] ?? '', self::LIVE_STATUSES, true)
            && $this->donationAmount($transaction) > 0
            && ! $this->isExcluded(trim((string) ($transaction['Contact']['Name'] ?? '')))
            && ! XeroBankTransaction::where('xero_id', (string) ($transaction['BankTransactionID'] ?? ''))->exists();
    }

    private function isForeign(array $transaction): bool
    {
        $currency = strtoupper(trim((string) ($transaction['CurrencyCode'] ?? '')));

        return $currency !== '' && $currency !== self::CURRENCY;
    }

    private function hasTag(array $transaction, string $tag): bool
    {
        $tag = strtolower(trim($tag));
        if ($tag === '') {
            return false;
        }

        foreach ($transaction['LineItems'] ?? [] as $line) {
            foreach ($line['Tracking'] ?? [] as $tracking) {
                if (strtolower(trim((string) ($tracking['Option'] ?? ''))) === $tag) {
                    return true;
                }
            }
        }

        return false;
    }

    private function isExcluded(string $contactName): bool
    {
        return $contactName !== '' && in_array(strtolower($contactName), $this->listSetting('excluded_contacts'), true);
    }

    private function transactionDate(array $transaction): string
    {
        $date = XeroClient::parseDate($transaction['Date'] ?? null)
            ?? (isset($transaction['DateString']) ? Carbon::parse($transaction['DateString']) : null)
            ?? now();

        return $date->toDateString();
    }

    /**
     * @return string[]
     */
    private function accountCodes(): array
    {
        return $this->listSetting('donation_account_codes');
    }

    /**
     * @return string[] lower-cased, trimmed, blanks dropped
     */
    private function listSetting(string $name): array
    {
        return array_values(array_filter(array_map(
            fn ($v) => strtolower(trim($v)),
            explode(',', (string) config("freegle.xero.{$name}", '')),
        ), fn ($v) => $v !== ''));
    }
}
