<?php

namespace Tests\Unit\Support;

use App\Support\GreatCircle;
use App\Support\LocationBlur;
use Tests\TestCase;

class LocationBlurTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        config(['freegle.location_blur_key' => 'a key for the tests']);
    }

    /** The API's TestBlurAgreesWithTheBatch has the same figures: the two must give the same answer. */
    public function test_it_agrees_with_the_api(): void
    {
        foreach ([
            [7, 53.4084, -2.9916, '650fff607a2552077b6969997cc9d329e064afe676409a04d9cf65c51bb3e5d7'],
            [0, 51.5074, -0.1278, '45227a53fb17c630f80c9f6148db45f2621aa0d250db315bd3a0f41e125b143e'],
            [123456789, 57.4778, -4.2247, 'fd4739e0e6fcf23012c06fe587d80795f70ca1f33065e3e18b58e1503570c4a3'],
        ] as [$owner, $lat, $lng, $hex]) {
            $this->assertSame($hex, bin2hex(LocationBlur::sum($owner, $lat, $lng)));
        }
        // And the points themselves, to the three decimals the API gives.
        foreach (json_decode(file_get_contents(__DIR__ . '/../../fixtures/shown_points.json'), true) as [$owner, $lat, $lng, $shownLat, $shownLng]) {
            [$a, $b] = LocationBlur::point($owner, $lat, $lng);
            $this->assertEqualsWithDelta($shownLat, $a, 0.0008);
            $this->assertEqualsWithDelta($shownLng, $b, 0.0008);
        }
    }

    public function test_the_point_depends_on_the_key_the_person_and_the_place_and_nothing_else(): void
    {
        $first = LocationBlur::point(7, 53.4084, -2.9916);
        $this->assertSame($first, LocationBlur::point(7, 53.4084, -2.9916));
        $this->assertSame($first, LocationBlur::point(7, 53.408400001, -2.991600001));
        $this->assertNotSame($first, LocationBlur::point(8, 53.4084, -2.9916));
        config(['freegle.location_blur_key' => 'another key']);
        $this->assertNotSame($first, LocationBlur::point(7, 53.4084, -2.9916));
    }

    public function test_points_stay_in_the_ring_and_go_every_way(): void
    {
        $quarter = [0, 0, 0, 0];
        for ($i = 0; $i < 1000; $i++) {
            $lat = 50.1 + ($i % 97) * 0.0917;
            $lng = -5.3 + ($i % 89) * 0.0713;
            [$a, $b] = LocationBlur::point(1000 + $i, $lat, $lng);
            $metres = GreatCircle::distanceMiles($lat, $lng, $a, $b) * 1609.344;
            $this->assertGreaterThan(190, $metres);
            $this->assertLessThan(610, $metres);
            $quarter[($a > $lat ? 1 : 0) + ($b > $lng ? 2 : 0)]++;
        }
        $this->assertGreaterThan(190, min($quarter));
        $this->assertLessThan(310, max($quarter));
    }

    public function test_without_a_key_it_is_a_grid(): void
    {
        config(['freegle.location_blur_key' => '']);
        $this->assertSame([53.41, -2.99], LocationBlur::point(7, 53.4084, -2.9916));
        $this->assertSame([53.41, -2.99], LocationBlur::point(8, 53.4121, -2.9877));
    }

    public function test_a_location_that_cannot_be_real_becomes_the_middle_of_britain(): void
    {
        foreach ([[200.0, 500.0], [NAN, 1.0]] as [$lat, $lng]) {
            [$a, $b] = LocationBlur::point(7, $lat, $lng);
            $this->assertEqualsWithDelta(53.945, $a, 0.01);
            $this->assertEqualsWithDelta(-2.5209, $b, 0.01);
        }
    }
}
