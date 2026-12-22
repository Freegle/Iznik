<?php

namespace Tests\Unit\Mail;

use App\Mail\Digest\UnifiedDigest;
use App\Models\Group;
use App\Models\User;
use App\Models\UserImage;
use App\Services\UnifiedDigestService;
use Illuminate\Support\Facades\DB;
use Tests\Support\IsolatedSpoolDirectory;
use Tests\TestCase;

/**
 * Each card in a digest shows its poster's avatar and any bulk items. Those used to be looked
 * up once per card, so a 25-post digest asked the database the same question 25 times. They
 * are now loaded for every card at once, so the number of queries must not grow with the
 * number of cards.
 */
class UnifiedDigestCardQueriesTest extends TestCase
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

    /**
     * A daily digest of $cards posts, each by a different poster with a profile image, the
     * first carrying bulk items. Returns the queries run while it was built and rendered,
     * counted per table, and the rendered HTML.
     *
     * @return array{0: array<string,int>, 1: string}
     */
    private function buildDigestAndCount(int $cards): array
    {
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group);

        $posts = collect();
        for ($i = 0; $i < $cards; $i++) {
            $posts->push(['message' => $this->postWithAvatar($group, $i), 'postedToGroups' => [$group->id]]);
        }
        DB::table('messages_bulk_items')->insert([
            ['msgid' => $posts[0]['message']->id, 'position' => 0, 'name' => 'Office desk', 'quantity' => 4, 'condition' => 'Good'],
            ['msgid' => $posts[0]['message']->id, 'position' => 1, 'name' => 'Swivel chair', 'quantity' => 14, 'condition' => 'Used'],
        ]);

        $address = $recipient->email_preferred;

        $counts = ['users_images' => 0, 'messages_bulk_items' => 0, 'users_emails' => 0];
        DB::listen(function ($query) use (&$counts) {
            foreach (array_keys($counts) as $table) {
                if (preg_match('/\bfrom\s+[`"]?' . $table . '[`"]?/i', $query->sql)) {
                    $counts[$table]++;
                }
            }
        });

        $mail = new UnifiedDigest($recipient, $posts, UnifiedDigestService::MODE_DAILY);
        $id = $this->spooler->spool($mail, $address);
        $spooled = json_decode(file_get_contents($this->testSpoolDir . '/pending/' . $id . '.json'), true);

        return [$counts, $spooled['html'] ?? ''];
    }

    private function postWithAvatar(Group $group, int $i)
    {
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);
        UserImage::create(['userid' => $poster->id, 'url' => "https://example.com/avatar{$i}.jpg", 'default' => 1]);

        return $this->createTestMessage($poster, $group, ['subject' => "OFFER: Thing {$i} (Brighton)"])
            ->load(['fromUser', 'attachments', 'groups']);
    }

    public function test_card_lookups_do_not_grow_with_the_number_of_cards(): void
    {
        [$few] = $this->buildDigestAndCount(2);
        [$many, $html] = $this->buildDigestAndCount(8);

        $this->assertSame(1, $many['users_images'], 'every poster avatar comes from one query');
        $this->assertSame(1, $many['messages_bulk_items'], 'every card\'s bulk items come from one query');
        $this->assertSame($few, $many, 'no per-card query: two cards and eight cost the same');

        // The cards still carry what they did.
        $this->assertStringContainsString('Office desk', $html);
        $this->assertStringContainsString('Swivel chair', $html);
    }

    public function test_recipient_address_is_looked_up_once_per_digest(): void
    {
        [$counts] = $this->buildDigestAndCount(3);

        // The digest reads it for the tracking row, the To header and the footer.
        $this->assertLessThanOrEqual(1, $counts['users_emails']);
    }

    public function test_preloaded_profile_image_matches_a_lookup(): void
    {
        $default = $this->createTestUser();
        UserImage::create(['userid' => $default->id, 'url' => 'https://example.com/a.jpg', 'default' => 0]);
        UserImage::create(['userid' => $default->id, 'url' => 'https://example.com/b.jpg', 'default' => 1]);
        UserImage::create(['userid' => $default->id, 'url' => 'https://example.com/c.jpg', 'default' => 1]);

        $lowestId = $this->createTestUser();
        UserImage::create(['userid' => $lowestId->id, 'url' => 'https://example.com/d.jpg', 'default' => 0]);
        UserImage::create(['userid' => $lowestId->id, 'url' => 'https://example.com/e.jpg', 'default' => 0]);

        $hosted = $this->createTestUser();
        $hostedImage = UserImage::create(['userid' => $hosted->id, 'url' => null, 'default' => 1]);

        $none = $this->createTestUser();

        $hidden = $this->createTestUser(['settings' => ['useprofile' => false]]);
        UserImage::create(['userid' => $hidden->id, 'url' => 'https://example.com/f.jpg', 'default' => 1]);

        $users = [$default, $lowestId, $hosted, $none, $hidden];
        $expected = array_map(fn (User $u) => $u->fresh()->getProfileImageUrl(), $users);

        $preloaded = array_map(fn (User $u) => $u->fresh(), $users);
        User::preloadProfileImages($preloaded);

        $queries = 0;
        DB::listen(function ($query) use (&$queries) {
            if (str_contains($query->sql, 'users_images')) {
                $queries++;
            }
        });
        $actual = array_map(fn (User $u) => $u->getProfileImageUrl(), $preloaded);

        $this->assertSame($expected, $actual);
        $this->assertSame('https://example.com/b.jpg', $actual[0]);
        $this->assertSame('https://example.com/d.jpg', $actual[1]);
        $this->assertStringEndsWith("tuimg_{$hostedImage->id}.jpg", $actual[2]);
        $this->assertNull($actual[3]);
        $this->assertNull($actual[4]);
        $this->assertSame(0, $queries, 'a preloaded user asks nothing more');
    }
}
