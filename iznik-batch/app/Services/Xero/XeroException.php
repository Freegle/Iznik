<?php

namespace App\Services\Xero;

use RuntimeException;

/**
 * Something went wrong talking to Xero. The message is written for whoever runs
 * the command, so it says what to do next where there is something to do.
 */
class XeroException extends RuntimeException
{
}
