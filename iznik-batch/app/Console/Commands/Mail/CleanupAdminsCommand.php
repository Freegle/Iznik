<?php

namespace App\Console\Commands\Mail;

use App\Console\Concerns\OnCronJobsTab;
use App\Services\TakedownService;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Console\Attribute\AsCommand;

#[AsCommand(name: 'mail:admin:cleanup')]
class CleanupAdminsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Admin Mail Cleanup';

    const CRON_TAB_CATEGORY = 'Email — Admin';

    protected $signature = 'mail:admin:cleanup';

    protected $description = 'Tell authors of pending admins that missed their sending window, and delete admins left pending';

    /**
     * Days after which a pending admin is deleted.
     */
    private const STALE_PENDING_DAYS = 31;

    public function handle(TakedownService $takedown): int
    {
        $this->tellAuthorsOfMissedAdmins($takedown);

        $cutoff = now()->subDays(self::STALE_PENDING_DAYS);

        $deleted = DB::table('admins')
            ->where('pending', 1)
            ->whereNull('complete')
            ->where('created', '<', $cutoff)
            ->delete();

        if ($deleted > 0) {
            $this->info("Deleted {$deleted} stale pending admin(s) older than " . self::STALE_PENDING_DAYS . ' days.');
        }

        return Command::SUCCESS;
    }

    /**
     * An admin still pending after its sending window (SendAdminCommand::ADMIN_AGE_DAYS from
     * when it was created, edited or due) will never be sent. Tell its author once, so it is
     * not silently lost. Editing it opens the window again.
     */
    private function tellAuthorsOfMissedAdmins(TakedownService $takedown): void
    {
        $cutoff = now()->subDays(SendAdminCommand::ADMIN_AGE_DAYS)->startOfDay();

        $missed = DB::table('admins')
            ->where('pending', 1)
            ->whereNull('complete')
            ->whereNotNull('createdby')
            ->where('created', '<', $cutoff)
            ->where('created', '>=', now()->subDays(self::STALE_PENDING_DAYS))
            ->where(fn ($q) => $q->whereNull('editedat')->orWhere('editedat', '<=', $cutoff))
            ->where(fn ($q) => $q->whereNull('sendafter')->orWhere('sendafter', '<=', $cutoff))
            ->get(['id', 'createdby', 'subject']);

        foreach ($missed as $admin) {
            $text = "Your ADMIN \"{$admin->subject}\" was not approved within "
                .SendAdminCommand::ADMIN_AGE_DAYS.' days, so it will not be sent. '
                .'If it is still needed, edit it and ask another volunteer to approve it.';

            if (! $takedown->alreadyTold((int) $admin->createdby, $text)) {
                $takedown->tell((int) $admin->createdby, $text);
            }
        }
    }
}
