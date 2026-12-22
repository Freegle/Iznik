<?php

namespace Tests\Unit\Services;

use App\Mail\Donation\AskForDonation;
use App\Mail\Welcome\WelcomeMail;
use App\Models\UserEmail;
use App\Services\EmailSpoolerService;
use App\Services\Mail\Incoming\BounceService;
use Illuminate\Mail\Mailable;
use Illuminate\Mail\Mailables\Envelope;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Mime\Email;
use Tests\Support\IsolatedSpoolDirectory;
use Tests\TestCase;

class EmailSpoolerServiceTest extends TestCase
{
    use IsolatedSpoolDirectory;

    protected function setUp(): void
    {
        parent::setUp();
        $this->setUpIsolatedSpoolDirectory();
    }

    protected function tearDown(): void
    {
        $this->tearDownIsolatedSpoolDirectory();
        parent::tearDown();
    }

    public function test_spool_creates_pending_file(): void
    {
        $email = $this->uniqueEmail('recipient');
        $mailable = new WelcomeMail($email);

        $id = $this->spooler->spool($mailable, $email, 'welcome');

        $this->assertNotEmpty($id);
        $this->assertFileExists($this->testSpoolDir . '/pending/' . $id . '.json');

        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);
        $this->assertEquals($id, $data['id']);
        // 'to' is now an array of address objects.
        $this->assertEquals($email, $data['to'][0]['address']);
        $this->assertEquals('welcome', $data['email_type']);
        $this->assertEquals(0, $data['attempts']);
    }

    /**
     * Section 11.8 (plan 2026-09-27-lockdown-switch.md): a member-content Mailable's
     * about() is written into the spool file so lockdown:filter-spool can check it later
     * without re-deriving it from the Mailable. WelcomeMail does not implement
     * DescribesMemberContent, so it gets a null about - the "sent as normal" passthrough
     * case LockdownFilterSpoolService relies on.
     */
    public function test_spool_writes_the_about_field_for_a_member_content_mailable(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);
        $message = $this->createTestMessage($user, $group);
        $mailable = new AskForDonation($user, $message->subject, $message->id, $user->id);

        $id = $this->spooler->spool($mailable, $this->uniqueEmail('recipient'), 'ask_for_donation');

        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);
        $this->assertSame([
            'chatmessages' => [],
            'messages' => [$message->id],
            'newsfeed' => [],
            'users' => [$user->id],
        ], $data['about']);
    }

    public function test_spool_writes_a_null_about_for_a_mailable_that_does_not_implement_it(): void
    {
        $email = $this->uniqueEmail('recipient');
        $mailable = new WelcomeMail($email);

        $id = $this->spooler->spool($mailable, $email, 'welcome');

        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);
        $this->assertArrayHasKey('about', $data);
        $this->assertNull($data['about']);
    }

    public function test_spool_stores_email_content(): void
    {
        $email = $this->uniqueEmail('recipient');
        $mailable = new WelcomeMail($email, 'testpass123');

        $id = $this->spooler->spool($mailable, $email);

        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);

        $this->assertArrayHasKey('html', $data);
        $this->assertStringContainsString('Welcome', $data['html']);
        $this->assertArrayHasKey('subject', $data);
    }

    public function test_spool_keeps_attachments_and_the_quoted_original_email(): void
    {
        $email = $this->uniqueEmail('recipient');
        $mailable = new \App\Mail\Alert\AlertMail(
            recipientEmail: $email,
            recipientName: 'Mod',
            fromAddress: 'support@ilovefreegle.org',
            fromName: 'Freegle Support',
            subjectLine: 'About a member',
            htmlBody: '<p>Please look at this.</p>',
            textBody: 'Please look at this.',
            quoted: "Dear Freegle\n<b>not markup</b> & the rest of the member's email",
            requireReply: true,
            files: [['name' => 'screen.png', 'mime' => 'image/png', 'data' => "\x89PNG\r\n\x1a\nfake"]],
        );

        $id = $this->spooler->spool($mailable, $email, 'alert');

        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);
        $this->assertCount(1, $data['attachments']);
        $this->assertSame('screen.png', $data['attachments'][0]['name']);
        $this->assertSame('image/png', $data['attachments'][0]['mime']);
        $this->assertSame("\x89PNG\r\n\x1a\nfake", base64_decode($data['attachments'][0]['content']));
        // Quoted in full and escaped, never read as markup.
        $this->assertStringContainsString('&lt;b&gt;not markup&lt;/b&gt; &amp; the rest of the member', $data['html']);
        $this->assertStringContainsString('A reply is needed', $data['html']);
    }

    public function test_spool_of_a_mailable_with_no_files_has_no_attachments(): void
    {
        $email = $this->uniqueEmail('recipient');
        $id = $this->spooler->spool(new WelcomeMail($email), $email, 'welcome');

        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);
        $this->assertSame([], $data['attachments']);
    }

    public function test_get_backlog_stats_empty_queue(): void
    {
        $stats = $this->spooler->getBacklogStats();

        $this->assertEquals(0, $stats['pending_count']);
        $this->assertEquals(0, $stats['sending_count']);
        $this->assertEquals(0, $stats['failed_count']);
        $this->assertEquals('healthy', $stats['status']);
        $this->assertNull($stats['oldest_pending_at']);
    }

    public function test_get_backlog_stats_with_pending(): void
    {
        $email = $this->uniqueEmail('recipient');
        $mailable = new WelcomeMail($email);

        $this->spooler->spool($mailable, $email);
        $this->spooler->spool($mailable, $email);

        $stats = $this->spooler->getBacklogStats();

        $this->assertEquals(2, $stats['pending_count']);
        $this->assertEquals('healthy', $stats['status']);
        $this->assertNotNull($stats['oldest_pending_at']);
    }

    public function test_spool_refuses_to_promote_a_write_that_did_not_land(): void
    {
        // A 0-byte file in pending/ decodes to nothing and is dropped to failed/
        // with the mail gone - seven were lost that way on 2026-06-11. The UTF-8
        // guard closed the json_encode door; this covers the other one, a write
        // that fails or falls short, which an unchecked rename would promote
        // into a spool entry that looks real and is empty.
        //
        // Points pendingDir at a path that cannot exist rather than chmod'ing a
        // real one: THE SUITE RUNS AS ROOT, and root ignores permission bits, so
        // a chmod 0500 write simply succeeds and the test asserts nothing. (It
        // did exactly that on CI 2026-08-18 - the code was right and the test
        // was wrong.) A missing parent directory fails the write for every user.
        $email = $this->uniqueEmail('shortwrite');

        $ref = new \ReflectionClass($this->spooler);
        $prop = $ref->getProperty('pendingDir');
        $prop->setAccessible(true);
        $original = $prop->getValue($this->spooler);
        $prop->setValue($this->spooler, $this->testSpoolDir . '/no/such/parent/pending');

        try {
            $threw = false;
            try {
                $this->spooler->spool(new WelcomeMail($email), $email);
            } catch (\Throwable $e) {
                $threw = true;
            }
            $this->assertTrue($threw, 'a write that cannot land must throw, not silently spool nothing');

            $this->assertCount(0, glob($original . '/*.json') ?: [], 'must leave no empty spool file behind');
            $this->assertCount(0, glob($original . '/*.tmp') ?: [], 'must not leave a temp file behind either');
        } finally {
            $prop->setValue($this->spooler, $original);
        }
    }

    public function test_worker_id_gives_each_daemon_a_private_claim_area(): void
    {
        $email = $this->uniqueEmail('worker');
        $id = $this->spooler->spool(new WelcomeMail($email), $email);

        $this->spooler->setWorkerId('07');
        $this->spooler->processSpool(limit: 1);

        // The claim must land in the worker's own area, not the shared dir -
        // that separation is what stops a restarting peer reclaiming live mail.
        $this->assertFileDoesNotExist($this->testSpoolDir . '/pending/' . $id . '.json');
        $this->assertDirectoryExists($this->testSpoolDir . '/sending/w07');
    }

    public function test_reclaim_does_not_steal_a_live_peers_in_flight_file(): void
    {
        // THE duplicate-send hazard: worker A restarts while worker B is mid-send.
        // A must not move B's in-flight file back to pending, or it gets sent twice.
        $peer = $this->testSpoolDir . '/sending/w99';
        mkdir($peer, 0755, true);
        $inFlight = $peer . '/mail_p1_peer_inflight.json';
        file_put_contents($inFlight, json_encode(['id' => 'peer', 'to' => []]));
        touch($inFlight); // freshly claimed, as processSpool() stamps it

        $this->spooler->setWorkerId('00');
        $reclaimed = $this->spooler->reclaimOrphanedSending();

        $this->assertEquals(0, $reclaimed, 'a live peer\'s fresh claim must never be reclaimed');
        $this->assertFileExists($inFlight, 'the peer still owns its in-flight file');
    }

    public function test_reclaim_takes_its_own_area_unconditionally(): void
    {
        // Our own predecessor died: no live owner is possible, so recover at once
        // rather than waiting out the sibling age gate.
        $mine = $this->testSpoolDir . '/sending/w00';
        mkdir($mine, 0755, true);
        $orphan = $mine . '/mail_p1_mine_orphan.json';
        file_put_contents($orphan, json_encode(['id' => 'mine', 'to' => []]));

        $this->spooler->setWorkerId('00');
        $reclaimed = $this->spooler->reclaimOrphanedSending();

        $this->assertEquals(1, $reclaimed);
        $this->assertFileExists($this->testSpoolDir . '/pending/mail_p1_mine_orphan.json');
    }

    public function test_reclaim_rescues_a_stale_file_from_a_dead_peer(): void
    {
        // The other half: a worker that died and never came back, or a strand
        // left when numprocs is reduced, must not hold mail forever.
        $dead = $this->testSpoolDir . '/sending/w99';
        mkdir($dead, 0755, true);
        $stranded = $dead . '/mail_p1_dead_peer.json';
        file_put_contents($stranded, json_encode(['id' => 'dead', 'to' => []]));
        touch($stranded, time() - 3600); // idle an hour, past the 30-minute gate

        $this->spooler->setWorkerId('00');
        $reclaimed = $this->spooler->reclaimOrphanedSending();

        $this->assertEquals(1, $reclaimed);
        $this->assertFileExists($this->testSpoolDir . '/pending/mail_p1_dead_peer.json');
    }

    public function test_backlog_stats_counts_in_flight_across_all_worker_areas(): void
    {
        // getBacklogStats is the only in-flight signal there is; reporting 0
        // during an SMTP stall is how a stall gets misdiagnosed.
        mkdir($this->testSpoolDir . '/sending/w00', 0755, true);
        mkdir($this->testSpoolDir . '/sending/w01', 0755, true);
        file_put_contents($this->testSpoolDir . '/sending/w00/a.json', '{}');
        file_put_contents($this->testSpoolDir . '/sending/w01/b.json', '{}');
        file_put_contents($this->testSpoolDir . '/sending/c.json', '{}');

        $stats = $this->spooler->getBacklogStats();

        $this->assertEquals(3, $stats['sending_count'], 'must union flat and per-worker areas');
    }

    public function test_unmapped_mailables_and_filenames_fall_back_to_the_default_band(): void
    {
        // The maps are an optimisation, not a contract: a mailable added later
        // with no entry must keep flowing at normal priority rather than being
        // dropped, starved at the bottom, or promoted above chat.
        $d = EmailSpoolerService::BAND_DEFAULT;

        $this->assertSame($d, $this->spooler->resolvePriorityBand('App\\Mail\\Brand\\NotMappedYet', null));
        $this->assertSame($d, $this->spooler->resolvePriorityBand(null, null));
        $this->assertSame($d, $this->spooler->resolvePriorityBand('', 'a_type_nobody_mapped'));
        $this->assertSame($d, $this->spooler->resolvePriorityBand('NoNamespace', null));

        // Files written before banding existed, and malformed/unknown bands.
        $this->assertSame($d, EmailSpoolerService::bandFromFilename('mail_6a843187f00658.52055901_e10de506.json'));
        $this->assertSame($d, EmailSpoolerService::bandFromFilename('garbage.json'));
        $this->assertSame($d, EmailSpoolerService::bandFromFilename('mail_p7_x.json'));

        // And the ones we do map land where intended.
        $this->assertSame(EmailSpoolerService::BAND_URGENT, $this->spooler->resolvePriorityBand('App\\Mail\\Chat\\ChatNotification', null));
        $this->assertSame(EmailSpoolerService::BAND_HIGH, $this->spooler->resolvePriorityBand('App\\Mail\\Digest\\UnifiedDigest', 'digest_immediate'));
        $this->assertSame($d, $this->spooler->resolvePriorityBand('App\\Mail\\Digest\\UnifiedDigest', 'digest_daily'));
        $this->assertSame(EmailSpoolerService::BAND_LOW, $this->spooler->resolvePriorityBand('App\\Mail\\Event\\EventMail', null));
    }

    public function test_process_spool_drains_a_higher_band_before_a_lower_one(): void
    {
        $email = $this->uniqueEmail('bands');
        $lowId = $this->spooler->spool(new WelcomeMail($email), $email);
        $highId = $this->spooler->spool(new WelcomeMail($email), $email);

        // Re-band by filename: the processor buckets on the prefix alone.
        $low = $this->testSpoolDir . '/pending/mail_p9_zzz_low.json';
        $high = $this->testSpoolDir . '/pending/mail_p1_aaa_high.json';
        rename($this->testSpoolDir . '/pending/' . $lowId . '.json', $low);
        rename($this->testSpoolDir . '/pending/' . $highId . '.json', $high);

        // Only one slot: strict priority must spend it on the urgent band, even
        // though the low-band file was spooled first and sorts later by name.
        $stats = $this->spooler->processSpool(limit: 1);

        $this->assertEquals(1, $stats['processed']);
        $this->assertFileDoesNotExist($high, 'urgent band must be taken first');
        $this->assertFileExists($low, 'low band must wait its turn');
    }

    public function test_process_spool_fails_a_message_with_no_recipient_instead_of_retrying_forever(): void
    {
        // Regression: four MatchedPosts mails spooled 2026-08-06/08 with an
        // empty `to` reached 449k-559k attempts each by 2026-08-18. Symfony
        // throws "An email must have a To, Cc, or Bcc header" before any SMTP
        // conversation, so SmtpFailureClassifier (which only knows SMTP wording)
        // never matched it and every pass put the file straight back in pending.
        // processSpool() takes array_slice(glob(...)), so those files sorted
        // first and burned a slot in EVERY batch until moved out by hand.
        $email = $this->uniqueEmail('norecipient');
        $id = $this->spooler->spool(new WelcomeMail($email), $email);

        // Strip the recipient the way the bad MatchedPosts records had it.
        $pending = $this->testSpoolDir . '/pending/' . $id . '.json';
        $data = json_decode(file_get_contents($pending), true);
        $data['to'] = [];
        $data['cc'] = [];
        $data['bcc'] = [];
        file_put_contents($pending, json_encode($data));

        $stats = $this->spooler->processSpool();

        $this->assertEquals(1, $stats['invalid'], 'a recipient-less message counts as invalid');
        $this->assertEquals(0, $stats['retried'], 'it must NOT be queued for another attempt');
        $this->assertEquals(0, $stats['sent']);

        $this->assertFileDoesNotExist($pending, 'must not return to pending - that is the infinite loop');
        $this->assertFileExists($this->testSpoolDir . '/failed/' . $id . '.json');

        // A second pass must not pick it up again.
        $again = $this->spooler->processSpool();
        $this->assertEquals(0, $again['processed'], 'failed/ is not reprocessed');
    }

    public function test_process_spool_sends_email(): void
    {
        // Don't use Mail::fake() - it interferes with processSpool()'s Mail::html() call.
        // Array mail driver (phpunit.xml) prevents actual sending.

        $email = $this->uniqueEmail('recipient');
        $mailable = new WelcomeMail($email);
        $id = $this->spooler->spool($mailable, $email);

        $stats = $this->spooler->processSpool();

        $this->assertEquals(1, $stats['processed']);
        $this->assertEquals(1, $stats['sent']);
        $this->assertEquals(0, $stats['retried']);
        $this->assertEquals(0, $stats['stuck_alerts']);

        // File should be moved out of pending and stored gzipped in sent/
        // (sent records are write-only + pruned after 7 days, so they are
        // compressed to keep the archive small).
        $this->assertFileDoesNotExist($this->testSpoolDir . '/pending/' . $id . '.json');
        $this->assertFileDoesNotExist($this->testSpoolDir . '/sent/' . $id . '.json');

        $sentFile = $this->testSpoolDir . '/sent/' . $id . '.json.gz';
        $this->assertFileExists($sentFile);

        // The gzipped record must decode back to the original spooled JSON.
        $decoded = json_decode(gzdecode(file_get_contents($sentFile)), true);
        $this->assertIsArray($decoded);
        $this->assertSame($id, $decoded['id']);
    }

    public function test_process_spool_respects_limit(): void
    {
        // Don't use Mail::fake() - it interferes with processSpool()'s Mail::html() call.

        $email = $this->uniqueEmail('recipient');
        $mailable = new WelcomeMail($email);

        // Spool 5 emails.
        for ($i = 0; $i < 5; $i++) {
            $this->spooler->spool($mailable, $email);
        }

        // Process only 2.
        $stats = $this->spooler->processSpool(limit: 2);

        $this->assertEquals(2, $stats['processed']);
        $this->assertEquals(2, $stats['sent']);

        // 3 should still be pending.
        $remaining = glob($this->testSpoolDir . '/pending/*.json');
        $this->assertCount(3, $remaining);
    }

    public function test_cleanup_sent_removes_old_files(): void
    {
        // Don't use Mail::fake() - it interferes with processSpool()'s Mail::html() call.

        $email = $this->uniqueEmail('recipient');
        $mailable = new WelcomeMail($email);

        // Spool and process an email.
        $id = $this->spooler->spool($mailable, $email);
        $this->spooler->processSpool();

        // Backdate the sent file (stored gzipped).
        $sentFile = $this->testSpoolDir . '/sent/' . $id . '.json.gz';
        touch($sentFile, strtotime('-10 days'));

        $deleted = $this->spooler->cleanupSent(daysToKeep: 7);

        $this->assertEquals(1, $deleted);
        $this->assertFileDoesNotExist($sentFile);
    }

    public function test_cleanup_sent_prunes_old_gz_files_and_keeps_recent(): void
    {
        // Explicitly lock the .gz extension handling in cleanupSent: an old
        // gzipped record is pruned, a recent one is kept. Without .gz in the
        // accepted-extension filter these would never be deleted and the sent
        // archive would grow unbounded.
        $oldFile = $this->testSpoolDir . '/sent/old_mail.json.gz';
        file_put_contents($oldFile, gzencode(json_encode(['id' => 'old'])));
        touch($oldFile, strtotime('-10 days'));

        $newFile = $this->testSpoolDir . '/sent/new_mail.json.gz';
        file_put_contents($newFile, gzencode(json_encode(['id' => 'new'])));

        $deleted = $this->spooler->cleanupSent(daysToKeep: 7);

        $this->assertEquals(1, $deleted);
        $this->assertFileDoesNotExist($oldFile);
        $this->assertFileExists($newFile);
    }

    public function test_cleanup_sent_skips_non_json_files(): void
    {
        // Create a non-json file in the sent directory.
        file_put_contents($this->testSpoolDir . '/sent/readme.txt', 'do not delete');

        // Create an old json file that should be deleted.
        $oldFile = $this->testSpoolDir . '/sent/old_mail.json';
        file_put_contents($oldFile, json_encode(['id' => 'old']));
        touch($oldFile, strtotime('-10 days'));

        // Create a recent json file that should be kept.
        $newFile = $this->testSpoolDir . '/sent/new_mail.json';
        file_put_contents($newFile, json_encode(['id' => 'new']));

        $deleted = $this->spooler->cleanupSent(daysToKeep: 7);

        $this->assertEquals(1, $deleted);
        $this->assertFileDoesNotExist($oldFile);
        $this->assertFileExists($newFile);
        $this->assertFileExists($this->testSpoolDir . '/sent/readme.txt');
    }

    public function test_cleanup_sent_handles_many_files(): void
    {
        // Create 500 old files to verify DirectoryIterator handles batches.
        for ($i = 0; $i < 500; $i++) {
            $file = $this->testSpoolDir . '/sent/mail_' . $i . '.json';
            file_put_contents($file, json_encode(['id' => 'mail_' . $i]));
            touch($file, strtotime('-10 days'));
        }

        // Create 5 recent files that should be kept.
        for ($i = 0; $i < 5; $i++) {
            $file = $this->testSpoolDir . '/sent/recent_' . $i . '.json';
            file_put_contents($file, json_encode(['id' => 'recent_' . $i]));
        }

        $deleted = $this->spooler->cleanupSent(daysToKeep: 7);

        $this->assertEquals(500, $deleted);

        // Verify the recent files are still there.
        $remaining = glob($this->testSpoolDir . '/sent/*.json');
        $this->assertCount(5, $remaining);
    }

    public function test_retry_failed_moves_to_pending(): void
    {
        // Create a fake failed email file.
        $id = 'test_failed_' . uniqid();
        $data = [
            'id' => $id,
            'to' => [['address' => $this->uniqueEmail('recipient'), 'name' => '']],
            'from' => [['address' => $this->uniqueEmail('noreply'), 'name' => 'Test']],
            'subject' => 'Test',
            'html' => '<p>Test</p>',
            'attempts' => 3,
            'last_error' => 'Connection failed',
        ];

        file_put_contents(
            $this->testSpoolDir . '/failed/' . $id . '.json',
            json_encode($data)
        );

        $result = $this->spooler->retryFailed($id);

        $this->assertTrue($result);
        $this->assertFileDoesNotExist($this->testSpoolDir . '/failed/' . $id . '.json');
        $this->assertFileExists($this->testSpoolDir . '/pending/' . $id . '.json');

        // Check attempts was reset.
        $retried = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);
        $this->assertEquals(0, $retried['attempts']);
        $this->assertNull($retried['last_error']);
    }

    public function test_retry_all_failed(): void
    {
        // Create multiple fake failed emails.
        for ($i = 0; $i < 3; $i++) {
            $id = 'test_failed_' . $i . '_' . uniqid();
            $data = [
                'id' => $id,
                'to' => [['address' => $this->uniqueEmail('recipient'), 'name' => '']],
                'from' => [['address' => $this->uniqueEmail('noreply'), 'name' => 'Test']],
                'subject' => 'Test ' . $i,
                'html' => '<p>Test</p>',
                'attempts' => 3,
                'last_error' => 'Error ' . $i,
            ];

            file_put_contents(
                $this->testSpoolDir . '/failed/' . $id . '.json',
                json_encode($data)
            );
        }

        $count = $this->spooler->retryAllFailed();

        $this->assertEquals(3, $count);

        $failed = glob($this->testSpoolDir . '/failed/*.json');
        $pending = glob($this->testSpoolDir . '/pending/*.json');

        $this->assertCount(0, $failed);
        $this->assertCount(3, $pending);
    }

    public function test_health_status_warning_on_large_queue(): void
    {
        // Create many pending files to trigger warning status.
        for ($i = 0; $i < 150; $i++) {
            $id = 'test_' . $i . '_' . uniqid();
            $data = [
                'id' => $id,
                'to' => [['address' => $this->uniqueEmail('recipient'), 'name' => '']],
                'created_at' => now()->toIso8601String(),
            ];

            file_put_contents(
                $this->testSpoolDir . '/pending/' . $id . '.json',
                json_encode($data)
            );
        }

        $stats = $this->spooler->getBacklogStats();

        $this->assertEquals(150, $stats['pending_count']);
        $this->assertEquals('warning', $stats['status']);
    }

    /**
     * Test that custom headers added via withSymfonyMessage survive spooling.
     *
     * This is the key test that ensures headers are never lost through the spooler.
     */
    public function test_custom_headers_survive_spooling(): void
    {
        $recipientEmail = $this->uniqueEmail('recipient');
        $fromEmail = $this->uniqueEmail('noreply');

        // Create a test mailable that adds custom headers.
        $mailable = new class($recipientEmail, $fromEmail) extends Mailable {
            public function __construct(private string $recipient, private string $fromAddress)
            {
            }

            public function envelope(): Envelope
            {
                return new Envelope(
                    from: new \Illuminate\Mail\Mailables\Address($this->fromAddress, 'Test Sender'),
                    subject: 'Test with headers',
                );
            }

            public function build(): static
            {
                return $this->html('<p>Test content</p>')
                    ->withSymfonyMessage(function (Email $message) {
                        $headers = $message->getHeaders();
                        $headers->addTextHeader('X-Custom-Test', 'test-value-123');
                        $headers->addTextHeader('X-Another-Header', 'another-value');
                        $headers->addTextHeader('List-Unsubscribe', '<https://example.com/unsubscribe>');
                        $headers->addTextHeader('Feedback-Id', 'test:feedback:id');
                    });
            }
        };

        $id = $this->spooler->spool($mailable, $recipientEmail);

        // Read the spool file and verify headers are captured.
        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);

        $this->assertArrayHasKey('headers', $data);
        $this->assertArrayHasKey('X-Custom-Test', $data['headers']);
        $this->assertEquals('test-value-123', $data['headers']['X-Custom-Test']);
        $this->assertArrayHasKey('X-Another-Header', $data['headers']);
        $this->assertEquals('another-value', $data['headers']['X-Another-Header']);
        $this->assertArrayHasKey('List-Unsubscribe', $data['headers']);
        $this->assertArrayHasKey('Feedback-Id', $data['headers']);
    }

    /**
     * Test that headers are applied when processing the spool.
     */
    public function test_headers_applied_when_sending_from_spool(): void
    {
        // Create a spool file with custom headers.
        $id = 'test_headers_' . uniqid();
        $data = [
            'id' => $id,
            'to' => [['address' => $this->uniqueEmail('recipient'), 'name' => 'Test User']],
            'from' => [['address' => $this->uniqueEmail('noreply'), 'name' => 'Test Sender']],
            'subject' => 'Test Subject',
            'html' => '<p>Test content</p>',
            'text' => 'Test content',
            'headers' => [
                'X-Custom-Header' => 'custom-value',
                'List-Unsubscribe' => '<https://example.com/unsubscribe>',
            ],
            'reply_to' => [['address' => $this->uniqueEmail('reply'), 'name' => 'Reply To']],
            'cc' => [],
            'bcc' => [],
            'created_at' => now()->toIso8601String(),
            'attempts' => 0,
        ];

        file_put_contents(
            $this->testSpoolDir . '/pending/' . $id . '.json',
            json_encode($data)
        );

        // Don't use Mail::fake() - it interferes with processSpool()'s Mail::html() call.

        // Process the spool.
        $stats = $this->spooler->processSpool();

        $this->assertEquals(1, $stats['sent']);

        // Read the sent file to confirm it was processed.
        $sentData = json_decode(gzdecode(file_get_contents($this->testSpoolDir . '/sent/' . $id . '.json.gz')), true);
        $this->assertEquals($id, $sentData['id']);

        // The headers should still be in the data.
        $this->assertArrayHasKey('X-Custom-Header', $sentData['headers']);
        $this->assertArrayHasKey('List-Unsubscribe', $sentData['headers']);
    }

    /**
     * Test that AMP content is preserved through spooling.
     */
    public function test_amp_content_preserved_in_spool(): void
    {
        $recipientEmail = $this->uniqueEmail('recipient');
        $fromEmail = $this->uniqueEmail('noreply');

        // Create a test mailable that includes AMP content.
        $mailable = new class($recipientEmail, $fromEmail) extends Mailable {
            public function __construct(private string $recipient, private string $fromAddress)
            {
            }

            public function envelope(): Envelope
            {
                return new Envelope(
                    from: new \Illuminate\Mail\Mailables\Address($this->fromAddress, 'Test Sender'),
                    subject: 'Test with AMP',
                );
            }

            public function build(): static
            {
                $ampHtml = '<!doctype html><html amp4email><head></head><body>AMP Content</body></html>';

                return $this->html('<p>Regular HTML</p>')
                    ->withSymfonyMessage(function (Email $message) use ($ampHtml) {
                        // Build multipart/alternative with AMP part.
                        $textPart = new \Symfony\Component\Mime\Part\TextPart('Plain text', 'utf-8', 'plain');
                        $ampPart = new \Symfony\Component\Mime\Part\TextPart($ampHtml, 'utf-8', 'x-amp-html');
                        $htmlPart = new \Symfony\Component\Mime\Part\TextPart('<p>Regular HTML</p>', 'utf-8', 'html');
                        $alternativePart = new \Symfony\Component\Mime\Part\Multipart\AlternativePart($textPart, $ampPart, $htmlPart);
                        $message->setBody($alternativePart);
                    });
            }
        };

        $id = $this->spooler->spool($mailable, $recipientEmail);

        // Read the spool file and verify AMP content is captured.
        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);

        $this->assertArrayHasKey('amp_html', $data);
        $this->assertNotNull($data['amp_html']);
        $this->assertStringContainsString('amp4email', $data['amp_html']);
        $this->assertStringContainsString('AMP Content', $data['amp_html']);
    }

    /**
     * Test that reply-to addresses are preserved through spooling.
     */
    public function test_reply_to_preserved_in_spool(): void
    {
        $recipientEmail = $this->uniqueEmail('recipient');
        $fromEmail = $this->uniqueEmail('noreply');
        $replyToEmail = $this->uniqueEmail('reply');

        $mailable = new class($recipientEmail, $fromEmail, $replyToEmail) extends Mailable {
            public function __construct(private string $recipient, private string $fromAddress, private string $replyToAddress)
            {
            }

            public function envelope(): Envelope
            {
                return new Envelope(
                    from: new \Illuminate\Mail\Mailables\Address($this->fromAddress, 'Test Sender'),
                    subject: 'Test with Reply-To',
                    replyTo: [new \Illuminate\Mail\Mailables\Address($this->replyToAddress, 'Reply Handler')],
                );
            }

            public function build(): static
            {
                return $this->html('<p>Test content</p>');
            }
        };

        $id = $this->spooler->spool($mailable, $recipientEmail);

        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);

        $this->assertArrayHasKey('reply_to', $data);
        $this->assertNotEmpty($data['reply_to']);
        $this->assertEquals($replyToEmail, $data['reply_to'][0]['address']);
        $this->assertEquals('Reply Handler', $data['reply_to'][0]['name']);
    }

    /**
     * Test that BCC addresses are preserved through spooling.
     */
    public function test_bcc_preserved_in_spool(): void
    {
        $recipientEmail = $this->uniqueEmail('recipient');
        $fromEmail = $this->uniqueEmail('noreply');
        $bcc1Email = $this->uniqueEmail('bcc1');
        $bcc2Email = $this->uniqueEmail('bcc2');

        $mailable = new class($recipientEmail, $fromEmail, $bcc1Email, $bcc2Email) extends Mailable {
            public function __construct(
                private string $recipient,
                private string $fromAddress,
                private string $bcc1Address,
                private string $bcc2Address
            ) {
            }

            public function envelope(): Envelope
            {
                return new Envelope(
                    from: new \Illuminate\Mail\Mailables\Address($this->fromAddress, 'Test Sender'),
                    subject: 'Test with BCC',
                    bcc: [
                        new \Illuminate\Mail\Mailables\Address($this->bcc1Address, 'BCC User 1'),
                        new \Illuminate\Mail\Mailables\Address($this->bcc2Address, 'BCC User 2'),
                    ],
                );
            }

            public function build(): static
            {
                return $this->html('<p>Test content</p>');
            }
        };

        $id = $this->spooler->spool($mailable, $recipientEmail);

        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);

        $this->assertArrayHasKey('bcc', $data);
        $this->assertNotEmpty($data['bcc']);
        $this->assertCount(2, $data['bcc']);
        $this->assertEquals($bcc1Email, $data['bcc'][0]['address']);
        $this->assertEquals('BCC User 1', $data['bcc'][0]['name']);
        $this->assertEquals($bcc2Email, $data['bcc'][1]['address']);
        $this->assertEquals('BCC User 2', $data['bcc'][1]['name']);
    }

    /**
     * Test that BCC addresses are applied when sending from spool.
     */
    public function test_bcc_applied_when_sending_from_spool(): void
    {
        // Create a spool file with BCC addresses.
        $id = 'test_bcc_send_' . uniqid();
        $data = [
            'id' => $id,
            'to' => [['address' => $this->uniqueEmail('recipient'), 'name' => 'Test User']],
            'from' => [['address' => $this->uniqueEmail('noreply'), 'name' => 'Test Sender']],
            'subject' => 'Test Subject',
            'html' => '<p>Test content</p>',
            'text' => 'Test content',
            'headers' => [],
            'reply_to' => [],
            'cc' => [],
            'bcc' => [
                ['address' => $this->uniqueEmail('bcc1'), 'name' => 'BCC User 1'],
                ['address' => $this->uniqueEmail('bcc2'), 'name' => 'BCC User 2'],
            ],
            'created_at' => now()->toIso8601String(),
            'attempts' => 0,
        ];

        file_put_contents(
            $this->testSpoolDir . '/pending/' . $id . '.json',
            json_encode($data)
        );

        // Don't use Mail::fake() - it interferes with processSpool()'s Mail::html() call.

        // Process the spool.
        $stats = $this->spooler->processSpool();

        $this->assertEquals(1, $stats['sent']);

        // Read the sent file to confirm BCC data is preserved.
        $sentData = json_decode(gzdecode(file_get_contents($this->testSpoolDir . '/sent/' . $id . '.json.gz')), true);
        $this->assertEquals($id, $sentData['id']);
        $this->assertCount(2, $sentData['bcc']);
    }

    /**
     * Test that plain text body is included in non-AMP emails when processing spool.
     *
     * This is critical for email clients like TrashNothing that parse the plain text
     * body of chat notification emails.
     */
    public function test_plain_text_body_included_in_non_amp_emails(): void
    {
        // Create a spool file with both HTML and text content (no AMP).
        $id = 'test_text_body_' . uniqid();
        $plainText = "New message from Test User\n\nHello, this is a test message.\n\nReply: https://example.com/chat/123";
        $htmlContent = '<p>New message from Test User</p><p>Hello, this is a test message.</p><a href="https://example.com/chat/123">Reply</a>';

        $data = [
            'id' => $id,
            'to' => [['address' => $this->uniqueEmail('recipient'), 'name' => 'Test User']],
            'from' => [['address' => $this->uniqueEmail('noreply'), 'name' => 'Test Sender']],
            'subject' => 'Test Subject',
            'html' => $htmlContent,
            'text' => $plainText,
            'amp_html' => null,  // No AMP content.
            'headers' => [],
            'reply_to' => [],
            'cc' => [],
            'bcc' => [],
            'created_at' => now()->toIso8601String(),
            'attempts' => 0,
        ];

        file_put_contents(
            $this->testSpoolDir . '/pending/' . $id . '.json',
            json_encode($data)
        );

        // Capture the sent message to verify the body structure.
        $capturedMessage = null;

        // Use a custom mailer transport to capture the message.
        \Illuminate\Support\Facades\Mail::extend('capture', function () use (&$capturedMessage) {
            return new class($capturedMessage) extends \Symfony\Component\Mailer\Transport\AbstractTransport {
                private mixed $capturedRef;

                public function __construct(&$captured)
                {
                    parent::__construct();
                    $this->capturedRef = &$captured;
                }

                protected function doSend(\Symfony\Component\Mailer\SentMessage $message): void
                {
                    $this->capturedRef = $message->getOriginalMessage();
                }

                public function __toString(): string
                {
                    return 'capture://';
                }
            };
        });

        // Configure the capture mailer and switch to it.
        $originalDriver = config('mail.default');
        config(['mail.mailers.capture' => ['transport' => 'capture']]);
        config(['mail.default' => 'capture']);

        // Clear ALL cached mailers so the new default config takes effect.
        // purge('capture') only clears that specific mailer, not the default.
        \Illuminate\Support\Facades\Mail::forgetMailers();

        // Process the spool.
        $stats = $this->spooler->processSpool();

        // Restore original driver.
        config(['mail.default' => $originalDriver]);

        $this->assertEquals(1, $stats['sent']);

        // Verify the message was captured and has the correct body structure.
        $this->assertNotNull($capturedMessage, 'Message should have been captured');
        $this->assertInstanceOf(Email::class, $capturedMessage);

        // The body should be multipart/alternative with text and HTML parts.
        $body = $capturedMessage->getBody();
        $this->assertInstanceOf(
            \Symfony\Component\Mime\Part\Multipart\AlternativePart::class,
            $body,
            'Email body should be multipart/alternative to include both text and HTML'
        );

        // Verify both parts are present.
        $parts = $body->getParts();
        $this->assertGreaterThanOrEqual(2, count($parts), 'Should have at least text and HTML parts');

        // Find text and HTML parts.
        $hasTextPart = false;
        $hasHtmlPart = false;
        foreach ($parts as $part) {
            if ($part instanceof \Symfony\Component\Mime\Part\TextPart) {
                if ($part->getMediaSubtype() === 'plain') {
                    $hasTextPart = true;
                    $this->assertStringContainsString('Hello, this is a test message', $part->getBody());
                } elseif ($part->getMediaSubtype() === 'html') {
                    $hasHtmlPart = true;
                }
            }
        }

        $this->assertTrue($hasTextPart, 'Email should have a text/plain part');
        $this->assertTrue($hasHtmlPart, 'Email should have a text/html part');
    }

    /**
     * Test that isPermanentSmtpFailure correctly identifies permanent errors.
     */
    public function test_is_permanent_smtp_failure_detects_hard_bounces(): void
    {
        $method = new \ReflectionMethod($this->spooler, 'isPermanentSmtpFailure');
        $method->setAccessible(true);

        // Permanent failures - should return true.
        $this->assertTrue($method->invoke($this->spooler, 'Expected response code "250/251/252" but got code "550", with message "550 5.1.1 User unknown"'));
        $this->assertTrue($method->invoke($this->spooler, 'Expected response code "250/251/252" but got code "501", with message "501 5.1.3 Bad recipient address syntax"'));
        $this->assertTrue($method->invoke($this->spooler, 'Invalid addresses: non-ASCII characters not supported in local-part of email.'));
        $this->assertTrue($method->invoke($this->spooler, 'Expected response code "250/251/252" but got code "553", with message "553 5.1.3 Invalid address"'));
        $this->assertTrue($method->invoke($this->spooler, 'Expected response code "250/251/252" but got code "554", with message "554 Transaction failed"'));
        $this->assertTrue($method->invoke($this->spooler, 'Expected response code "250/251/252" but got code "551", with message "551 User not local"'));
        $this->assertTrue($method->invoke($this->spooler, '550 No such user - 5.2.1 Mailbox disabled'));

        // Transient failures - should return false.
        $this->assertFalse($method->invoke($this->spooler, 'Connection timed out'));
        $this->assertFalse($method->invoke($this->spooler, 'Expected response code "250/251/252" but got code "421", with message "421 Try again later"'));
        $this->assertFalse($method->invoke($this->spooler, 'Expected response code "250/251/252" but got code "450", with message "450 Mailbox busy"'));
        $this->assertFalse($method->invoke($this->spooler, 'Connection refused'));
        $this->assertFalse($method->invoke($this->spooler, 'DNS lookup failed'));
    }

    /**
     * Test that permanent SMTP failures move emails to failed/ and record a bounce.
     */
    public function test_permanent_smtp_failure_moves_to_failed_and_records_bounce(): void
    {
        // Create a test user — createTestUser() already creates a preferred email.
        // Use that email directly so checkAndSuspendUser finds the bounce on the preferred email.
        $user = $this->createTestUser();
        $userEmail = UserEmail::where('userid', $user->id)->where('preferred', 1)->first();

        // Create a spool file addressed to that user's email.
        $id = 'test_bounce_' . uniqid();
        $data = [
            'id' => $id,
            'to' => [['address' => $userEmail->email, 'name' => '']],
            'from' => [['address' => $this->uniqueEmail('noreply'), 'name' => 'Freegle']],
            'subject' => 'Test Subject',
            'html' => '<p>Test</p>',
            'text' => 'Test',
            'headers' => [],
            'reply_to' => [],
            'cc' => [],
            'bcc' => [],
            'created_at' => now()->toIso8601String(),
            'attempts' => 0,
            'last_attempt' => null,
            'last_error' => null,
        ];

        file_put_contents(
            $this->testSpoolDir . '/pending/' . $id . '.json',
            json_encode($data)
        );

        // Mock the Mail facade to throw a permanent SMTP error.
        \Illuminate\Support\Facades\Mail::shouldReceive('html')
            ->once()
            ->andThrow(new \Exception('Expected response code "250/251/252" but got code "550", with message "550 5.1.1 User unknown"'));

        $stats = $this->spooler->processSpool();

        // Email should be in failed/, not pending/.
        $this->assertFileDoesNotExist($this->testSpoolDir . '/pending/' . $id . '.json');
        $this->assertFileExists($this->testSpoolDir . '/failed/' . $id . '.json');
        $this->assertEquals(1, $stats['bounced'] ?? 0);

        // Bounce should be recorded in bounces_emails.
        $bounceCount = DB::table('bounces_emails')
            ->where('emailid', $userEmail->id)
            ->where('permanent', 1)
            ->count();
        $this->assertGreaterThanOrEqual(1, $bounceCount);

        // User should be marked as bouncing (1 permanent bounce = suspension).
        $user->refresh();
        $this->assertEquals(1, $user->bouncing);
    }

    /** Puts an email straight into pending/ and returns its file. */
    private function pendingEmail(string $to, string $from, int $queuedMinutesAgo = 0): string
    {
        $id = 'test_pending_' . uniqid();
        $file = $this->testSpoolDir . '/pending/' . $id . '.json';
        file_put_contents($file, json_encode([
            'id' => $id,
            'to' => [['address' => $to, 'name' => '']],
            'from' => [['address' => $from, 'name' => 'Freegle']],
            'subject' => 'Test Subject',
            'html' => '<p>Test</p>',
            'text' => 'Test',
            'headers' => [],
            'reply_to' => [],
            'cc' => [],
            'bcc' => [],
            'created_at' => now()->subMinutes($queuedMinutesAgo)->toIso8601String(),
            'attempts' => 0,
            'last_attempt' => null,
            'last_error' => null,
        ]));

        return $file;
    }

    public function test_emails_that_keep_failing_raise_one_alert_and_not_again_for_five_minutes(): void
    {
        $noreply = $this->uniqueEmail('noreply');
        // Queued for hours behind a digest, which is not being stuck.
        $files = [
            $this->pendingEmail($this->uniqueEmail('stuck1'), $noreply, 180),
            $this->pendingEmail($this->uniqueEmail('stuck2'), $noreply, 180),
        ];
        \Illuminate\Support\Facades\Mail::shouldReceive('html')->andThrow(new \Exception('Connection refused'));
        $reports = [];
        \Illuminate\Support\Facades\Event::listen(\Illuminate\Log\Events\MessageLogged::class, function ($event) use (&$reports) {
            if ($event->level === 'error' && str_contains($event->message, 'stuck in the spool')) {
                $reports[] = $event->context['count'];
            }
        });

        $this->assertSame(0, $this->spooler->processSpool()['stuck_alerts'], 'one failure is not being stuck');

        $this->travel(6)->minutes();
        $this->assertSame(2, $this->spooler->processSpool()['stuck_alerts']);
        $this->assertSame([2], $reports, 'one report for both');
        $this->assertSame(0, $this->spooler->processSpool()['stuck_alerts'], 'not again straight away');

        $this->travel(6)->minutes();
        $this->assertSame(2, $this->spooler->processSpool()['stuck_alerts'], 'again after five minutes');
        foreach ($files as $file) {
            $this->assertFileExists($file, 'it stays in the queue');
        }
    }

    public function test_a_bad_sender_address_does_not_mark_the_recipient_as_bouncing(): void
    {
        $user = $this->createTestUser();
        $good = UserEmail::where('userid', $user->id)->where('preferred', 1)->value('email');
        $file = $this->pendingEmail($good, "group@example.com\nBcc: x@example.com");

        $this->spooler->processSpool();

        $this->assertFileDoesNotExist($file, 'it can never be sent, so it is not kept in the queue');
        $this->assertFileExists(str_replace('/pending/', '/failed/', $file));
        $this->assertEquals(0, $user->refresh()->bouncing);
    }

    public function test_backlog_stats_say_how_long_the_oldest_email_has_waited(): void
    {
        file_put_contents($this->testSpoolDir . '/pending/old.json', json_encode(['created_at' => now()->subMinutes(90)->toIso8601String()]));

        $stats = $this->spooler->getBacklogStats();

        $this->assertSame(90, $stats['oldest_pending_age_minutes']);
        $this->assertSame('critical', $stats['status']);
    }

    /**
     * Test that transient SMTP failures still retry (move back to pending/).
     */
    public function test_transient_smtp_failure_retries(): void
    {
        $id = 'test_transient_' . uniqid();
        $data = [
            'id' => $id,
            'to' => [['address' => $this->uniqueEmail('recipient'), 'name' => '']],
            'from' => [['address' => $this->uniqueEmail('noreply'), 'name' => 'Freegle']],
            'subject' => 'Test Subject',
            'html' => '<p>Test</p>',
            'text' => 'Test',
            'headers' => [],
            'reply_to' => [],
            'cc' => [],
            'bcc' => [],
            'created_at' => now()->toIso8601String(),
            'attempts' => 0,
            'last_attempt' => null,
            'last_error' => null,
        ];

        file_put_contents(
            $this->testSpoolDir . '/pending/' . $id . '.json',
            json_encode($data)
        );

        // Mock the Mail facade to throw a transient error.
        \Illuminate\Support\Facades\Mail::shouldReceive('html')
            ->once()
            ->andThrow(new \Exception('Connection timed out'));

        $stats = $this->spooler->processSpool();

        // Email should be back in pending/ for retry.
        $this->assertFileExists($this->testSpoolDir . '/pending/' . $id . '.json');
        $this->assertFileDoesNotExist($this->testSpoolDir . '/failed/' . $id . '.json');
        $this->assertEquals(1, $stats['retried']);
        $this->assertEquals(0, $stats['bounced'] ?? 0);
    }

    /**
     * Test that a malformed recipient address — which throws while the message
     * is built, before it is ever written to the spool — records a permanent
     * bounce and is skipped, rather than escaping uncaught and killing the
     * queue task (Sentry BATCH-17 / BATCH-6).
     */
    public function test_spool_records_bounce_when_recipient_address_is_malformed(): void
    {
        // No "@" → Symfony throws RfcComplianceException ("... does not comply
        // with addr-spec of RFC 2822"), which the classifier treats as permanent.
        $malformed = 'kojopoku6_' . uniqid() . '.com';
        $user = $this->createTestUser(['email_preferred' => $malformed]);
        $userEmail = UserEmail::where('email', $malformed)->first();

        $mailable = new WelcomeMail($malformed);

        // Must not throw, and must not spool anything.
        $id = $this->spooler->spool($mailable, $malformed, 'welcome');

        $this->assertSame('', $id);
        $this->assertCount(0, glob($this->testSpoolDir . '/pending/*.json'));

        // Permanent bounce recorded against the offending address.
        $bounceCount = DB::table('bounces_emails')
            ->where('emailid', $userEmail->id)
            ->where('permanent', 1)
            ->count();
        $this->assertGreaterThanOrEqual(1, $bounceCount);

        // User flagged as bouncing (1 permanent bounce = suspension).
        $user->refresh();
        $this->assertEquals(1, $user->bouncing);
    }

    /**
     * Test that a non-permanent build failure (e.g. infra/MJML) still
     * propagates from spool() instead of being silently swallowed.
     */
    public function test_spool_rethrows_non_permanent_build_failure(): void
    {
        $email = $this->uniqueEmail('recipient');

        // A mailable whose build throws a transient/unknown error — not an
        // address problem — must bubble up so it gets noticed, exactly as
        // before this change.
        $mailable = new class($email) extends Mailable {
            public function __construct(private string $recipient) {}

            public function build(): static
            {
                throw new \RuntimeException('MJML compilation failed: Could not resolve host: mjml');
            }
        };

        $this->expectException(\RuntimeException::class);

        $this->spooler->spool($mailable, $email);
    }

    /**
     * Test that a file orphaned in sending/ (left by a process that died
     * mid-send) is reclaimed back to pending/ on startup.
     *
     * The spooler runs single-process (numprocs=1), so at daemon startup
     * nothing is in flight — reclaiming is race-free and lossless.
     */
    public function test_reclaim_orphaned_sending_moves_file_back_to_pending(): void
    {
        // Simulate a process that died after moving the file to sending/.
        $id = 'test_orphan_' . uniqid();
        $data = [
            'id' => $id,
            'to' => [['address' => $this->uniqueEmail('recipient'), 'name' => '']],
            'from' => [['address' => $this->uniqueEmail('noreply'), 'name' => 'Freegle']],
            'subject' => 'Orphaned Subject',
            'html' => '<p>Test</p>',
            'attempts' => 0,
            'created_at' => now()->toIso8601String(),
        ];

        file_put_contents(
            $this->testSpoolDir . '/sending/' . $id . '.json',
            json_encode($data)
        );

        $reclaimed = $this->spooler->reclaimOrphanedSending();

        $this->assertEquals(1, $reclaimed);
        $this->assertFileDoesNotExist($this->testSpoolDir . '/sending/' . $id . '.json');
        $this->assertFileExists($this->testSpoolDir . '/pending/' . $id . '.json');
    }

    /**
     * Test that reclaim is a no-op (returns 0) when sending/ is empty.
     */
    public function test_reclaim_orphaned_sending_noop_when_empty(): void
    {
        $reclaimed = $this->spooler->reclaimOrphanedSending();

        $this->assertEquals(0, $reclaimed);
    }

    /**
     * Test that reclaim handles multiple orphaned files in one pass.
     */
    public function test_reclaim_orphaned_sending_handles_multiple_files(): void
    {
        for ($i = 0; $i < 3; $i++) {
            $id = 'test_orphan_' . $i . '_' . uniqid();
            file_put_contents(
                $this->testSpoolDir . '/sending/' . $id . '.json',
                json_encode(['id' => $id])
            );
        }

        $reclaimed = $this->spooler->reclaimOrphanedSending();

        $this->assertEquals(3, $reclaimed);
        $this->assertCount(0, glob($this->testSpoolDir . '/sending/*.json'));
        $this->assertCount(3, glob($this->testSpoolDir . '/pending/*.json'));
    }

    /**
     * A genuinely unparseable spool file is moved to failed/ and counted as
     * invalid, rather than being silently discarded with no recorded reason.
     */
    public function test_process_spool_moves_unparseable_file_to_failed(): void
    {
        $id = 'test_corrupt_' . uniqid();
        file_put_contents(
            $this->testSpoolDir . '/pending/' . $id . '.json',
            '{not valid json'
        );

        $stats = $this->spooler->processSpool();

        $this->assertEquals(1, $stats['invalid']);
        $this->assertEquals(0, $stats['sent']);
        $this->assertFileDoesNotExist($this->testSpoolDir . '/pending/' . $id . '.json');
        $this->assertFileExists($this->testSpoolDir . '/failed/' . $id . '.json');
    }

    /**
     * spool() without a $to reads the recipient from envelope(). It must not
     * build the mailable to do that, because spool() builds it again.
     */
    public function test_spool_without_to_builds_the_mailable_once(): void
    {
        $recipientEmail = $this->uniqueEmail('recipient');

        $mailable = new class($recipientEmail) extends Mailable {
            public int $builds = 0;

            public function __construct(private string $recipient)
            {
            }

            public function envelope(): Envelope
            {
                return new Envelope(
                    from: new \Illuminate\Mail\Mailables\Address('noreply@ilovefreegle.org', 'Freegle'),
                    to: [new \Illuminate\Mail\Mailables\Address($this->recipient, 'Someone')],
                    subject: 'Built once',
                );
            }

            public function build(): static
            {
                $this->builds++;

                return $this->html('<p>Test content</p>');
            }
        };

        $id = $this->spooler->spool($mailable);

        $this->assertNotEmpty($id);
        $this->assertSame(1, $mailable->builds);

        $data = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);
        $this->assertSame($recipientEmail, $data['to'][0]['address']);
    }

    /**
     * Community News starts its tracking in build() and is spooled without a
     * $to. Each mail must leave exactly one email_tracking row, or half the
     * rows are orphans that can never be opened or clicked.
     */
    public function test_spooled_community_news_mail_has_one_tracking_row(): void
    {
        $user = $this->createTestUser();
        $recipientEmail = $this->uniqueEmail('news');

        $id = $this->spooler->spool(new \App\Mail\CommunityNews\CommunityNewsMail(
            userId: $user->id,
            recipientName: 'Someone',
            recipientEmail: $recipientEmail,
            areaName: 'Testarea',
            intro: 'Some news from near you.',
            items: [[
                'title' => 'A thing is happening',
                'blurb' => 'It is happening soon.',
                'url' => 'https://example.org/thing',
                'source' => 'Example',
                'image' => null,
            ]],
            askUrl: 'https://www.ilovefreegle.org/ask',
            settingsUrl: 'https://www.ilovefreegle.org/settings',
        ));

        $this->assertNotEmpty($id);
        $this->assertSame(1, DB::table('email_tracking')
            ->where('email_type', 'CommunityNews')
            ->where('recipient_email', $recipientEmail)
            ->count());
    }
}
