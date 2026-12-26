<?php

namespace App\Console\Commands\Chitchat;

use App\Support\LocationBlur;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Moves ChitChat threads written before the API kept them at the writer's blurred point.
 *
 * Run once every API server has been updated, with --upto set to the newest thread at that moment. The servers are
 * updated one at a time, so the last few threads are a mixture. A shown point has three decimals and a stored
 * location has more, which is how one already moved is known and left alone. How far it has got is kept in `config`.
 */
#[AsCommand(name: 'chitchat:blur-positions')]
class BlurPositionsCommand extends Command
{
    /** The config row holding the last thread done. */
    public const DONE_KEY = 'chitchat_blurred_upto';

    private const CHUNK = 200;

    protected $signature = 'chitchat:blur-positions
                            {--upto= : The newest thread when the last API server was updated (required)}
                            {--dry-run : Say how many would be moved, and move none}
                            {--sleep-ms=50 : Pause between chunks}';

    protected $description = 'Move older ChitChat threads to their writers\' blurred points';

    public function handle(): int
    {
        $upto = (int) $this->option('upto');
        if ($upto <= 0) {
            $this->error('--upto is required: the newest thread when the last API server was updated.');

            return Command::FAILURE;
        }
        if (LocationBlur::sum(0, 0, 0) === null) {
            $this->error('LOCATION_BLUR_KEY is not set, so there is nothing to blur with.');

            return Command::FAILURE;
        }

        $last = (int) (DB::table('config')->where('key', self::DONE_KEY)->value('value') ?? 0);
        // The start is passed in each time. An arrow function keeps the value a variable had when it was made.
        $after = fn (int $from) => DB::table('newsfeed')->where('id', '>', $from)->where('id', '<=', $upto)->whereNotNull('userid')->whereNotNull('position');
        $this->info($after($last)->count() . " to move, from {$last} up to {$upto}.");
        if ($this->option('dry-run')) {
            return Command::SUCCESS;
        }

        $moved = 0;
        do {
            // keep-raw: ST_X, ST_Y and ST_GeomFromText have no builder form.
            $rows = $after($last)->orderBy('id')->limit(self::CHUNK)->select(['id', 'userid'])
                ->selectRaw('ST_Y(position) AS lat, ST_X(position) AS lng')->get();
            if ($rows->isEmpty()) {
                break;
            }
            DB::transaction(function () use ($rows, &$last, &$moved) {
                foreach ($rows as $row) {
                    if (!$this->shown((float) $row->lat, (float) $row->lng)) {
                        [$lat, $lng] = LocationBlur::point((int) $row->userid, (float) $row->lat, (float) $row->lng);
                        DB::update('UPDATE newsfeed SET position = ST_GeomFromText(?, 3857) WHERE id = ?', [sprintf('POINT(%.3F %.3F)', round($lng, 3), round($lat, 3)), $row->id]);
                        $moved++;
                    }
                    $last = (int) $row->id;
                }
                // With the threads themselves, so that a run that dies cannot move one twice.
                DB::table('config')->upsert([['key' => self::DONE_KEY, 'value' => (string) $last]], ['key'], ['value']);
            });
            usleep(max(0, (int) $this->option('sleep-ms')) * 1000);
        } while (true);

        $this->info("Moved {$moved}.");

        return Command::SUCCESS;
    }

    /** Already at a shown point, or nowhere: nothing after the third decimal. */
    private function shown(float $lat, float $lng): bool
    {
        return abs($lat - round($lat, 3)) < 1e-7 && abs($lng - round($lng, 3)) < 1e-7;
    }
}
