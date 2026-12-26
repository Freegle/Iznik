<?php

namespace Tests\Unit\Mail;

use App\Mail\Traits\RoadDistances;
use App\Services\Ripple\ReachService;
use App\Support\LocationBlur;
use Tests\TestCase;

/** The distance in an email is to the shown point, as it is on the site. */
class EmailDistancesTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        config(['freegle.location_blur_key' => 'a key for the tests']);
    }

    private function mail(): object
    {
        return new class {
            use RoadDistances;

            public function fill(float $lat, float $lng, iterable $messages): void
            {
                $this->fillRoadMiles($lat, $lng, $messages);
            }

            public function text(?float $lat, ?float $lng, object $message): ?string
            {
                return $this->distanceText($lat, $lng, $message);
            }
        };
    }

    public function test_the_routing_server_is_asked_about_the_shown_point(): void
    {
        $asked = null;
        $this->mock(ReachService::class)->shouldReceive('driveMetrics')->once()->andReturnUsing(function ($lat, $lng, $targets) use (&$asked) {
            $asked = $targets;

            return [5 => 3.4];
        });
        $mail = $this->mail();
        $post = (object) ['id' => 5, 'fromuser' => 7, 'lat' => 53.4084, 'lng' => -2.9916];
        $mail->fill(53.4, -2.9, [$post, (object) ['id' => 6, 'fromuser' => 7, 'lat' => null, 'lng' => null]]);

        $this->assertSame([5 => LocationBlur::point(7, 53.4084, -2.9916)], $asked);
        $this->assertSame('about 3 miles by road', $mail->text(53.4, -2.9, $post));
    }

    public function test_so_is_the_straight_line_when_the_routing_server_has_no_answer(): void
    {
        // Half a mile from the shown point, on the side away from the stored location.
        $post = (object) ['id' => 5, 'fromuser' => 7, 'lat' => 53.4084, 'lng' => -2.9916];
        [$lat, $lng] = LocationBlur::point(7, 53.4084, -2.9916);
        $away = fn (float $miles) => [
            $lat + ($lat - 53.4084) * $miles * 1609.344 / $this->metres($lat, $lng),
            $lng + ($lng + 2.9916) * $miles * 1609.344 / $this->metres($lat, $lng),
        ];
        [$a, $b] = $away(1.4);
        $this->assertSame('1 miles', $this->mail()->text($a, $b, $post), '1.4 miles from the shown point, and over 1.5 from the stored one');
        $this->assertNull($this->mail()->text(null, null, $post));
        $this->assertNull($this->mail()->text(53.4, -2.9, (object) ['id' => 5, 'fromuser' => 7, 'lat' => null, 'lng' => null]));
    }

    private function metres(float $lat, float $lng): float
    {
        return \App\Support\GreatCircle::distanceMiles(53.4084, -2.9916, $lat, $lng) * 1609.344;
    }
}
