<?php

namespace Tests\Unit\Database;

use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class VolunteeringLiveIndexTest extends TestCase
{
    /**
     * The query the API uses to find national opportunities (List in iznik-server-go/volunteering/volunteering.go).
     */
    private function nationalOpportunities(): array
    {
        return array_column(DB::select(
            'SELECT DISTINCT volunteering.id FROM volunteering
             LEFT JOIN volunteering_groups ON volunteering.id = volunteering_groups.volunteeringid
             LEFT JOIN volunteering_dates ON volunteering.id = volunteering_dates.volunteeringid
             LEFT JOIN users ON volunteering.userid = users.id
             WHERE volunteering_groups.groupid IS NULL AND (applyby IS NULL OR applyby >= CURDATE())
               AND (end IS NULL OR end >= CURDATE()) AND volunteering.deleted = 0 AND expired = 0
               AND (pending = 0 OR volunteering.userid = 0) AND users.deleted IS NULL
             ORDER BY volunteering.id DESC LIMIT 20'
        ), 'id');
    }

    private function rowsRead(): int
    {
        return array_sum(array_column(DB::select("SHOW SESSION STATUS LIKE 'Handler_read%'"), 'Value'));
    }

    public function test_finding_national_opportunities_does_not_read_the_finished_ones(): void
    {
        $row = ['title' => 'Repair cafe helper', 'location' => 'Edinburgh', 'pending' => 0];
        DB::table('volunteering')->insert(array_fill(0, 300, $row + ['expired' => 1, 'deleted' => 0]));
        DB::table('volunteering')->insert(array_fill(0, 300, $row + ['expired' => 0, 'deleted' => 1]));
        $live = DB::table('volunteering')->insertGetId($row + ['expired' => 0, 'deleted' => 0]);

        $before = $this->rowsRead();
        $found = $this->nationalOpportunities();
        $read = $this->rowsRead() - $before;

        $this->assertContains($live, $found);
        $this->assertLessThan(200, $read);
    }
}
