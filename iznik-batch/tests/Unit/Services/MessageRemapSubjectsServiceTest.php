<?php

namespace Tests\Unit\Services;

use App\Models\Message;
use App\Services\MessageRemapSubjectsService;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class MessageRemapSubjectsServiceTest extends TestCase
{
    protected MessageRemapSubjectsService $service;

    protected function setUp(): void
    {
        parent::setUp();
        $this->service = new MessageRemapSubjectsService();
    }

    public function test_updates_subject_when_location_name_changes(): void
    {
        $user = $this->createTestUser();

        // Create a location with old name, then update it.
        $locationId = DB::table('locations')->insertGetId([
            'name' => 'New Town',
            'type' => 'Polygon',
            'lat' => 51.5,
            'lng' => -0.1,
            'timestamp' => now()->subHours(1),
        ]);

        // Create an item.
        DB::table('items')->insertOrIgnore(['name' => 'sofa']);
        $itemId = DB::table('items')->where('name', 'sofa')->value('id');

        // Create a message with OLD location name in subject.
        $message = Message::create([
            'type' => Message::TYPE_OFFER,
            'fromuser' => $user->id,
            'subject' => 'OFFER: sofa (Old Town)',
            'textbody' => 'A sofa.',
            'source' => 'Platform',
            'date' => now()->subDays(5),
            'arrival' => now()->subDays(5),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'locationid' => $locationId,
        ]);
        DB::table('messages_items')->insertOrIgnore(['msgid' => $message->id, 'itemid' => $itemId]);
        DB::table('messages')->where('id', $message->id)->update([
            'collection' => Message::COLLECTION_APPROVED,
            'arrival' => now()->subDays(5),
        ]);

        $result = $this->service->remapSubjects();

        $updated = DB::table('messages')->where('id', $message->id)->value('subject');
        $this->assertStringContainsString('New Town', $updated);
        $this->assertGreaterThanOrEqual(1, $result['changed']);
    }

    public function test_skips_message_when_location_unchanged(): void
    {
        $user = $this->createTestUser();

        $locationId = DB::table('locations')->insertGetId([
            'name' => 'Same Town',
            'type' => 'Polygon',
            'lat' => 51.5,
            'lng' => -0.1,
            'timestamp' => now()->subHours(1),
        ]);
        DB::table('items')->insertOrIgnore(['name' => 'chair']);
        $itemId = DB::table('items')->where('name', 'chair')->value('id');

        $message = Message::create([
            'type' => Message::TYPE_OFFER,
            'fromuser' => $user->id,
            'subject' => 'OFFER: chair (Same Town)',
            'textbody' => 'A chair.',
            'source' => 'Platform',
            'date' => now()->subDays(5),
            'arrival' => now()->subDays(5),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'locationid' => $locationId,
        ]);
        DB::table('messages_items')->insertOrIgnore(['msgid' => $message->id, 'itemid' => $itemId]);
        DB::table('messages')->where('id', $message->id)->update([
            'collection' => Message::COLLECTION_APPROVED,
            'arrival' => now()->subDays(5),
        ]);

        $result = $this->service->remapSubjects();

        $this->assertEquals(0, $result['changed']);
    }

    public function test_returns_zero_for_old_messages(): void
    {
        $user = $this->createTestUser();

        $locationId = DB::table('locations')->insertGetId([
            'name' => 'Updated Area',
            'type' => 'Polygon',
            'lat' => 51.5,
            'lng' => -0.1,
            'timestamp' => now()->subHours(1),
        ]);

        $message = Message::create([
            'type' => Message::TYPE_OFFER,
            'fromuser' => $user->id,
            'subject' => 'OFFER: lamp (Old Area)',
            'textbody' => 'A lamp.',
            'source' => 'Platform',
            'date' => now()->subDays(91),
            'arrival' => now()->subDays(91),
            'lat' => 51.5074,
            'lng' => -0.1278,
            'locationid' => $locationId,
        ]);
        DB::table('messages')->where('id', $message->id)->update([
            'collection' => Message::COLLECTION_APPROVED,
            'arrival' => now()->subDays(91),
        ]);

        $result = $this->service->remapSubjects();

        $this->assertEquals(0, $result['changed']);
    }

    public function test_leaves_a_trash_nothing_post_with_the_members_own_place_text(): void
    {
        // Trash Nothing asked us not to change the place a member typed. A TN post keeps
        // its title as sent, so a change to the name of the location we mapped it to must
        // not rewrite it.
        $user = $this->createTestUser();

        $locationId = DB::table('locations')->insertGetId([
            'name' => 'Renamed Town',
            'type' => 'Polygon',
            'lat' => 51.5,
            'lng' => -0.1,
            'timestamp' => now()->subHours(1),
        ]);
        DB::table('items')->insertOrIgnore(['name' => 'candles']);
        $itemId = DB::table('items')->where('name', 'candles')->value('id');

        $message = Message::create([
            'type' => Message::TYPE_WANTED,
            'fromuser' => $user->id,
            'subject' => 'WANTED: Candles (Higher Bebington CH63)',
            'textbody' => 'Any candles.',
            'source' => 'Email',
            'sourceheader' => 'TN-API',
            'tnpostid' => 'tn-remap-' . uniqid(),
            'date' => now()->subDays(1),
            'arrival' => now()->subDays(1),
            'lat' => 51.5,
            'lng' => -0.1,
            'locationid' => $locationId,
            'collection' => Message::COLLECTION_APPROVED,
        ]);
        DB::table('messages_items')->insertOrIgnore(['msgid' => $message->id, 'itemid' => $itemId]);

        $this->service->remapSubjects();

        $this->assertSame(
            'WANTED: Candles (Higher Bebington CH63)',
            DB::table('messages')->where('id', $message->id)->value('subject')
        );
    }

    public function test_leaves_a_trash_nothing_post_that_came_by_email_alone_too(): void
    {
        // Trash Nothing asked us not to change the place a member typed. A TN post keeps
        // its title as sent, so a change to the name of the location we mapped it to must
        // not rewrite it.
        $user = $this->createTestUser();

        $locationId = DB::table('locations')->insertGetId([
            'name' => 'Renamed Village',
            'type' => 'Polygon',
            'lat' => 51.5,
            'lng' => -0.1,
            'timestamp' => now()->subHours(1),
        ]);
        DB::table('items')->insertOrIgnore(['name' => 'candles']);
        $itemId = DB::table('items')->where('name', 'candles')->value('id');

        $message = Message::create([
            'type' => Message::TYPE_WANTED,
            'fromuser' => $user->id,
            'subject' => 'WANTED: Candles (Higher Bebington CH63)',
            'textbody' => 'Any candles.',
            'source' => 'Email',
            'sourceheader' => 'TN-Web',
            'tnpostid' => 'tn-remap-mail-' . uniqid(),
            'date' => now()->subDays(1),
            'arrival' => now()->subDays(1),
            'lat' => 51.5,
            'lng' => -0.1,
            'locationid' => $locationId,
            'collection' => Message::COLLECTION_APPROVED,
        ]);
        DB::table('messages_items')->insertOrIgnore(['msgid' => $message->id, 'itemid' => $itemId]);

        $this->service->remapSubjects();

        $this->assertSame(
            'WANTED: Candles (Higher Bebington CH63)',
            DB::table('messages')->where('id', $message->id)->value('subject')
        );
    }
}
