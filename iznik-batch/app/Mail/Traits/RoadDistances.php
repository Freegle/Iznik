<?php

namespace App\Mail\Traits;

use App\Services\Ripple\ReachService;
use App\Support\GreatCircle;
use App\Support\LocationBlur;

/**
 * Road-mile distances for email cards, matching the road miles the site shows
 * instead of crow-flies. One batched routing call per email covers every card;
 * any post the engine cannot answer keeps the caller's crow-flies text.
 */
trait RoadDistances
{
    /** @var array<int, float> msgid => road miles */
    protected array $roadMilesByMsgid = [];

    /**
     * One routing call for all of this email's posts. $messages is iterable of
     * objects with id/fromuser/lat/lng. Distances are to the shown point, as on
     * the site: measured to the stored one, they would help to find it.
     */
    protected function fillRoadMiles(?float $userLat, ?float $userLng, iterable $messages): void
    {
        if ($userLat === null || $userLng === null) {
            return;
        }
        $targets = [];
        foreach ($messages as $m) {
            if ($m && $m->lat && $m->lng) {
                $targets[(int) $m->id] = $this->shownPoint($m);
            }
        }
        $this->roadMilesByMsgid = app(ReachService::class)->driveMetrics($userLat, $userLng, $targets);
    }

    /** @return array{0:float,1:float} where a post is shown to other people */
    private function shownPoint(object $message): array
    {
        return LocationBlur::point((int) $message->fromuser, (float) $message->lat, (float) $message->lng);
    }

    /** How far a post is from the recipient: by road when the engine answered for it, else in a straight line. */
    protected function distanceText(?float $userLat, ?float $userLng, object $message): ?string
    {
        $text = $this->roadDistanceText((int) $message->id);
        if ($text !== null || $userLat === null || $userLng === null || !$message->lat || !$message->lng) {
            return $text;
        }
        $miles = GreatCircle::distanceMiles($userLat, $userLng, ...$this->shownPoint($message));

        return $miles < 1 ? '< 1 mile' : round($miles) . ' miles';
    }

    /** "about N miles by road" when the engine answered for this post, else null. */
    protected function roadDistanceText(int $msgid): ?string
    {
        $miles = $this->roadMilesByMsgid[$msgid] ?? null;
        if ($miles === null) {
            return null;
        }

        return $miles < 1 ? '< 1 mile by road' : 'about ' . round($miles) . ' miles by road';
    }
}
