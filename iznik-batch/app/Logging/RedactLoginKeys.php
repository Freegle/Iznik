<?php

namespace App\Logging;

use App\Support\LoginKeyRedactor;
use Illuminate\Log\Logger;
use Monolog\LogRecord;

/**
 * Tap for the log channels in config/logging.php: hides login keys in every message and its
 * context before any handler writes it. Mail addresses and links reach the logs from many places
 * (incoming mail above all), so this is done once here rather than at each call.
 */
class RedactLoginKeys
{
    public function __invoke(Logger $logger): void
    {
        $logger->getLogger()->pushProcessor(fn (LogRecord $record) => $record->with(
            message: LoginKeyRedactor::text($record->message),
            context: LoginKeyRedactor::values($record->context),
            extra: LoginKeyRedactor::values($record->extra),
        ));
    }
}
