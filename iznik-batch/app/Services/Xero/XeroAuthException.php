<?php

namespace App\Services\Xero;

/**
 * The Xero connection is missing or has been lost, so someone with access to
 * Freegle's Xero has to approve it again (php artisan xero:connect).
 */
class XeroAuthException extends XeroException
{
}
