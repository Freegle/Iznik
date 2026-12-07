<?php

namespace App\Services\Xero;

use App\Models\User;
use App\Models\UserDonation;
use App\Models\XeroBankTransaction;
use App\Services\ConfigTableStore;
use App\Services\DonationUserIdBackfillService;
use Carbon\Carbon;
use Carbon\CarbonInterface;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Str;

/**
 * Pulls donations from Freegle's Xero into users_donations.
 *
 * A received bank transaction counts as a donation by the amount on its lines coded
 * to a donation account (XERO_DONATION_ACCOUNT_CODES). Each one gets a row in
 * xero_bank_transactions saying what became of it. It is matched to a member by:
 *
 * 1. its Xero contact, when an earlier transaction from that contact was matched
 *    (by this import or by a person with xero:link); then
 * 2. the contact's email address, the same way the PayPal and Stripe handlers match.
 *
 * A gift already keyed in by hand (same member and amount, close in date) is
 * linked, not recorded again. CAF-tagged gifts are never recorded: Gift Aid on them
 * is claimed by the Charities Aid Foundation. With XERO_WRITE_DONATIONS off, which
 * is the default, the rows are written and users_donations is not touched.
 *
 * Only transactions the treasurer has reconciled are visible: Xero creates the
 * BankTransaction when a bank feed line is reconciled.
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

    public function __construct(
        private readonly XeroClient $client,
        private readonly ConfigTableStore $config,
        private readonly DonationUserIdBackfillService $donors,
    ) {
    }

    /**
     * @return array{skipped:bool, seen:int, donations:int, excluded:int, outcomes:array<string,int>, recorded:int}
     */
    public function import(?CarbonInterface $since = null, bool $dryRun = false): array
    {
        $stats = ['skipped' => false, 'seen' => 0, 'donations' => 0, 'excluded' => 0, 'outcomes' => [], 'recorded' => 0];

        // Read before checking the account codes: the read is what refreshes the
        // login, and a login left unrefreshed for 60 days dies.
        $since ??= $this->since();
        $transactions = iterator_to_array($this->client->receivedBankTransactions($since), false);
        $stats['seen'] = count($transactions);

        if ($this->accountCodes() === []) {
            Log::warning('XeroDonationImportService: XERO_DONATION_ACCOUNT_CODES is blank, so no transaction counts as a donation. Skipping.');
            $stats['skipped'] = true;

            return $stats;
        }

        $contacts = $this->client->contacts($this->contactsNeedingEmail($transactions));

        $newest = null;
        foreach ($transactions as $transaction) {
            $updated = XeroClient::parseDate($transaction['UpdatedDateUTC'] ?? null);
            if ($updated && (! $newest || $updated->greaterThan($newest))) {
                $newest = $updated;
            }

            $row = $this->consider($transaction, $contacts, $stats);
            if ($row === null) {
                continue;
            }

            $stats['donations']++;
            $stats['outcomes'][$row->outcome] = ($stats['outcomes'][$row->outcome] ?? 0) + 1;
            if (! $dryRun) {
                $row->save();
            }
        }

        if (! $dryRun) {
            $stats['recorded'] = $this->recordMatched();
            if ($newest) {
                $this->config->writePlain(self::SINCE_KEY, ['at' => $newest->toIso8601String()]);
            }
        }

        return $stats;
    }

    /**
     * Link a transaction to a member by hand. Later transactions from the same Xero
     * contact then match that member without help.
     */
    public function link(string $xeroId, int $userId): XeroBankTransaction
    {
        $row = XeroBankTransaction::where('xero_id', $xeroId)->first();
        if (! $row) {
            throw new XeroException("No Xero transaction {$xeroId} has been imported.");
        }

        if (in_array($row->outcome, [XeroBankTransaction::RECORDED, XeroBankTransaction::ALREADY_RECORDED], true)) {
            throw new XeroException("Transaction {$xeroId} is already a donation (id {$row->donationid}); change it in ModTools instead.");
        }

        if ($row->outcome === XeroBankTransaction::CAF || $row->outcome === XeroBankTransaction::VOIDED) {
            throw new XeroException("Transaction {$xeroId} is {$row->outcome} and is never recorded as a donation.");
        }

        if (! User::whereKey($userId)->whereNull('deleted')->exists()) {
            throw new XeroException("There is no live member {$userId}.");
        }

        $this->assign($row, $userId, 'manual');
        $row->save();

        if (config('freegle.xero.write_donations')) {
            $this->recordMatched();
            $row->refresh();
        }

        return $row;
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
        $amount = $this->donationAmount($transaction);

        if (! in_array($transaction['Status'] ?? '', self::LIVE_STATUSES, true)) {
            if ($existing && $existing->outcome !== XeroBankTransaction::VOIDED) {
                if ($existing->donationid) {
                    Log::warning('Xero transaction was voided after it was recorded; check donation by hand', [
                        'xero_id' => $xeroId, 'donationid' => $existing->donationid,
                    ]);
                }
                $existing->outcome = XeroBankTransaction::VOIDED;

                return $existing;
            }

            return null;
        }

        if ($amount <= 0) {
            return null;
        }

        $contact = $transaction['Contact'] ?? [];
        $contactName = trim((string) ($contact['Name'] ?? ''));
        if ($this->isExcluded($contactName)) {
            $stats['excluded']++;

            return null;
        }

        $contactId = (string) ($contact['ContactID'] ?? '') ?: null;
        $email = trim((string) ($contacts[$contactId]['EmailAddress'] ?? $contact['EmailAddress'] ?? '')) ?: null;

        $row = $existing ?? new XeroBankTransaction(['xero_id' => $xeroId]);
        $row->fill([
            'contact_id' => $contactId,
            'payer_name' => Str::limit($contactName !== '' ? $contactName : (string) ($transaction['Reference'] ?? 'Unknown'), 250, ''),
            'payer_email' => $email,
            'reference' => Str::limit((string) ($transaction['Reference'] ?? ''), 250, '') ?: null,
            'amount' => $amount,
            'transaction_date' => $this->transactionDate($transaction),
            'xero_updated_at' => XeroClient::parseDate($transaction['UpdatedDateUTC'] ?? null),
        ]);

        // A row a person or an earlier write has settled keeps its outcome; Xero can
        // re-send it when the treasurer edits something unrelated.
        if ($existing && in_array($existing->outcome, [XeroBankTransaction::RECORDED, XeroBankTransaction::ALREADY_RECORDED], true)) {
            if ($existing->isDirty('amount')) {
                Log::warning('Xero transaction amount changed after it was recorded; check donation by hand', [
                    'xero_id' => $xeroId, 'donationid' => $existing->donationid,
                ]);
            }

            return $row;
        }

        if ($existing && $existing->match_rule === 'manual' && $existing->userid) {
            return $row;
        }

        if ($this->hasTag($transaction, (string) config('freegle.xero.caf_tag'))) {
            $row->outcome = XeroBankTransaction::CAF;
            $row->userid = null;
            $row->match_rule = null;

            return $row;
        }

        // The treasurer could not say who it was from, so the contact on it is a
        // placeholder and must not match anyone.
        [$userId, $rule] = $this->hasTag($transaction, (string) config('freegle.xero.unidentified_tag'))
            ? [null, null]
            : $this->match($contactId, $email);

        if ($userId) {
            $this->assign($row, $userId, $rule);
        } else {
            $row->outcome = XeroBankTransaction::UNMATCHED;
            $row->userid = null;
            $row->match_rule = null;
        }

        return $row;
    }

    /**
     * @return array{0:?int, 1:?string}
     */
    private function match(?string $contactId, ?string $email): array
    {
        if ($contactId) {
            $userId = XeroBankTransaction::where('contact_id', $contactId)
                ->whereNotNull('userid')
                ->whereIn('outcome', [XeroBankTransaction::RECORDED, XeroBankTransaction::MATCHED, XeroBankTransaction::ALREADY_RECORDED])
                ->join('users', 'users.id', '=', 'xero_bank_transactions.userid')
                ->whereNull('users.deleted')
                ->orderByDesc('xero_bank_transactions.transaction_date')
                ->value('xero_bank_transactions.userid');
            if ($userId) {
                return [(int) $userId, 'contact'];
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
     * Matched to $userId: either the same gift was keyed in by hand already, or it
     * is waiting to be recorded.
     */
    private function assign(XeroBankTransaction $row, int $userId, string $rule): void
    {
        $row->userid = $userId;
        $row->match_rule = $rule;

        $date = Carbon::parse($row->transaction_date);
        $window = (int) config('freegle.xero.duplicate_window_days', 7);

        $handEntered = UserDonation::where('userid', $userId)
            ->where('source', UserDonation::SOURCE_BANK_TRANSFER)
            ->where('GrossAmount', $row->amount)
            ->whereBetween('timestamp', [$date->copy()->subDays($window)->startOfDay(), $date->copy()->addDays($window)->endOfDay()])
            ->where('TransactionID', 'not like', 'Xero %')
            ->whereNotIn('id', XeroBankTransaction::whereNotNull('donationid')->where('id', '!=', (int) $row->id)->select('donationid'))
            ->orderBy('timestamp')
            ->value('id');

        if ($handEntered) {
            $row->outcome = XeroBankTransaction::ALREADY_RECORDED;
            $row->donationid = (int) $handEntered;
        } else {
            $row->outcome = XeroBankTransaction::MATCHED;
            $row->donationid = null;
        }
    }

    /**
     * Write every matched row to users_donations, when writing is switched on.
     */
    private function recordMatched(): int
    {
        if (! config('freegle.xero.write_donations')) {
            return 0;
        }

        $recorded = 0;
        XeroBankTransaction::where('outcome', XeroBankTransaction::MATCHED)->whereNotNull('userid')
            ->orderBy('id')
            ->each(function (XeroBankTransaction $row) use (&$recorded) {
                $donation = UserDonation::firstOrCreate(
                    ['TransactionID' => 'Xero ' . $row->xero_id],
                    [
                        'type' => 'External',
                        'source' => UserDonation::SOURCE_BANK_TRANSFER,
                        'userid' => $row->userid,
                        'Payer' => Str::limit($row->payer_email ?: $row->payer_name, 80, ''),
                        'PayerDisplayName' => Str::limit($row->payer_name, 80, ''),
                        'timestamp' => Carbon::parse($row->transaction_date)->startOfDay(),
                        'GrossAmount' => $row->amount,
                    ],
                );

                $row->outcome = XeroBankTransaction::RECORDED;
                $row->donationid = $donation->id;
                $row->save();
                $recorded++;
            });

        return $recorded;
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

    private function since(): Carbon
    {
        $last = $this->config->readPlain(self::SINCE_KEY);
        if (! empty($last['at'])) {
            return Carbon::parse($last['at'])->subMinutes(self::OVERLAP_MINUTES);
        }

        return now()->subDays((int) config('freegle.xero.first_run_days', 30));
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
