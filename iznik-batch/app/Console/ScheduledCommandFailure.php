<?php

namespace App\Console;

use Sentry\Event;
use Sentry\EventHint;

/**
 * The scheduler's report of a scheduled command that exited non-zero.
 *
 * Laravel's ScheduleRunCommand reports "Scheduled command [...] failed with exit code [N]." as a plain \Exception
 * thrown from the same place whichever command failed, so Sentry grouped every command's failures as one issue
 * (BATCH-2V). A real failure, such as data:check-app-releases on 3 December 2026, then hid inside an issue already
 * thousands of events long that could never be resolved. Each command now gets an issue of its own.
 */
final class ScheduledCommandFailure
{
    /**
     * The command the scheduler says failed: the artisan command name when it is one, else the whole command
     * line. Null when $e is not the scheduler's report.
     */
    public static function commandOf(\Throwable $e): ?string
    {
        if (get_class($e) !== \Exception::class
            || ! preg_match('/^Scheduled command \[(.*)\] failed with exit code \[-?\d+\]\.$/s', $e->getMessage(), $m)) {
            return null;
        }

        if (preg_match("/(?:^|\\s)'?artisan'?\\s+'?([^\\s']+)/", $m[1], $artisan)) {
            return $artisan[1];
        }

        return trim($m[1]);
    }

    /** Sentry before_send (config/sentry.php): one issue per failing scheduled command. */
    public static function beforeSend(Event $event, ?EventHint $hint = null): ?Event
    {
        $command = $hint?->exception === null ? null : self::commandOf($hint->exception);

        if ($command !== null) {
            $event->setFingerprint(['scheduled-command-failed', $command]);
        }

        return $event;
    }
}
