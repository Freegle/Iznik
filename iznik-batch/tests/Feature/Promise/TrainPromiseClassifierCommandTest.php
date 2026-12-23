<?php

namespace Tests\Feature\Promise;

use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\File;
use Tests\TestCase;

class TrainPromiseClassifierCommandTest extends TestCase
{
    public function test_error_samples_are_printed_under_the_right_heading(): void
    {
        $out = sys_get_temp_dir() . '/promise-train-' . uniqid('', true);

        try {
            // Every row passes a threshold of 0, so every error is a false positive.
            $exit = Artisan::call('promise:train', [
                '--csv' => 'tests/Fixtures/Promise/dataset_fixture.csv',
                '--threshold' => 0,
                '--test-fraction' => 0.5,
                '--out' => $out,
            ]);
            $output = Artisan::output();

            $this->assertSame(0, $exit, $output);
            $this->assertFileExists("$out/report.json");
            $this->assertSame('600', decoct(fileperms("$out/model.phpser") & 0777));
        } finally {
            File::deleteDirectory($out);
        }

        [, $errors] = explode('Sample False Positives:', $output);
        [$falsePositives, $falseNegatives] = explode('Sample False Negatives:', $errors);

        $this->assertStringContainsString('[TAKER]', $falsePositives);
        $this->assertStringNotContainsString('[TAKER]', $falseNegatives);
    }
}
