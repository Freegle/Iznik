<?php

namespace App\Monitoring;

use Illuminate\Console\Scheduling\Event;
use Illuminate\Console\Scheduling\EventMutex;

/**
 * A scheduler lock that is never held. CronTabRegistry swaps it in while it asks whether an
 * event would run at a given time, so ->withoutOverlapping() does not read as "never runs" for a
 * job whose real lock happens to be held at the moment of publishing.
 */
class NeverHeldEventMutex implements EventMutex
{
    public function create(Event $event)
    {
        return true;
    }

    public function exists(Event $event)
    {
        return false;
    }

    public function forget(Event $event)
    {
    }
}
