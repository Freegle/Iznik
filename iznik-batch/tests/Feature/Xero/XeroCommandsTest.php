<?php

namespace Tests\Feature\Xero;

use App\Models\XeroBankTransaction;
use App\Services\ConfigTableStore;
use App\Services\Xero\XeroOAuth;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;
use Tests\TestCase;

class XeroCommandsTest extends TestCase
{
    private ConfigTableStore $config;

    protected function setUp(): void
    {
        parent::setUp();
        config([
            'freegle.xero.client_id' => 'client-1',
            'freegle.xero.client_secret' => 'secret-1',
            'freegle.xero.donation_account_codes' => '200',
        ]);
        $this->config = new ConfigTableStore();
        foreach ([XeroOAuth::KEY, XeroOAuth::STATE_KEY, XeroOAuth::CALLBACK_KEY] as $key) {
            $this->config->forget($key);
        }
    }

    private function unmatchedRow(): XeroBankTransaction
    {
        return XeroBankTransaction::create([
            'xero_id' => (string) Str::uuid(), 'payer_name' => 'A Donor', 'reference' => 'GIFT',
            'amount' => 15, 'transaction_date' => '2026-12-01', 'outcome' => XeroBankTransaction::UNMATCHED,
        ]);
    }

    public function test_connect_prints_the_link_to_send(): void
    {
        $this->artisan('xero:connect')
            ->expectsOutputToContain('https://login.xero.com/identity/connect/authorize?')
            ->expectsOutputToContain('Standard or Administrator')
            ->assertSuccessful();

        $this->assertNotNull($this->config->readPlain(XeroOAuth::STATE_KEY));
    }

    public function test_connect_without_app_credentials_fails(): void
    {
        config(['freegle.xero.client_id' => '']);

        $this->artisan('xero:connect')->expectsOutputToContain('XERO_CLIENT_ID')->assertFailed();
    }

    public function test_connect_status(): void
    {
        $this->artisan('xero:connect --status')->expectsOutput('Not connected.')->assertSuccessful();

        $this->config->writeEncrypted(XeroOAuth::KEY, [
            'refresh_token' => 'r', 'tenant_id' => 't', 'tenant_name' => 'Freegle Ltd', 'connected_at' => '2026-12-07T10:00:00+00:00',
        ]);
        $this->artisan('xero:connect --status')
            ->expectsOutput('Connected to Freegle Ltd since 2026-12-07T10:00:00+00:00.')
            ->expectsOutput('Its organisation id, for XERO_TENANT_ID, is t.')
            ->assertSuccessful();
    }

    public function test_finish_connect_with_nothing_waiting_is_quiet(): void
    {
        Http::fake();

        $this->artisan('xero:finish-connect')->doesntExpectOutputToContain('Connected')->assertSuccessful();
        Http::assertNothingSent();
    }

    public function test_finish_connect_reports_a_bad_approval(): void
    {
        $this->config->writePlain(XeroOAuth::STATE_KEY, ['state' => 's', 'created_at' => now()->timestamp]);
        $this->config->writePlain(XeroOAuth::CALLBACK_KEY, ['state' => 's', 'error' => 'access_denied']);

        $this->artisan('xero:finish-connect')->expectsOutputToContain('access_denied')->assertFailed();
    }

    public function test_finish_connect_announces_the_organisation(): void
    {
        $this->config->writePlain(XeroOAuth::STATE_KEY, ['state' => 's', 'created_at' => now()->timestamp]);
        $this->config->writePlain(XeroOAuth::CALLBACK_KEY, ['state' => 's', 'code' => 'c']);
        Http::fake([
            'identity.xero.com/*' => Http::response(['access_token' => 'a', 'refresh_token' => 'r']),
            'api.xero.com/connections' => Http::response([['tenantId' => 't', 'tenantType' => 'ORGANISATION', 'tenantName' => 'Freegle Ltd']]),
        ]);

        $this->artisan('xero:finish-connect')->expectsOutput('Connected to Xero organisation Freegle Ltd.')->assertSuccessful();
    }

    public function test_import_before_anyone_has_connected_is_not_a_failure(): void
    {
        Http::fake();

        $this->artisan('xero:import-donations')->expectsOutputToContain('not connected')->assertSuccessful();
        Http::assertNothingSent();
    }

    public function test_import_after_the_connection_is_lost_fails(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, ['refresh_token' => 'dead', 'tenant_id' => 't', 'access_expires_at' => 0]);
        Http::fake(['identity.xero.com/*' => Http::response(['error' => 'invalid_grant'], 400)]);

        $this->artisan('xero:import-donations')->expectsOutputToContain('has been lost')->assertFailed();
    }

    public function test_import_fails_on_a_xero_outage(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, ['refresh_token' => 'r', 'tenant_id' => 't', 'access_token' => 'a', 'access_expires_at' => now()->addHour()->timestamp]);
        Http::fake(['api.xero.com/*' => Http::response('down', 503)]);

        $this->artisan('xero:import-donations')->expectsOutputToContain('HTTP 503')->assertFailed();
    }

    public function test_import_summarises_and_says_when_writing_is_off(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, ['refresh_token' => 'r', 'tenant_id' => 't', 'access_token' => 'a', 'access_expires_at' => now()->addHour()->timestamp]);
        Http::fake(['api.xero.com/*' => Http::response(['BankTransactions' => [[
            'BankTransactionID' => (string) Str::uuid(), 'Type' => 'RECEIVE', 'Status' => 'AUTHORISED',
            'Contact' => ['Name' => 'A Donor', 'EmailAddress' => 'nobody-' . Str::random(8) . '@example.org'],
            'Date' => '/Date(1764547200000+0000)/', 'LineItems' => [['AccountCode' => '200', 'LineAmount' => 5]],
        ]]])]);

        $this->artisan('xero:import-donations --since=2026-11-01')
            ->expectsOutputToContain('1 donation(s) (unmatched 1)')
            ->expectsOutputToContain('XERO_WRITE_DONATIONS is off')
            ->assertSuccessful();
    }

    public function test_import_with_no_account_codes_says_so(): void
    {
        config(['freegle.xero.donation_account_codes' => '']);
        $this->config->writeEncrypted(XeroOAuth::KEY, ['refresh_token' => 'r', 'tenant_id' => 't', 'access_token' => 'a', 'access_expires_at' => now()->addHour()->timestamp]);
        Http::fake(['api.xero.com/*' => Http::response(['BankTransactions' => []])]);

        $this->artisan('xero:import-donations')->expectsOutputToContain('XERO_DONATION_ACCOUNT_CODES is blank')->assertSuccessful();
    }

    public function test_unmatched_lists_what_needs_a_person(): void
    {
        $row = $this->unmatchedRow();
        Http::fake();

        $this->artisan('xero:import-donations --unmatched')
            ->expectsOutputToContain($row->xero_id)
            ->expectsOutputToContain('xero:link')
            ->assertSuccessful();
        Http::assertNothingSent();
    }

    public function test_unmatched_lists_a_gift_in_another_currency_and_says_why(): void
    {
        $row = $this->unmatchedRow();
        $row->update(['outcome' => XeroBankTransaction::FOREIGN_CURRENCY]);

        // One expectation for the line: a line of output only ever satisfies one.
        $this->artisan('xero:import-donations --unmatched')
            ->expectsOutputToContain('not in pounds')
            ->assertSuccessful();
    }

    public function test_link_matches_by_hand(): void
    {
        $row = $this->unmatchedRow();
        $user = $this->createTestUser();

        $this->artisan("xero:link {$row->xero_id} {$user->id}")
            ->expectsOutput("Linked to member {$user->id}: matched.")
            ->assertSuccessful();
    }

    public function test_link_refuses_an_unknown_transaction(): void
    {
        $this->artisan('xero:link nope 1')->expectsOutputToContain('nope')->assertFailed();
    }
}
