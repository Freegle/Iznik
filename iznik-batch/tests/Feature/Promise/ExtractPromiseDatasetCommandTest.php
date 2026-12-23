<?php

namespace Tests\Feature\Promise;

use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\Message;
use App\Services\Promise\DatasetReader;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

/**
 * promise:extract against the database: which rooms and messages are used, who is the giver, and how
 * the rooms are read. Every assertion is about this test's own rooms, so other rows do not matter.
 */
class ExtractPromiseDatasetCommandTest extends TestCase
{
    private string $csv;

    protected function setUp(): void
    {
        parent::setUp();
        $this->csv = sys_get_temp_dir() . '/promise-extract-' . uniqid('', true) . '.csv';
    }

    protected function tearDown(): void
    {
        @unlink($this->csv);
        parent::tearDown();
    }

    /** A post by its owner and a room between the owner and a replier. */
    private function postAndRoom(string $type = Message::TYPE_OFFER, array $roomAttributes = []): array
    {
        $owner = $this->createTestUser();
        $replier = $this->createTestUser();
        $post = $this->createTestMessage($owner, $this->createTestGroup(), ['type' => $type]);

        return [$owner, $replier, $post, $this->createTestChatRoom($replier, $owner, $roomAttributes)];
    }

    /** The replier asks, the owner agrees and promises, the replier says thanks. */
    private function promisedChat(string $type = Message::TYPE_OFFER, array $roomAttributes = []): ChatRoom
    {
        [$owner, $replier, $post, $room] = $this->postAndRoom($type, $roomAttributes);

        $this->createTestChatMessage($room, $replier, ['type' => ChatMessage::TYPE_INTERESTED, 'message' => 'opening words', 'refmsgid' => $post->id]);
        $this->createTestChatMessage($room, $owner, ['message' => 'answer words']);
        $this->createTestChatMessage($room, $owner, ['type' => ChatMessage::TYPE_PROMISED, 'message' => '', 'refmsgid' => $post->id]);
        $this->createTestChatMessage($room, $replier, ['message' => 'closing words']);

        return $room;
    }

    /** Run the command and return its rows for one room as [end_turn => [label, span]]. */
    private function extract(ChatRoom $room, array $options = []): array
    {
        $this->artisan('promise:extract', $options + ['--since' => '1 day ago', '--tolerance' => 0, '--out' => $this->csv])
            ->assertExitCode(0);

        return $this->rowsFor($room);
    }

    private function rowsFor(ChatRoom $room): array
    {
        $data = (new DatasetReader())->read($this->csv);
        $rows = [];
        foreach ($data['groups'] as $i => $roomId) {
            if ($roomId === (int) $room->id) {
                $rows[$data['endTurns'][$i]] = [$data['labels'][$i], $data['samples'][$i]];
            }
        }
        ksort($rows);

        return $rows;
    }

    public function test_an_offer_chat_gives_labelled_rows_with_the_owner_as_giver(): void
    {
        $this->assertSame([
            0 => [0, '[TAKER] opening words'],
            2 => [1, '[TAKER] opening words [GIVER] answer words [TAKER] closing words'],
        ], $this->extract($this->promisedChat()));

        $this->assertSame('600', decoct(fileperms($this->csv) & 0777));
    }

    public function test_a_wanted_chat_has_the_owner_as_taker(): void
    {
        $rows = $this->extract($this->promisedChat(Message::TYPE_WANTED));

        $this->assertSame('[GIVER] opening words [TAKER] answer words [GIVER] closing words', $rows[2][1]);
    }

    public function test_messages_the_other_member_never_saw_are_left_out(): void
    {
        [$owner, $replier, $post, $room] = $this->postAndRoom();

        $this->createTestChatMessage($room, $replier, ['type' => ChatMessage::TYPE_INTERESTED, 'message' => 'seen', 'refmsgid' => $post->id]);
        $this->createTestChatMessage($room, $replier, ['message' => 'removed', 'deleted' => 1]);
        $this->createTestChatMessage($room, $replier, ['message' => 'rejected', 'reviewrejected' => 1]);
        $this->createTestChatMessage($room, $replier, ['message' => 'in review', 'reviewrequired' => 1]);
        $this->createTestChatMessage($room, $replier, ['message' => 'dropped', 'processingsuccessful' => 0]);
        foreach (['held' => 'out of reach', 'released' => 'back in reach'] as $status => $text) {
            $message = $this->createTestChatMessage($room, $replier, ['message' => $text]);
            DB::table('rippling_held_replies')->insert([
                'chatid' => $room->id,
                'chatmsgid' => $message->id,
                'msgid' => $post->id,
                'replieruserid' => $replier->id,
                'status' => $status,
            ]);
        }

        $rows = $this->extract($room);

        $this->assertSame('[TAKER] seen [TAKER] back in reach', end($rows)[1]);
    }

    public function test_a_room_about_two_posts_is_skipped(): void
    {
        [$owner, $replier, $post, $room] = $this->postAndRoom();
        $second = $this->createTestMessage($owner, $this->createTestGroup());
        $this->createTestChatMessage($room, $replier, ['type' => ChatMessage::TYPE_INTERESTED, 'refmsgid' => $post->id]);
        $this->createTestChatMessage($room, $replier, ['type' => ChatMessage::TYPE_INTERESTED, 'refmsgid' => $second->id]);

        $this->assertSame([], $this->extract($room));
    }

    public function test_a_room_whose_post_belongs_to_neither_member_is_skipped(): void
    {
        [, , $post] = $this->postAndRoom();
        [, $replier, , $room] = $this->postAndRoom();
        $this->createTestChatMessage($room, $replier, ['type' => ChatMessage::TYPE_INTERESTED, 'refmsgid' => $post->id]);

        $this->assertSame([], $this->extract($room));
    }

    public function test_a_room_older_than_since_does_not_end_the_run(): void
    {
        $recent = $this->promisedChat();
        // Newer id, older date: the rooms after it still have to be read.
        $old = $this->promisedChat(roomAttributes: ['created' => now()->subYear()]);

        $this->assertNotSame([], $this->extract($recent));
        $this->assertSame([], $this->rowsFor($old));
    }

    public function test_rooms_are_read_in_pages_and_not_one_query_each(): void
    {
        $rooms = [$this->promisedChat(), $this->promisedChat(), $this->promisedChat(), $this->promisedChat()];

        DB::flushQueryLog();
        DB::enableQueryLog();
        $this->extract($rooms[0]);
        $queries = array_column(DB::getQueryLog(), 'query');
        DB::disableQueryLog();

        $from = fn (string $table) => array_filter($queries, fn ($sql) => str_contains($sql, "from `$table`"));
        foreach ($from('chat_rooms') as $sql) {
            $this->assertStringContainsString('limit', $sql);
        }
        $this->assertNotEmpty($from('chat_messages'));
        $this->assertLessThan(count($rooms), count($from('chat_messages')));
        $this->assertLessThan(count($rooms), count($from('messages')));
        foreach ($rooms as $room) {
            $this->assertCount(2, $this->rowsFor($room));
        }
    }

    public function test_a_relative_path_is_under_the_batch_directory_whatever_the_current_directory(): void
    {
        $relative = 'storage/promise/' . basename($this->csv);
        $cwd = getcwd();
        chdir(sys_get_temp_dir());

        try {
            $this->artisan('promise:extract', ['--since' => 'tomorrow', '--out' => $relative])->assertExitCode(0);
            $this->assertFileExists(base_path($relative));
            $this->assertFileDoesNotExist(sys_get_temp_dir() . '/' . $relative);
        } finally {
            chdir($cwd);
            @unlink(base_path($relative));
        }
    }
}
