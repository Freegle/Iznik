<?php

namespace Tests\Feature\BulkOffer;

use App\Console\Commands\BulkOffer\ProposeReplyCommand;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

/**
 * bulkoffer:propose-reply stores a drafted outreach reply as a Helper proposal.
 * The mailbox loop passes the reply on standard input, so nothing in it is ever
 * read by a shell.
 */
class ProposeReplyCommandTest extends TestCase
{
    private int $msgid;

    private ?string $stdinFile = null;

    protected function setUp(): void
    {
        parent::setUp();
        $donor = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->msgid = $this->createTestMessage($donor, $group, ['subject' => 'OFFER: Office clearance (Testtown)'])->id;
    }

    protected function tearDown(): void
    {
        ProposeReplyCommand::$stdin = 'php://stdin';
        if ($this->stdinFile && is_file($this->stdinFile)) {
            unlink($this->stdinFile);
        }
        parent::tearDown();
    }

    private function proposedText(): ?string
    {
        $batchid = DB::table('helper_batches')->where('msgid', $this->msgid)->value('id');

        return DB::table('helper_proposals')->where('batchid', $batchid)->value('proposed_text');
    }

    public function test_reads_the_body_from_standard_input_as_plain_text(): void
    {
        $marker = sys_get_temp_dir().'/propose-reply-'.uniqid();
        $body = "Hello, yes the desks are free.\n\$(touch {$marker}) `id` Natalie";
        $this->stdinFile = tempnam(sys_get_temp_dir(), 'stdin');
        file_put_contents($this->stdinFile, $body);
        ProposeReplyCommand::$stdin = $this->stdinFile;

        $this->artisan('bulkoffer:propose-reply', [
            '--msgid' => $this->msgid,
            '--thread' => 'thread-abc',
            '--orgname' => 'Testtown Scouts',
            '--body-file' => '-',
        ])->assertExitCode(0);

        $this->assertSame(trim($body), $this->proposedText());
        $this->assertFileDoesNotExist($marker);
    }

    public function test_refuses_an_empty_body_on_standard_input(): void
    {
        $this->stdinFile = tempnam(sys_get_temp_dir(), 'stdin');
        file_put_contents($this->stdinFile, "  \n");
        ProposeReplyCommand::$stdin = $this->stdinFile;

        $this->artisan('bulkoffer:propose-reply', [
            '--msgid' => $this->msgid,
            '--thread' => 'thread-abc',
            '--body-file' => '-',
        ])->assertExitCode(1);

        $this->assertNull($this->proposedText());
    }

    public function test_still_reads_the_body_from_a_file(): void
    {
        $this->stdinFile = tempnam(sys_get_temp_dir(), 'body');
        file_put_contents($this->stdinFile, 'Drafted reply');

        $this->artisan('bulkoffer:propose-reply', [
            '--msgid' => $this->msgid,
            '--thread' => 'thread-abc',
            '--body-file' => $this->stdinFile,
        ])->assertExitCode(0);

        $this->assertSame('Drafted reply', $this->proposedText());
    }
}
