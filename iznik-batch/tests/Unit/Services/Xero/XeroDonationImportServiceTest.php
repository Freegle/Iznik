<?php

namespace Tests\Unit\Services\Xero;

use App\Models\GiftAid;
use App\Models\UserDonation;
use App\Models\XeroBankTransaction;
use App\Services\ConfigTableStore;
use App\Services\DonationUserIdBackfillService;
use App\Services\Xero\XeroDonationImportService;
use App\Services\Xero\XeroException;
use App\Services\Xero\XeroOAuth;
use Carbon\Carbon;
use Illuminate\Database\QueryException;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Exceptions;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Sleep;
use Illuminate\Support\Str;
use Tests\TestCase;

class XeroDonationImportServiceTest extends TestCase
{
    private ConfigTableStore $config;

    /** Pages of BankTransactions Xero answers with, in order. */
    private array $pages = [];

    /** Answers a BankTransactions request instead of $pages, when a test sets it. */
    private ?\Closure $answer = null;

    /** @var array<string, array> Contacts by id. */
    private array $contacts = [];

    /** @var Request[] */
    private array $requests = [];

    protected function setUp(): void
    {
        parent::setUp();
        config([
            'freegle.xero.client_id' => 'client-1',
            'freegle.xero.client_secret' => 'secret-1',
            'freegle.xero.donation_account_codes' => '200, 201',
            'freegle.xero.caf_tag' => 'CAF',
            'freegle.xero.unidentified_tag' => 'Unidentified',
            'freegle.xero.excluded_contacts' => 'PayPal,Stripe',
            'freegle.xero.write_donations' => false,
        ]);
        $this->config = new ConfigTableStore();
        $this->config->forget(XeroDonationImportService::SINCE_KEY);
        $this->config->writeEncrypted(XeroOAuth::KEY, [
            'refresh_token' => 'r', 'tenant_id' => 'tenant-1',
            'access_token' => 'access-1', 'access_expires_at' => now()->addMinutes(20)->timestamp,
        ]);

        // One fake for the whole run, keyed on the request: Http::fake() merges and
        // the first stub wins, so the data it answers with lives on the test.
        Http::fake(function (Request $request) {
            $this->requests[] = $request;
            if (str_contains($request->url(), '/BankTransactions')) {
                parse_str((string) parse_url($request->url(), PHP_URL_QUERY), $q);
                if ($this->answer) {
                    return ($this->answer)($q);
                }

                return Http::response(['BankTransactions' => $this->pages[(int) ($q['page'] ?? 1) - 1] ?? []]);
            }
            if (str_contains($request->url(), '/Contacts')) {
                parse_str((string) parse_url($request->url(), PHP_URL_QUERY), $q);
                $ids = explode(',', (string) ($q['IDs'] ?? ''));

                return Http::response(['Contacts' => array_values(array_intersect_key($this->contacts, array_flip($ids)))]);
            }

            return Http::response('unexpected ' . $request->url(), 500);
        });
    }

    private function service(): XeroDonationImportService
    {
        return app(XeroDonationImportService::class);
    }

    private function transaction(array $overrides = [], array $line = []): array
    {
        $date = Carbon::parse($overrides['date'] ?? '2026-12-01');
        unset($overrides['date']);

        return array_replace_recursive([
            'BankTransactionID' => (string) Str::uuid(),
            'Type' => 'RECEIVE',
            'Status' => 'AUTHORISED',
            'Contact' => ['ContactID' => (string) Str::uuid(), 'Name' => 'A Donor'],
            'Reference' => 'FREEGLE GIFT',
            'Date' => '/Date(' . ($date->getTimestamp() * 1000) . '+0000)/',
            'UpdatedDateUTC' => '/Date(' . (Carbon::parse('2026-12-02 09:00:00')->getTimestamp() * 1000) . '+0000)/',
            'LineItems' => [array_replace(['Description' => 'Donation', 'AccountCode' => '200', 'LineAmount' => 10.00], $line)],
        ], $overrides);
    }

    private function donorEmail(): string
    {
        return 'xero-' . Str::random(10) . '@example.org';
    }

    private function row(array $transaction): ?XeroBankTransaction
    {
        return XeroBankTransaction::where('xero_id', $transaction['BankTransactionID'])->first();
    }

    public function test_a_donor_found_by_contact_email_is_matched_but_not_written_by_default(): void
    {
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction();
        $this->contacts[$t['Contact']['ContactID']] = ['ContactID' => $t['Contact']['ContactID'], 'EmailAddress' => $email];
        $this->pages = [[$t]];

        $result = $this->service()->import();

        $row = $this->row($t);
        $this->assertSame(XeroBankTransaction::MATCHED, $row->outcome);
        $this->assertSame($user->id, $row->userid);
        $this->assertSame('email', $row->match_rule);
        $this->assertSame('10.00', $row->amount);
        $this->assertSame('2026-12-01', $row->transaction_date->toDateString());
        $this->assertSame($email, $row->payer_email);
        $this->assertSame(0, $result['recorded']);
        $this->assertFalse(UserDonation::where('TransactionID', 'Xero ' . $t['BankTransactionID'])->exists());
    }

    public function test_with_writing_on_a_matched_gift_becomes_a_bank_transfer_donation(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]], ['LineAmount' => 25.50]);
        $this->pages = [[$t]];

        $result = $this->service()->import();

        $donation = UserDonation::where('TransactionID', 'Xero ' . $t['BankTransactionID'])->first();
        $this->assertNotNull($donation);
        $this->assertSame($user->id, $donation->userid);
        $this->assertSame(UserDonation::SOURCE_BANK_TRANSFER, $donation->source);
        $this->assertSame('External', $donation->type);
        $this->assertEquals(25.50, (float) $donation->GrossAmount);
        $this->assertSame($email, $donation->Payer);
        $this->assertSame('A Donor', $donation->PayerDisplayName);
        $this->assertSame('2026-12-01', $donation->timestamp->toDateString());
        $this->assertSame(1, $result['recorded']);

        $row = $this->row($t);
        $this->assertSame(XeroBankTransaction::RECORDED, $row->outcome);
        $this->assertSame($donation->id, $row->donationid);
    }

    public function test_switching_writes_on_records_what_was_matched_earlier_once(): void
    {
        $email = $this->donorEmail();
        $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();

        config(['freegle.xero.write_donations' => true]);
        $this->pages = [];
        $this->service()->import();
        $this->service()->import();

        $this->assertSame(1, UserDonation::where('TransactionID', 'Xero ' . $t['BankTransactionID'])->count());
        $this->assertSame(XeroBankTransaction::RECORDED, $this->row($t)->outcome);
    }

    public function test_an_unknown_donor_is_left_unmatched(): void
    {
        $t = $this->transaction(['Contact' => ['EmailAddress' => $this->donorEmail()]]);
        $this->pages = [[$t]];

        $result = $this->service()->import();

        $this->assertSame(XeroBankTransaction::UNMATCHED, $this->row($t)->outcome);
        $this->assertNull($this->row($t)->userid);
        $this->assertSame(['unmatched' => 1], $result['outcomes']);
    }

    public function test_a_linked_contact_matches_its_later_gifts(): void
    {
        $user = $this->createTestUser();
        $contactId = (string) Str::uuid();
        $first = $this->transaction(['Contact' => ['ContactID' => $contactId]]);
        $this->pages = [[$first]];
        $this->service()->import();
        $this->assertSame(XeroBankTransaction::UNMATCHED, $this->row($first)->outcome);

        $this->service()->link($first['BankTransactionID'], $user->id);
        $this->assertSame('manual', $this->row($first)->match_rule);

        $second = $this->transaction(['Contact' => ['ContactID' => $contactId], 'date' => '2027-01-01']);
        $this->pages = [[$second]];
        $this->service()->import();

        $this->assertSame($user->id, $this->row($second)->userid);
        $this->assertSame('contact', $this->row($second)->match_rule);
        $this->assertSame(XeroBankTransaction::MATCHED, $this->row($second)->outcome);
    }

    public function test_a_contact_linked_to_a_deleted_member_does_not_match(): void
    {
        $user = $this->createTestUser();
        $contactId = (string) Str::uuid();
        $first = $this->transaction(['Contact' => ['ContactID' => $contactId]]);
        $this->pages = [[$first]];
        $this->service()->import();
        $this->service()->link($first['BankTransactionID'], $user->id);
        $user->update(['deleted' => now()]);

        $second = $this->transaction(['Contact' => ['ContactID' => $contactId]]);
        $this->pages = [[$second]];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::UNMATCHED, $this->row($second)->outcome);
    }

    public function test_re_reading_a_manually_linked_gift_keeps_the_link(): void
    {
        $user = $this->createTestUser();
        $t = $this->transaction();
        $this->pages = [[$t]];
        $this->service()->import();
        $this->service()->link($t['BankTransactionID'], $user->id);

        $this->service()->import(Carbon::parse('2026-01-01'));

        $this->assertSame($user->id, $this->row($t)->userid);
        $this->assertSame('manual', $this->row($t)->match_rule);
    }

    public function test_a_gift_already_keyed_in_by_hand_is_linked_not_added_again(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $hand = UserDonation::create([
            'userid' => $user->id, 'Payer' => $email, 'PayerDisplayName' => 'A Donor',
            'timestamp' => '2026-12-03 00:00:00', 'TransactionID' => 'External for #' . $user->id . ' test',
            'GrossAmount' => 10.00, 'type' => 'External', 'source' => UserDonation::SOURCE_BANK_TRANSFER,
        ]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];

        $this->service()->import();

        $row = $this->row($t);
        $this->assertSame(XeroBankTransaction::ALREADY_RECORDED, $row->outcome);
        $this->assertSame($hand->id, $row->donationid);
        $this->assertSame(1, UserDonation::where('userid', $user->id)->count());
    }

    public function test_a_hand_entry_outside_the_window_or_for_another_amount_is_a_different_gift(): void
    {
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        foreach ([['2026-11-01 00:00:00', 10.00], ['2026-12-01 00:00:00', 12.00]] as $i => [$when, $amount]) {
            UserDonation::create([
                'userid' => $user->id, 'Payer' => $email, 'PayerDisplayName' => 'A Donor', 'timestamp' => $when,
                'TransactionID' => "External test {$user->id} {$i}", 'GrossAmount' => $amount,
                'type' => 'External', 'source' => UserDonation::SOURCE_BANK_TRANSFER,
            ]);
        }
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];

        $this->service()->import();

        $this->assertSame(XeroBankTransaction::MATCHED, $this->row($t)->outcome);
    }

    public function test_one_hand_entry_only_stands_for_one_xero_gift(): void
    {
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        UserDonation::create([
            'userid' => $user->id, 'Payer' => $email, 'PayerDisplayName' => 'A Donor', 'timestamp' => '2026-12-01 00:00:00',
            'TransactionID' => "External test {$user->id}", 'GrossAmount' => 10.00,
            'type' => 'External', 'source' => UserDonation::SOURCE_BANK_TRANSFER,
        ]);
        $a = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $b = $this->transaction(['Contact' => ['EmailAddress' => $email], 'date' => '2026-12-02']);
        $this->pages = [[$a, $b]];

        $this->service()->import();

        $this->assertSame(XeroBankTransaction::ALREADY_RECORDED, $this->row($a)->outcome);
        $this->assertSame(XeroBankTransaction::MATCHED, $this->row($b)->outcome);
    }

    public function test_caf_gifts_are_never_matched(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]], ['Tracking' => [['Name' => 'Source', 'Option' => 'caf']]]);
        $this->pages = [[$t]];

        $this->service()->import();

        $this->assertSame(XeroBankTransaction::CAF, $this->row($t)->outcome);
        $this->assertNull($this->row($t)->userid);
        $this->assertFalse(UserDonation::where('TransactionID', 'Xero ' . $t['BankTransactionID'])->exists());
    }

    public function test_caf_gifts_cannot_be_linked_by_hand(): void
    {
        $user = $this->createTestUser();
        $t = $this->transaction([], ['Tracking' => [['Name' => 'Source', 'Option' => 'CAF']]]);
        $this->pages = [[$t]];
        $this->service()->import();

        $this->expectException(XeroException::class);
        $this->service()->link($t['BankTransactionID'], $user->id);
    }

    public function test_an_unidentified_gift_ignores_its_placeholder_contact(): void
    {
        $email = $this->donorEmail();
        $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]], ['Tracking' => [['Name' => 'Source', 'Option' => 'Unidentified']]]);
        $this->pages = [[$t]];

        $this->service()->import();

        $this->assertSame(XeroBankTransaction::UNMATCHED, $this->row($t)->outcome);
        $this->assertNull($this->row($t)->userid);
    }

    public function test_payouts_from_excluded_contacts_are_skipped(): void
    {
        $t = $this->transaction(['Contact' => ['Name' => 'paypal']]);
        $this->pages = [[$t]];

        $result = $this->service()->import();

        $this->assertNull($this->row($t));
        $this->assertSame(1, $result['excluded']);
        $this->assertSame(0, $result['donations']);
    }

    public function test_only_lines_coded_to_a_donation_account_count(): void
    {
        $grant = $this->transaction([], ['AccountCode' => '400', 'LineAmount' => 5000]);
        $mixed = $this->transaction();
        $mixed['LineItems'][] = ['AccountCode' => '400', 'LineAmount' => 90.00];
        $mixed['LineItems'][] = ['AccountCode' => '201', 'LineAmount' => 2.50];
        $spend = $this->transaction(['Type' => 'SPEND']);
        $this->pages = [[$grant, $mixed, $spend]];

        $result = $this->service()->import();

        $this->assertNull($this->row($grant));
        $this->assertNull($this->row($spend));
        $this->assertSame('12.50', $this->row($mixed)->amount);
        $this->assertSame(1, $result['donations']);
    }

    public function test_a_voided_gift_is_marked_and_its_donation_left_for_a_person(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();
        $donationId = $this->row($t)->donationid;

        $t['Status'] = 'DELETED';
        $this->pages = [[$t]];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::VOIDED, $this->row($t)->outcome);
        $this->assertTrue(UserDonation::whereKey($donationId)->exists());
    }

    public function test_a_voided_gift_never_seen_before_is_ignored(): void
    {
        $t = $this->transaction(['Status' => 'VOIDED']);
        $this->pages = [[$t]];

        $this->service()->import();

        $this->assertNull($this->row($t));
    }

    public function test_reads_every_page(): void
    {
        $first = [];
        for ($i = 0; $i < 100; $i++) {
            $first[] = $this->transaction();
        }
        $last = $this->transaction();
        $this->pages = [$first, [$last]];

        $result = $this->service()->import();

        $this->assertSame(101, $result['seen']);
        $this->assertNotNull($this->row($last));
    }

    public function test_reads_from_where_the_last_run_got_to(): void
    {
        $this->pages = [[$this->transaction()]];
        $this->service()->import();
        $this->assertSame('2026-12-02T09:00:00+00:00', $this->config->readPlain(XeroDonationImportService::SINCE_KEY)['at']);

        $this->requests = [];
        $this->pages = [];
        $this->service()->import();

        $sinces = collect($this->requests)->filter(fn ($r) => str_contains($r->url(), '/BankTransactions'))->map(fn ($r) => $r->header('If-Modified-Since')[0]);
        $this->assertSame(['2026-12-02T08:00:00'], $sinces->values()->all());
    }

    public function test_the_first_run_reads_back_the_configured_days(): void
    {
        Carbon::setTestNow('2026-12-07 12:00:00');
        config(['freegle.xero.first_run_days' => 30]);

        $this->service()->import();

        $request = collect($this->requests)->first(fn ($r) => str_contains($r->url(), '/BankTransactions'));
        $this->assertSame('2026-11-07T12:00:00', $request->header('If-Modified-Since')[0]);
        $this->assertSame('tenant-1', $request->header('xero-tenant-id')[0]);
        $this->assertSame('Bearer access-1', $request->header('Authorization')[0]);
        Carbon::setTestNow();
    }

    public function test_dry_run_writes_nothing(): void
    {
        $email = $this->donorEmail();
        $this->createTestUser(['email_preferred' => $email]);
        config(['freegle.xero.write_donations' => true]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];

        $result = $this->service()->import(null, true);

        $this->assertSame(['matched' => 1], $result['outcomes']);
        $this->assertNull($this->row($t));
        $this->assertNull($this->config->readPlain(XeroDonationImportService::SINCE_KEY));
        $this->assertFalse(UserDonation::where('TransactionID', 'Xero ' . $t['BankTransactionID'])->exists());
    }

    public function test_with_no_account_codes_it_still_reads_so_the_login_stays_alive(): void
    {
        config(['freegle.xero.donation_account_codes' => ' ']);
        $t = $this->transaction();
        $this->pages = [[$t]];

        $result = $this->service()->import();

        $this->assertTrue($result['skipped']);
        $this->assertNull($this->row($t));
        $this->assertNotEmpty(collect($this->requests)->filter(fn ($r) => str_contains($r->url(), '/BankTransactions')));
    }

    public function test_only_asks_for_contacts_it_needs(): void
    {
        $withEmail = $this->transaction(['Contact' => ['EmailAddress' => $this->donorEmail()]]);
        $without = $this->transaction();
        $notDonation = $this->transaction([], ['AccountCode' => '400']);
        $this->pages = [[$withEmail, $without, $notDonation]];

        $this->service()->import();

        $contactCalls = collect($this->requests)->filter(fn ($r) => str_contains($r->url(), '/Contacts'))->values();
        $this->assertCount(1, $contactCalls);
        parse_str((string) parse_url($contactCalls[0]->url(), PHP_URL_QUERY), $q);
        $this->assertSame($without['Contact']['ContactID'], $q['IDs']);
    }

    public function test_link_refuses_an_unknown_transaction_or_member(): void
    {
        $t = $this->transaction();
        $this->pages = [[$t]];
        $this->service()->import();

        try {
            $this->service()->link('no-such-id', 1);
            $this->fail('expected a refusal');
        } catch (XeroException $e) {
            $this->assertStringContainsString('no-such-id', $e->getMessage());
        }

        $this->expectExceptionMessage('no live member');
        $this->service()->link($t['BankTransactionID'], 999999999);
    }

    public function test_link_with_writing_on_records_the_donation(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $user = $this->createTestUser();
        $t = $this->transaction();
        $this->pages = [[$t]];
        $this->service()->import();

        $row = $this->service()->link($t['BankTransactionID'], $user->id);

        $this->assertSame(XeroBankTransaction::RECORDED, $row->outcome);
        $this->assertSame($user->id, UserDonation::find($row->donationid)->userid);

        $this->expectExceptionMessage('already a donation');
        $this->service()->link($t['BankTransactionID'], $user->id);
    }

    private function handEntry(int $userId, string $email, string $when, float $amount, ?string $transactionId = 'hand'): UserDonation
    {
        return UserDonation::create([
            'userid' => $userId, 'Payer' => $email, 'PayerDisplayName' => 'A Donor', 'timestamp' => $when,
            'TransactionID' => $transactionId === null ? null : $transactionId . ' ' . Str::random(8), 'GrossAmount' => $amount,
            'type' => 'External', 'source' => UserDonation::SOURCE_BANK_TRANSFER,
        ]);
    }

    /** Exactly one problem was reported, it holds every one of $words, and it names nobody. */
    private function assertOneReport(array $words, array $private = []): void
    {
        Exceptions::assertReportedCount(1);
        Exceptions::assertReported(function (XeroException $e) use ($words, $private) {
            foreach ($words as $word) {
                $this->assertStringContainsString((string) $word, $e->getMessage());
            }
            // Sentry stores the arguments of every function on the stack as well as the message.
            // print_r of the frames of this service and below it, since a test's own frames hold anything.
            $ours = [];
            foreach ($e->getTrace() as $frame) {
                if (! str_starts_with($frame['class'] ?? '', 'App\\')) {
                    break;
                }
                $ours[] = $frame['args'] ?? [];
            }
            $this->assertNotEmpty($ours);
            foreach ([...$private, 'A Donor', 'FREEGLE GIFT'] as $secret) {
                $this->assertStringNotContainsString($secret, $e->getMessage() . print_r($ours, true));
            }

            return true;
        });
    }

    public function test_a_caf_tag_added_after_recording_takes_the_gift_out_and_says_so(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();
        $donationId = $this->row($t)->donationid;

        Exceptions::fake();
        $t['LineItems'][0]['Tracking'] = [['Name' => 'Source', 'Option' => 'CAF']];
        $this->pages = [[$t]];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::CAF, $this->row($t)->outcome);
        $this->assertOneReport(['CAF', $t['BankTransactionID'], $donationId], [$email]);
        // Left for a person: it may already be in a Gift Aid claim.
        $this->assertTrue(UserDonation::whereKey($donationId)->exists());
    }

    public function test_a_caf_tag_beats_a_hand_link(): void
    {
        $user = $this->createTestUser();
        $t = $this->transaction();
        $this->pages = [[$t]];
        $this->service()->import();
        $this->service()->link($t['BankTransactionID'], $user->id);

        $t['LineItems'][0]['Tracking'] = [['Name' => 'Source', 'Option' => 'CAF']];
        $this->pages = [[$t]];
        $this->service()->import();
        config(['freegle.xero.write_donations' => true]);
        $this->pages = [];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::CAF, $this->row($t)->outcome);
        $this->assertFalse(UserDonation::where('TransactionID', 'Xero ' . $t['BankTransactionID'])->exists());
    }

    public function test_a_gift_voided_and_entered_again_is_not_counted_twice(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $old = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$old]];
        $this->service()->import();
        $donationId = $this->row($old)->donationid;

        $old['Status'] = 'DELETED';
        $again = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$old, $again]];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::VOIDED, $this->row($old)->outcome);
        $this->assertNull($this->row($old)->donationid);
        $this->assertSame(XeroBankTransaction::ALREADY_RECORDED, $this->row($again)->outcome);
        $this->assertSame($donationId, $this->row($again)->donationid);
        $this->assertSame(1, UserDonation::where('userid', $user->id)->count());
    }

    public function test_a_hand_entry_made_while_writes_were_off_is_caught_before_writing(): void
    {
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();
        $this->assertSame(XeroBankTransaction::MATCHED, $this->row($t)->outcome);

        $hand = $this->handEntry($user->id, $email, '2026-12-02 00:00:00', 10.00);
        config(['freegle.xero.write_donations' => true]);
        $this->pages = [];
        $result = $this->service()->import();

        $this->assertSame(0, $result['recorded']);
        $this->assertSame(XeroBankTransaction::ALREADY_RECORDED, $this->row($t)->outcome);
        $this->assertSame($hand->id, $this->row($t)->donationid);
        $this->assertSame(1, UserDonation::where('userid', $user->id)->count());
    }

    public function test_a_hand_entry_with_no_transaction_id_is_still_found(): void
    {
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $hand = $this->handEntry($user->id, $email, '2026-12-01 00:00:00', 10.00, null);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];

        $this->service()->import();

        $this->assertSame($hand->id, $this->row($t)->donationid);
    }

    public function test_a_placeholder_contact_on_an_unidentified_gift_teaches_nothing(): void
    {
        $user = $this->createTestUser();
        $placeholder = (string) Str::uuid();
        $tagged = $this->transaction(['Contact' => ['ContactID' => $placeholder, 'Name' => 'Unknown donor']], ['Tracking' => [['Name' => 'Source', 'Option' => 'Unidentified']]]);
        $this->pages = [[$tagged]];
        $this->service()->import();
        $this->assertNull($this->row($tagged)->contact_id);
        $this->service()->link($tagged['BankTransactionID'], $user->id);

        $later = $this->transaction(['Contact' => ['ContactID' => $placeholder, 'Name' => 'Unknown donor']]);
        $this->pages = [[$later]];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::UNMATCHED, $this->row($later)->outcome);
    }

    public function test_a_contact_linked_to_two_members_matches_neither(): void
    {
        $a = $this->createTestUser();
        $b = $this->createTestUser();
        $shared = (string) Str::uuid();
        $first = $this->transaction(['Contact' => ['ContactID' => $shared]]);
        $second = $this->transaction(['Contact' => ['ContactID' => $shared], 'date' => '2026-12-05']);
        $this->pages = [[$first, $second]];
        $this->service()->import();
        $this->service()->link($first['BankTransactionID'], $a->id);
        $this->service()->link($second['BankTransactionID'], $b->id);

        $third = $this->transaction(['Contact' => ['ContactID' => $shared], 'date' => '2027-01-05']);
        $this->pages = [[$third]];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::UNMATCHED, $this->row($third)->outcome);
    }

    public function test_a_gift_recoded_away_after_recording_is_flagged_and_left_for_a_person(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();
        $donationId = $this->row($t)->donationid;

        Exceptions::fake();
        $t['LineItems'][0]['AccountCode'] = '400';
        $this->pages = [[$t]];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::NOT_DONATION, $this->row($t)->outcome);
        $this->assertOneReport(['not coded as a donation', $donationId], [$email]);
        $this->assertTrue(UserDonation::whereKey($donationId)->exists());
    }

    public function test_a_matched_gift_moved_to_an_excluded_contact_is_never_written(): void
    {
        $email = $this->donorEmail();
        $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();

        $t['Contact']['Name'] = 'Stripe';
        $this->pages = [[$t]];
        $this->service()->import();
        config(['freegle.xero.write_donations' => true]);
        $this->pages = [];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::NOT_DONATION, $this->row($t)->outcome);
        $this->assertFalse(UserDonation::where('TransactionID', 'Xero ' . $t['BankTransactionID'])->exists());
    }

    public function test_since_later_than_the_last_run_does_not_move_the_mark(): void
    {
        $this->config->writePlain(XeroDonationImportService::SINCE_KEY, ['at' => '2026-11-01T00:00:00+00:00']);
        $this->pages = [[$this->transaction()]];

        $this->service()->import(Carbon::parse('2026-12-01'));

        $this->assertSame('2026-11-01T00:00:00+00:00', $this->config->readPlain(XeroDonationImportService::SINCE_KEY)['at']);
    }

    public function test_since_earlier_than_the_last_run_moves_the_mark(): void
    {
        $this->config->writePlain(XeroDonationImportService::SINCE_KEY, ['at' => '2026-11-01T00:00:00+00:00']);
        $this->pages = [[$this->transaction()]];

        $this->service()->import(Carbon::parse('2026-10-01'));

        $this->assertSame('2026-12-02T09:00:00+00:00', $this->config->readPlain(XeroDonationImportService::SINCE_KEY)['at']);
    }

    public function test_a_dry_run_counts_one_hand_entry_against_one_gift(): void
    {
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $this->handEntry($user->id, $email, '2026-12-01 00:00:00', 10.00);
        $a = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $b = $this->transaction(['Contact' => ['EmailAddress' => $email], 'date' => '2026-12-02']);
        $this->pages = [[$a, $b]];

        $result = $this->service()->import(null, true);

        $this->assertSame(['already_recorded' => 1, 'matched' => 1], $result['outcomes']);
    }

    public function test_recording_a_gift_asks_the_donor_about_gift_aid(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];

        $this->service()->import();

        $this->assertTrue(DB::table('users_notifications')->where('touser', $user->id)->where('type', 'GiftAid')->exists());
    }

    public function test_a_donor_with_a_standing_declaration_is_not_asked_again(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        GiftAid::create(['userid' => $user->id, 'period' => GiftAid::PERIOD_FUTURE, 'fullname' => 'A Donor', 'homeaddress' => '1 Street']);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];

        $this->service()->import();

        $this->assertFalse(DB::table('users_notifications')->where('touser', $user->id)->where('type', 'GiftAid')->exists());
    }

    public function test_a_transaction_edited_while_the_pages_are_read_hides_no_other(): void
    {
        // Xero as it behaves: every request is answered from the list as it stands, in the order
        // asked for. The first transaction is edited after page 1 has gone.
        $all = [];
        for ($i = 0; $i < 101; $i++) {
            $all[] = $this->transaction([
                'BankTransactionID' => sprintf('00000000-0000-0000-0000-%012d', $i),
                'UpdatedDateUTC' => '/Date(' . ((Carbon::parse('2026-12-02 09:00:00')->getTimestamp() + $i) * 1000) . '+0000)/',
            ]);
        }
        $this->answer = function (array $q) use (&$all) {
            [$field] = explode(' ', $q['order']);
            $sorted = collect($all)->sortBy($field)->values();
            $page = $sorted->forPage((int) $q['page'], 100)->values()->all();
            $all[0]['UpdatedDateUTC'] = '/Date(' . (Carbon::parse('2026-12-02 12:00:00')->getTimestamp() * 1000) . '+0000)/';

            return Http::response(['BankTransactions' => $page]);
        };

        $this->service()->import();

        $this->assertSame(101, XeroBankTransaction::whereIn('xero_id', array_column($all, 'BankTransactionID'))->count());
    }

    public function test_waits_as_long_as_xero_asks_when_the_calls_for_this_minute_are_used_up(): void
    {
        Sleep::fake();
        $t = $this->transaction();
        $calls = 0;
        $this->answer = function () use ($t, &$calls) {
            return ++$calls === 1
                ? Http::response('', 429, ['Retry-After' => '17', 'X-Rate-Limit-Problem' => 'minute'])
                : Http::response(['BankTransactions' => [$t]]);
        };

        $this->service()->import();

        $this->assertNotNull($this->row($t));
        Sleep::assertSlept(fn ($duration) => (int) $duration->totalSeconds === 17, 1);
    }

    public function test_does_not_wait_hours_for_the_daily_limit(): void
    {
        Sleep::fake();
        $this->answer = fn () => Http::response('', 429, ['Retry-After' => '39000', 'X-Rate-Limit-Problem' => 'day']);

        try {
            $this->service()->import();
            $this->fail('expected XeroException');
        } catch (XeroException $e) {
            $this->assertStringContainsString('HTTP 429', $e->getMessage());
        }
        Sleep::assertNeverSlept();
        $this->assertNull($this->config->readPlain(XeroDonationImportService::SINCE_KEY));
    }

    public function test_a_gift_not_yet_reconciled_waits_and_is_read_again_until_it_is(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $waiting = $this->transaction(['Contact' => ['EmailAddress' => $email], 'IsReconciled' => false]);
        $later = $this->transaction([
            'IsReconciled' => true,
            'UpdatedDateUTC' => '/Date(' . (Carbon::parse('2026-12-04 09:00:00')->getTimestamp() * 1000) . '+0000)/',
        ]);
        $this->pages = [[$waiting, $later]];

        $result = $this->service()->import();

        $this->assertSame(1, $result['unreconciled']);
        $this->assertNull($this->row($waiting));
        $this->assertNotNull($this->row($later));
        $this->assertSame(0, UserDonation::where('userid', $user->id)->count());
        // The next run starts from the waiting gift, not from the newest change.
        $this->assertSame('2026-12-02T09:00:00+00:00', $this->config->readPlain(XeroDonationImportService::SINCE_KEY)['at']);

        // Reconciled, with no change to its UpdatedDateUTC.
        $waiting['IsReconciled'] = true;
        $this->pages = [[$waiting, $later]];
        $result = $this->service()->import();

        $this->assertSame(0, $result['unreconciled']);
        $this->assertSame(XeroBankTransaction::RECORDED, $this->row($waiting)->outcome);
        $this->assertSame('2026-12-04T09:00:00+00:00', $this->config->readPlain(XeroDonationImportService::SINCE_KEY)['at']);
    }

    public function test_only_gifts_are_waited_for(): void
    {
        $this->pages = [[
            $this->transaction(['IsReconciled' => false], ['AccountCode' => '400']),
            $this->transaction(['IsReconciled' => false, 'Status' => 'DELETED']),
            $this->transaction(['IsReconciled' => false, 'Contact' => ['Name' => 'Stripe']]),
        ]];

        $this->assertSame(0, $this->service()->import()['unreconciled']);
    }

    public function test_a_gift_in_another_currency_is_never_recorded_as_pounds(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $euros = $this->transaction(['Contact' => ['EmailAddress' => $email], 'CurrencyCode' => 'EUR', 'CurrencyRate' => 1.15]);
        $pounds = $this->transaction(['Contact' => ['EmailAddress' => $email], 'CurrencyCode' => 'GBP', 'date' => '2026-12-20']);
        $this->pages = [[$euros, $pounds]];

        $this->service()->import();

        $this->assertSame(XeroBankTransaction::FOREIGN_CURRENCY, $this->row($euros)->outcome);
        $this->assertSame(XeroBankTransaction::RECORDED, $this->row($pounds)->outcome);
        $this->assertSame(1, UserDonation::where('userid', $user->id)->count());

        $this->expectExceptionMessage('not in pounds');
        $this->service()->link($euros['BankTransactionID'], $user->id);
    }

    public function test_a_gift_linked_to_a_hand_entry_and_then_voided_is_reported(): void
    {
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $hand = $this->handEntry($user->id, $email, '2026-12-01 00:00:00', 10.00);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();
        $this->assertSame(XeroBankTransaction::ALREADY_RECORDED, $this->row($t)->outcome);

        Exceptions::fake();
        $t['Status'] = 'DELETED';
        $this->pages = [[$t]];
        $this->service()->import(null, true);
        Exceptions::assertNothingReported();

        $this->service()->import();
        $this->service()->import();

        // Once, however often it is read again.
        $this->assertOneReport(['voided in Xero', $hand->id], [$email]);
    }

    public function test_an_amount_or_date_changed_after_recording_is_reported_once(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();
        $donationId = $this->row($t)->donationid;

        Exceptions::fake();
        $this->service()->import();
        Exceptions::assertNothingReported();

        $t['LineItems'][0]['LineAmount'] = 100.00;
        $t['Date'] = '/Date(' . (Carbon::parse('2026-11-30')->getTimestamp() * 1000) . '+0000)/';
        $this->pages = [[$t]];
        $this->service()->import();
        $this->service()->import();

        $this->assertOneReport(['amount, date', $donationId], [$email]);
        $this->assertEquals(10.00, (float) UserDonation::find($donationId)->GrossAmount);
    }

    public function test_a_waiting_gift_follows_a_donor_who_left_and_came_back(): void
    {
        $email = $this->donorEmail();
        $gone = $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();

        DB::table('users_emails')->where('userid', $gone->id)->delete();
        DB::table('users')->where('id', $gone->id)->delete();
        $back = $this->createTestUser(['email_preferred' => $email]);
        config(['freegle.xero.write_donations' => true]);
        $this->pages = [];
        $this->service()->import();

        $this->assertSame(XeroBankTransaction::RECORDED, $this->row($t)->outcome);
        $this->assertSame($back->id, $this->row($t)->userid);
        $this->assertSame($back->id, UserDonation::find($this->row($t)->donationid)->userid);
    }

    public function test_a_waiting_gift_whose_donor_has_gone_does_not_stop_the_others(): void
    {
        [$first, $second] = [$this->donorEmail(), $this->donorEmail()];
        $gone = $this->createTestUser(['email_preferred' => $first]);
        $this->createTestUser(['email_preferred' => $second]);
        $a = $this->transaction(['Contact' => ['EmailAddress' => $first]]);
        $b = $this->transaction(['Contact' => ['EmailAddress' => $second]]);
        $this->pages = [[$a, $b]];
        $this->service()->import();

        DB::table('users_emails')->where('userid', $gone->id)->delete();
        DB::table('users')->where('id', $gone->id)->delete();
        config(['freegle.xero.write_donations' => true]);
        $this->pages = [];
        $result = $this->service()->import();

        $this->assertSame(1, $result['recorded']);
        $this->assertSame(XeroBankTransaction::UNMATCHED, $this->row($a)->outcome);
        $this->assertNull($this->row($a)->userid);
        $this->assertSame(XeroBankTransaction::RECORDED, $this->row($b)->outcome);
    }

    public function test_a_gift_the_database_refuses_is_left_for_the_next_run_and_named_by_id_only(): void
    {
        config(['freegle.xero.write_donations' => true]);
        [$first, $second] = [$this->donorEmail(), $this->donorEmail()];
        $this->createTestUser(['email_preferred' => $first]);
        $this->createTestUser(['email_preferred' => $second]);
        $a = $this->transaction(['Contact' => ['EmailAddress' => $first]]);
        $b = $this->transaction(['Contact' => ['EmailAddress' => $second]]);
        $this->pages = [[$a, $b]];

        Exceptions::fake();
        $refuse = true;
        UserDonation::creating(function (UserDonation $donation) use ($first, &$refuse) {
            if ($refuse && $donation->Payer === $first) {
                throw new QueryException('mysql', 'insert into users_donations (Payer) values (?)', [$first], new \PDOException('Lock wait timeout exceeded'));
            }
        });
        $result = $this->service()->import();

        $this->assertSame(1, $result['recorded']);
        $this->assertSame(XeroBankTransaction::MATCHED, $this->row($a)->outcome);
        $this->assertSame(XeroBankTransaction::RECORDED, $this->row($b)->outcome);
        $this->assertOneReport([$a['BankTransactionID']], [$first]);

        $refuse = false;
        $this->pages = [];
        $this->assertSame(1, $this->service()->import()['recorded']);
        $this->assertSame(XeroBankTransaction::RECORDED, $this->row($a)->outcome);
    }

    public function test_a_failure_part_way_through_keeps_the_place_and_names_nobody(): void
    {
        $email = $this->donorEmail();
        $a = $this->transaction();
        $b = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$a, $b]];
        $refuse = true;
        XeroBankTransaction::creating(function (XeroBankTransaction $row) use ($email, &$refuse) {
            if ($refuse && $row->payer_email === $email) {
                throw new QueryException('mysql', 'insert into xero_bank_transactions (payer_email) values (?)', [$email], new \PDOException('gone away'));
            }
        });

        try {
            $this->service()->import();
            $this->fail('expected XeroException');
        } catch (XeroException $e) {
            $this->assertStringContainsString($b['BankTransactionID'], $e->getMessage());
            $this->assertStringNotContainsString($email, (string) $e);
        }
        $this->assertNull($this->config->readPlain(XeroDonationImportService::SINCE_KEY));

        $refuse = false;
        $this->service()->import();
        $this->assertSame(1, XeroBankTransaction::where('xero_id', $a['BankTransactionID'])->count());
        $this->assertNotNull($this->row($b));
    }

    public function test_a_gift_put_back_with_another_amount_is_not_added_again_and_is_reported(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $t = $this->transaction(['Contact' => ['EmailAddress' => $email]]);
        $this->pages = [[$t]];
        $this->service()->import();
        $t['LineItems'][0]['AccountCode'] = '400';
        $this->pages = [[$t]];
        $this->service()->import();

        Exceptions::fake();
        $t['LineItems'][0] = ['AccountCode' => '200', 'LineAmount' => 20.00] + $t['LineItems'][0];
        $this->pages = [[$t]];
        $result = $this->service()->import();

        $this->assertSame(0, $result['recorded']);
        $this->assertSame(1, UserDonation::where('userid', $user->id)->count());
        $this->assertOneReport(['different member or amount'], [$email]);
    }

    public function test_a_contact_corrected_after_recording_is_reported_and_teaches_nothing(): void
    {
        config(['freegle.xero.write_donations' => true]);
        [$emailA, $emailB] = [$this->donorEmail(), $this->donorEmail()];
        $a = $this->createTestUser(['email_preferred' => $emailA]);
        $b = $this->createTestUser(['email_preferred' => $emailB]);
        $contactB = (string) Str::uuid();
        $first = $this->transaction(['Contact' => ['EmailAddress' => $emailA]]);
        $this->pages = [[$first]];
        $this->service()->import();
        $donationId = $this->row($first)->donationid;

        // The treasurer finds it was B who gave it.
        Exceptions::fake();
        $first['Contact'] = ['ContactID' => $contactB, 'Name' => 'B Donor', 'EmailAddress' => $emailB];
        $this->pages = [[$first]];
        $this->service()->import();
        $this->service()->import();

        $this->assertOneReport(['contact', $donationId], [$emailA, $emailB, 'B Donor']);
        $this->assertSame($a->id, UserDonation::find($donationId)->userid);

        // B's next gift is B's: the first gift's member has not been taken for B's.
        $second = $this->transaction(['Contact' => ['ContactID' => $contactB, 'Name' => 'B Donor', 'EmailAddress' => $emailB], 'date' => '2027-01-01']);
        $this->pages = [[$second]];
        $this->service()->import();

        $this->assertSame($b->id, $this->row($second)->userid);
    }

    public function test_a_contact_corrected_on_a_gift_linked_by_hand_is_reported_and_teaches_nothing(): void
    {
        [$a, $emailB, $contactB] = [$this->createTestUser(), $this->donorEmail(), (string) Str::uuid()];
        $b = $this->createTestUser(['email_preferred' => $emailB]);
        $first = $this->transaction();
        $this->pages = [[$first]];
        $this->service()->import();
        $this->service()->link($first['BankTransactionID'], $a->id);

        Exceptions::fake();
        $first['Contact'] = ['ContactID' => $contactB, 'Name' => 'B Donor', 'EmailAddress' => $emailB];
        $second = $this->transaction(['Contact' => ['ContactID' => $contactB, 'EmailAddress' => $emailB], 'date' => '2027-01-01']);
        $this->pages = [[$first, $second]];
        $this->service()->import();

        $this->assertOneReport(['matched by hand', $a->id], [$emailB]);
        $this->assertSame($a->id, $this->row($first)->userid);
        $this->assertNull($this->row($first)->payer_email);
        $this->assertSame($b->id, $this->row($second)->userid);
    }

    public function test_weekly_gifts_of_one_amount_each_find_their_own_hand_entry(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $user = $this->createTestUser(['email_preferred' => $email]);
        $hand = $gifts = [];
        foreach (['2026-12-01', '2026-12-08', '2026-12-15'] as $day) {
            $hand[] = $this->handEntry($user->id, $email, $day . ' 00:00:00', 10.00)->id;
            $gifts[] = $this->transaction(['Contact' => ['EmailAddress' => $email], 'date' => $day]);
        }
        // Reconciled in the other order.
        $this->pages = [array_reverse($gifts)];

        $this->service()->import();

        $this->assertSame($hand, array_map(fn ($t) => $this->row($t)->donationid, $gifts));
        $this->assertSame(3, UserDonation::where('userid', $user->id)->count());
    }

    public function test_a_payer_with_no_address_is_recorded_under_the_members_own_not_the_name(): void
    {
        config(['freegle.xero.write_donations' => true]);
        $email = $this->donorEmail();
        $withAddress = $this->createTestUser(['email_preferred' => $email]);
        $without = $this->createTestUser();
        DB::table('users_emails')->where('userid', $without->id)->delete();
        $a = $this->transaction(['Contact' => ['Name' => 'J Smith']]);
        $b = $this->transaction(['Contact' => ['Name' => 'J Smith']]);
        $this->pages = [[$a, $b]];
        $this->service()->import();
        $this->service()->link($a['BankTransactionID'], $withAddress->id);
        $this->service()->link($b['BankTransactionID'], $without->id);

        $donationA = UserDonation::find($this->row($a)->donationid);
        $donationB = UserDonation::find($this->row($b)->donationid);
        $this->assertSame([$email, 'J Smith'], [$donationA->Payer, $donationA->PayerDisplayName]);
        $this->assertSame('Xero ' . $b['BankTransactionID'], $donationB->Payer);

        // The nightly tidy-up moves a deleted member's donations to whoever shares their Payer.
        DB::table('users')->where('id', $without->id)->update(['deleted' => now()]);
        app(DonationUserIdBackfillService::class)->backfill();
        $this->assertSame($without->id, $donationB->fresh()->userid);
    }
}
