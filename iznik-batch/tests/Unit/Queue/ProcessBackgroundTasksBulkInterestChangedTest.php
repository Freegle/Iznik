<?php

namespace Tests\Unit\Queue;

use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\Message;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

/**
 * The bulk_interest_changed task: when the giver changes what somebody asked for on a post with a list of
 * items, that person gets one line in their chat, from the giver, saying what changed.
 */
class ProcessBackgroundTasksBulkInterestChangedTest extends TestCase
{
    private User $giver;
    private User $member;
    private Message $offer;
    private ChatRoom $room;
    private int $chairs;
    private int $desk;

    protected function setUp(): void
    {
        parent::setUp();

        $this->giver = $this->createTestUser();
        $this->member = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->offer = $this->createTestMessage($this->giver, $group);
        $this->room = $this->createTestChatRoom($this->giver, $this->member);
        $this->chairs = $this->item('Office chair', 6, 1);
        $this->desk = $this->item('Desk', 2, 2);
        DB::table('background_tasks')->delete();
    }

    protected function tearDown(): void
    {
        DB::table('background_tasks')->delete();
        parent::tearDown();
    }

    private function item(string $name, int $quantity, int $position): int
    {
        return (int) DB::table('messages_bulk_items')->insertGetId([
            'msgid' => $this->offer->id,
            'position' => $position,
            'name' => $name,
            'quantity' => $quantity,
            'condition' => 'Good',
        ]);
    }

    /** What the member has asked for now: item id => quantity, 0 meaning withdrawn. */
    private function asked(array $quantities): void
    {
        foreach ($quantities as $itemId => $quantity) {
            DB::table('messages_bulk_items_interest')->updateOrInsert(
                ['bulkitemid' => $itemId, 'userid' => $this->member->id],
                [
                    'msgid' => $this->offer->id,
                    'quantity' => $quantity,
                    'state' => $quantity > 0 ? 'Interested' : 'Withdrawn',
                    'chatid' => $this->room->id,
                ]
            );
        }
    }

    private function queue(array $before, string $due = 'now'): void
    {
        DB::table('background_tasks')->insert([
            'task_type' => 'bulk_interest_changed',
            'data' => json_encode([
                'msgid' => $this->offer->id,
                'giverid' => $this->giver->id,
                'userid' => $this->member->id,
                'before' => (object) array_map('intval', $before),
            ]),
            'created_at' => $due === 'now' ? DB::raw('NOW() - INTERVAL 1 SECOND') : DB::raw('NOW() + INTERVAL 60 SECOND'),
        ]);
    }

    private function runQueue(): void
    {
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();
    }

    /** @return array<int, ChatMessage> */
    private function lines(): array
    {
        return ChatMessage::where('chatid', $this->room->id)->where('refmsgid', $this->offer->id)->get()->all();
    }

    public function test_the_member_is_told_what_changed_from_the_giver(): void
    {
        $this->asked([$this->chairs => 2, $this->desk => 1]);
        $this->queue([$this->chairs => 4]);

        $this->runQueue();

        $lines = $this->lines();
        $this->assertCount(1, $lines);
        $this->assertSame($this->giver->id, (int) $lines[0]->userid, 'the line is from the giver');
        $this->assertSame(ChatMessage::TYPE_DEFAULT, $lines[0]->type);
        $this->assertSame(1, (int) $lines[0]->processingrequired, 'it goes through the normal route for a chat message');
        $this->assertSame(
            "I've changed what you asked for: Office chair × 2 (was 4), and Desk × 1 (new).",
            $lines[0]->message
        );
    }

    public function test_nothing_is_sent_when_it_changed_back(): void
    {
        $this->asked([$this->chairs => 4]);
        $this->queue([$this->chairs => 4]);

        $this->runQueue();

        $this->assertCount(0, $this->lines());
        $this->assertSame(0, DB::table('background_tasks')->whereNull('processed_at')->count());
    }

    public function test_several_changes_make_one_line_from_the_first_before(): void
    {
        // First change: 4 chairs down to 3. Second, still waiting: down to 2.
        $this->asked([$this->chairs => 2]);
        $this->queue([$this->chairs => 4]);
        $this->queue([$this->chairs => 3], 'later');

        $this->runQueue();
        $this->assertCount(0, $this->lines(), 'nothing goes while a later change is still waiting');

        DB::table('background_tasks')->whereNull('processed_at')->update(['created_at' => DB::raw('NOW() - INTERVAL 1 SECOND')]);
        $this->runQueue();

        $lines = $this->lines();
        $this->assertCount(1, $lines);
        $this->assertSame("I've changed what you asked for: Office chair × 2 (was 4).", $lines[0]->message);
    }

    public function test_a_request_removed_altogether_says_so(): void
    {
        $this->asked([$this->chairs => 0, $this->desk => 0]);
        $this->queue([$this->chairs => 4, $this->desk => 1]);

        $this->runQueue();

        $lines = $this->lines();
        $this->assertCount(1, $lines);
        $this->assertSame(
            "I've removed what you asked for from this post: Office chair × 4, and Desk × 1.",
            $lines[0]->message
        );
    }

    public function test_one_item_removed_says_so(): void
    {
        $this->asked([$this->chairs => 4, $this->desk => 0]);
        $this->queue([$this->chairs => 4, $this->desk => 1]);

        $this->runQueue();

        $this->assertSame("I've changed what you asked for: Desk removed (was 1).", $this->lines()[0]->message);
    }
}
