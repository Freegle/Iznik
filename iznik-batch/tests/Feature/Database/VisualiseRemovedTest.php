<?php

namespace Tests\Feature\Database;

use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Schema;
use Tests\TestCase;

class VisualiseRemovedTest extends TestCase
{
    public function test_the_table_is_gone(): void
    {
        $this->assertFalse(Schema::hasTable('visualise'));
    }

    public function test_nothing_fills_it(): void
    {
        $this->assertArrayNotHasKey('messages:update-visualise', Artisan::all());
    }
}
