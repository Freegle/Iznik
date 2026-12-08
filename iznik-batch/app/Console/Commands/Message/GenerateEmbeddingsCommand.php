<?php

namespace App\Console\Commands\Message;

use App\Services\EmbeddingService;
use App\Traits\GracefulShutdown;
use App\Traits\SingleInstanceLock;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Nightly embedding generator — embeds messages that don't yet have a row
 * in messages_embeddings. See RegenerateEmbeddingsCommand for the full
 * rebuild used after recipe or model changes.
 */
#[AsCommand(name: 'embeddings:generate')]
class GenerateEmbeddingsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Vector Embeddings';

    const CRON_TAB_CATEGORY = 'Messages — Index';

    const CRON_TAB_DESCRIPTION = 'Generates vector embeddings for new messages (semantic search)';

    use GracefulShutdown;
    use SingleInstanceLock;

    protected $signature = 'embeddings:generate
                            {--backfill : Process all messages without embeddings}
                            {--limit=500 : Maximum messages to process per run}
                            {--chunk=100 : Messages per embedder invocation}';

    protected $description = 'Generate vector embeddings for live messages missing from messages_embeddings';

    public function handle(EmbeddingService $service): int
    {
        // Each run spawns its own node embedder (~0.4-1GB); on 2026-08-27
        // eleven of these stacked once a run outlived the 5-minute schedule
        // (withoutOverlapping() cannot stop it - see SingleInstanceLock) and
        // 5.5GB of embedders swapped the host to a standstill.
        return $this->runSingleInstance('embeddings:generate:run', 1800, fn (): int => $this->runGuarded($service));
    }

    private function runGuarded(EmbeddingService $service): int
    {
        $this->registerShutdownHandlers();

        $limit = (int) $this->option('limit');
        $chunkSize = max(1, (int) $this->option('chunk'));

        if ($this->option('backfill')) {
            $limit = 50000;
        }

        $totalCount = 0;
        $remaining = $limit;

        while ($remaining > 0) {
            if ($this->shouldAbort()) {
                $this->warn('Aborting due to shutdown signal.');
                break;
            }

            $batchLimit = min($remaining, $chunkSize);

            // keep-raw: LEFT() has no builder method; the rest of this query
            // (join, anti-join, order, limit) would gain nothing from being
            // rebuilt around a lone selectRaw() for that one column.
            $messages = DB::select('
                SELECT ms.msgid, m.subject, LEFT(m.textbody, 500) as body
                FROM messages_spatial ms
                JOIN messages m ON m.id = ms.msgid
                LEFT JOIN messages_embeddings me ON me.msgid = ms.msgid
                WHERE me.msgid IS NULL
                  AND ms.successful = 0
                  AND ms.promised = 0
                ORDER BY ms.arrival DESC
                LIMIT ?
            ', [$batchLimit]);

            if (empty($messages)) {
                break;
            }

            $this->info(sprintf('Processing chunk of %d messages (%d done so far)...', count($messages), $totalCount));

            $count = $service->processMessages($messages);
            if ($count === false) {
                return Command::FAILURE;
            }

            $totalCount += $count;
            $remaining -= count($messages);
        }

        if ($totalCount === 0) {
            $this->info('No messages need embedding.');
        } else {
            $this->info("Generated {$totalCount} embeddings.");
            Log::info('Embedding generation complete', ['count' => $totalCount]);
        }

        return Command::SUCCESS;
    }
}
