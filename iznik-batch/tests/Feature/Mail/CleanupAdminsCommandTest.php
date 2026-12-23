<?php

namespace Tests\Feature\Mail;

use App\Models\User;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

/**
 * An admin still pending when its sending window closes will never be sent, so its author is
 * told once.
 */
class CleanupAdminsCommandTest extends TestCase
{
    private function noticesTo(User $user): array
    {
        return DB::table('chat_messages')
            ->join('chat_rooms', 'chat_rooms.id', '=', 'chat_messages.chatid')
            ->where('chat_rooms.user1', $user->id)
            ->pluck('chat_messages.message')
            ->all();
    }

    private function admin(User $author, array $extra = []): int
    {
        return DB::table('admins')->insertGetId(array_merge([
            'createdby' => $author->id,
            'created' => now()->subDays(9),
            'subject' => 'Winter appeal '.uniqid(),
            'text' => 'Please donate.',
            'pending' => 1,
        ], $extra));
    }

    public function test_the_author_of_a_pending_admin_that_missed_its_window_is_told_once(): void
    {
        $author = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $this->admin($author);

        $this->artisan('mail:admin:cleanup')->assertSuccessful();
        $this->artisan('mail:admin:cleanup')->assertSuccessful();

        $notices = $this->noticesTo($author);
        $this->assertCount(1, $notices);
        $this->assertStringContainsString('will not be sent', $notices[0]);
    }

    public function test_an_admin_still_in_its_window_or_already_approved_is_not_mentioned(): void
    {
        $author = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $this->admin($author, ['created' => now()->subDays(2)]);
        $this->admin($author, ['pending' => 0]);
        $this->admin($author, ['editedat' => now()->subDay()]);

        $this->artisan('mail:admin:cleanup')->assertSuccessful();

        $this->assertCount(0, $this->noticesTo($author));
    }
}
