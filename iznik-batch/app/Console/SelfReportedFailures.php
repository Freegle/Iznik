<?php

namespace App\Console;

/**
 * The scheduled commands that send their own failures to Sentry, each as the specific problem, and exit
 * non-zero only so the cron tab shows the run red.
 *
 * When a scheduled command exits non-zero the scheduler reports "Scheduled command [...] failed with exit code
 * [N]." to the exception handler. For these commands that is a second report of something already sent, so it is
 * not sent (bootstrap/app.php). A command run in the background never raises it, so only foreground commands
 * belong here.
 */
final class SelfReportedFailures
{
    /** @var list<string> */
    public const COMMANDS = [
        // Sends each ERROR breach itself; see MonitorScheduledOutcomesCommand.
        'monitor:scheduled-outcomes',
    ];

    /** Whether $e is the scheduler's report of a non-zero exit from one of COMMANDS. */
    public static function alreadyReported(\Throwable $e): bool
    {
        // Laravel's ScheduleRunCommand throws a plain \Exception with this wording.
        if (get_class($e) !== \Exception::class
            || ! preg_match('/^Scheduled command \[(.*)\] failed with exit code \[-?\d+\]\.$/s', $e->getMessage(), $m)) {
            return false;
        }

        foreach (self::COMMANDS as $command) {
            if (preg_match('/(^|[\s\'])'.preg_quote($command, '/').'($|[\s\'])/', $m[1])) {
                return true;
            }
        }

        return false;
    }
}
