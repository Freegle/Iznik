<?php

namespace App\Support;

use Illuminate\Support\Facades\Log;

/**
 * Moves a location before it is stored or used anywhere it could be seen.
 *
 * The direction and the distance depend on a key, on whose location it is and on where it is, so the same
 * person and place always move to the same point. The API has the same rule in utils/blur.go, with the same
 * key and distance, and it must stay so: a second point for one person and place is not to be made. Both tests
 * check the same figures. Changing the key moves every point.
 */
class LocationBlur
{
    /** A point moves by between half and one and a half times this, as in the API. */
    private const METRES = 400;

    private static bool $warned = false;

    /**
     * @return array{0:float,1:float} [lat, lng], to four decimals
     */
    public static function point(int $owner, float $lat, float $lng): array
    {
        // Invalid stored coordinates would give NaN. The centre of Britain, as the API uses.
        if (!($lat <= 90 && $lat >= -90 && $lng <= 180 && $lng >= -180)) {
            $lat = 53.945;
            $lng = -2.5209;
        }

        $sum = self::sum($owner, $lat, $lng);
        if ($sum === null) {
            // Without a key, a grid: everybody within half a kilometre or so is at the same point.
            return [round($lat, 2), round($lng, 2)];
        }

        // The square root spreads the points evenly over the ring.
        $direction = 360 * self::unit(substr($sum, 0, 8));
        $distance = self::METRES * sqrt(0.25 + 2 * self::unit(substr($sum, 8, 8)));
        $pos = GreatCircle::getPositionByDistance($distance, $direction, $lat, $lng);

        return [round($pos['lat'], 4), round($pos['lng'], 4)];
    }

    /** The 32 bytes everything is taken from, or null without a key. */
    public static function sum(int $owner, float $lat, float $lng): ?string
    {
        $key = (string) config('freegle.location_blur_key');
        if ($key === '') {
            if (!self::$warned) {
                self::$warned = true;
                Log::error('LOCATION_BLUR_KEY is not set: locations are stored to the nearest kilometre or so');
            }

            return null;
        }

        return hash_hmac('sha256', sprintf('blur1|%d|%.3F|%.3F', $owner, $lat, $lng), $key, true);
    }

    /** Eight bytes as a number from 0 up to 1. */
    private static function unit(string $bytes): float
    {
        return ((unpack('J', $bytes)[1] >> 11) & ((1 << 53) - 1)) / (1 << 53);
    }
}
