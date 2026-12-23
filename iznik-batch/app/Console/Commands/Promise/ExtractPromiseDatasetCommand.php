<?php

namespace App\Console\Commands\Promise;

use App\Services\Promise\DatasetExtractor;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Carbon\Carbon;
use Symfony\Component\Console\Attribute\AsCommand;

#[AsCommand(name: 'promise:extract')]
class ExtractPromiseDatasetCommand extends Command
{
    /** Rooms read at a time. No query is wider than this many ids, so none scans the live tables. */
    private const ROOMS_PER_PAGE = 500;

    protected $signature = 'promise:extract {--since=} {--max-rooms=} {--window=8} {--tolerance=1} {--negatives-per-room=} {--out=storage/promise/dataset.csv}';

    protected $description = 'Extract promise dataset from chat rooms';

    private DatasetExtractor $extractor;

    public function __construct()
    {
        parent::__construct();
        $this->extractor = new DatasetExtractor();
    }

    public function handle(): int
    {
        // Parse options
        $since = $this->option('since')
            ? Carbon::parse($this->option('since'))
            : now()->subMonths(6);

        $maxRooms = $this->option('max-rooms') !== null && $this->option('max-rooms') !== ''
            ? (int)$this->option('max-rooms')
            : null;
        $window = (int)$this->option('window');
        $tolerance = (int)$this->option('tolerance');
        $negativesPerRoom = $this->option('negatives-per-room') !== null && $this->option('negatives-per-room') !== ''
            ? (int)$this->option('negatives-per-room')
            : null;
        // A relative path is under iznik-batch wherever the command is run from, so the default is
        // always the directory git ignores.
        $outFile = str_starts_with($this->option('out'), '/') ? $this->option('out') : base_path($this->option('out'));

        // Without this, --max-rooms=0 would read as "no limit".
        if ($maxRooms !== null && $maxRooms < 1) {
            $this->error('--max-rooms must be at least 1 when given');
            return 1;
        }

        if ($window < 1) {
            $this->error('--window must be at least 1');
            return 1;
        }

        if ($tolerance < 0) {
            $this->error('--tolerance must be 0 or more');
            return 1;
        }

        if ($negativesPerRoom !== null && $negativesPerRoom < 1) {
            $this->error('--negatives-per-room must be at least 1 when given');
            return 1;
        }

        $this->info("Extracting promise dataset since {$since}...");

        $outDir = dirname($outFile);
        if (!is_dir($outDir)) {
            mkdir($outDir, 0700, true);
        }

        // Open CSV file. The dataset is member chat text: keep it readable by the batch user only.
        // The umask makes the file owner-only from the moment it is created, and is put back
        // straight after, whether or not the open worked.
        $previousUmask = umask(0077);
        $fp = fopen($outFile, 'w');
        umask($previousUmask);
        if (!$fp) {
            $this->error("Failed to open output file: {$outFile}");
            return 1;
        }
        chmod($outFile, 0600); // a file left over from an earlier run keeps its old mode otherwise

        // Write BOM-free UTF-8 header. escape: '' = RFC-4180 quoting (double the quotes,
        // no backslash escaping) so spans full of backslashes (\u.. artefacts) and quotes
        // round-trip correctly with fgetcsv — otherwise rows merge silently on read.
        fputcsv($fp, ['room_id', 'post_type', 'end_turn', 'promise_turn', 'label', 'span'], escape: '');

        $totalRows = 0;
        $totalPositives = 0;
        $successCount = 0;
        $skipCount = 0;
        $multiPostSkipCount = 0;

        foreach ($this->roomPages($since, $maxRooms) as $rooms) {
            // The messages both members saw. Left out: deleted, rejected in review, held for review, not
            // yet processed or dropped by processing, and replies held until the post reaches the replier.
            $messagesByRoom = DB::table('chat_messages')
                ->whereIn('chatid', $rooms->pluck('id'))
                ->where('deleted', 0)
                ->where('reviewrejected', 0)
                ->where('reviewrequired', 0)
                ->where('processingsuccessful', 1)
                ->whereNotExists(function ($held) {
                    $held->from('rippling_held_replies as rhr')
                        ->whereColumn('rhr.chatmsgid', 'chat_messages.id')
                        ->where('rhr.status', '<>', 'released');
                })
                ->orderBy('date', 'asc')
                ->orderBy('id', 'asc')
                ->get(['chatid', 'userid', 'type', 'message', 'refmsgid'])
                ->groupBy('chatid');

            // A User2User room is one per pair of members, so it can hold chats about
            // several posts. Roles and the promise belong to one post, so a room that
            // refers to more than one is skipped.
            $postIdsByRoom = $messagesByRoom->map(fn($messages) => $messages
                ->pluck('refmsgid')
                ->filter(fn($id) => $id !== null)
                ->unique()
                ->values());

            $posts = DB::table('messages')
                ->whereIn('id', $postIdsByRoom->filter(fn($ids) => $ids->count() === 1)->flatten()->unique())
                ->get(['id', 'type', 'fromuser'])
                ->keyBy('id');

            foreach ($rooms as $room) {
                $messages = $messagesByRoom->get($room->id);

                if ($messages === null) {
                    $skipCount++;
                    continue;
                }

                $postIds = $postIdsByRoom->get($room->id);

                if ($postIds->count() > 1) {
                    $multiPostSkipCount++;
                    $skipCount++;
                    continue;
                }

                $post = $postIds->isEmpty() ? null : $posts->get($postIds->first());

                if (!$post || !$post->type || !$post->fromuser) {
                    $skipCount++;
                    continue;
                }

                $postType = $post->type; // 'Offer' or 'Wanted'
                $postOwnerId = (int)$post->fromuser;

                // The post's owner must be one of the two members, or the roles would be wrong.
                $user1 = (int)$room->user1;
                $user2 = (int)$room->user2;

                if ($postOwnerId !== $user1 && $postOwnerId !== $user2) {
                    $skipCount++;
                    continue;
                }

                // Determine GIVER and TAKER
                // For Offer: owner is GIVER, other user is TAKER
                // For Wanted: owner is TAKER, other user is GIVER
                $otherUserId = ($user1 === $postOwnerId) ? $user2 : $user1;

                $giverRole = $postType === 'Offer' ? $postOwnerId : $otherUserId;

                // Map messages to role
                $mappedMessages = [];
                foreach ($messages as $msg) {
                    $role = (int)$msg->userid === $giverRole ? 'GIVER' : 'TAKER';
                    $mappedMessages[] = [
                        'type' => $msg->type,
                        'role' => $role,
                        'text' => $msg->message ?? '',
                    ];
                }

                // Extract dataset rows
                $rows = $this->extractor->extractRoom(
                    roomId: $room->id,
                    postType: $postType,
                    messages: $mappedMessages,
                    opts: [
                        'window' => $window,
                        'tolerance' => $tolerance,
                        'negativesPerRoom' => $negativesPerRoom,
                    ]
                );

                foreach ($rows as $row) {
                    fputcsv($fp, $row, escape: '');
                    $totalRows++;
                    if ($row['label'] === 1) {
                        $totalPositives++;
                    }
                }

                $successCount++;
            }
        }

        fclose($fp);

        $percentPositive = $totalRows > 0 ? round(($totalPositives / $totalRows) * 100, 2) : 0;

        $this->info("");
        $this->info("Extraction complete!");
        $this->info("  Rooms processed: {$successCount}");
        $this->info("  Rooms skipped: {$skipCount} (of which {$multiPostSkipCount} refer to more than one post)");
        $this->info("  Total rows: {$totalRows}");
        $this->info("  Positive rows: {$totalPositives}");
        $this->info("  % Positive: {$percentPositive}%");
        $this->info("  Output: {$outFile}");

        return 0;
    }

    /**
     * User2User rooms created since a date, newest first, a page at a time.
     *
     * chat_rooms has no index on created, so the date is not in the query: that would scan the table for
     * the last page. Ids rise with created, so the rooms are read by id until a whole page is too old.
     *
     * @return \Generator<int, \Illuminate\Support\Collection>
     */
    private function roomPages(Carbon $since, ?int $maxRooms): \Generator
    {
        $sinceText = $since->format('Y-m-d H:i:s');
        $beforeId = null;
        $left = $maxRooms ?? PHP_INT_MAX;

        while ($left > 0) {
            $page = DB::table('chat_rooms')
                ->where('chattype', 'User2User')
                ->when($beforeId !== null, fn($query) => $query->where('id', '<', $beforeId))
                ->orderBy('id', 'desc')
                ->limit(self::ROOMS_PER_PAGE)
                ->get(['id', 'user1', 'user2', 'created']);

            $recent = $page->filter(fn($room) => $room->created >= $sinceText)->take($left);

            if ($recent->isEmpty()) {
                return;
            }

            $beforeId = $page->last()->id;
            $left -= $recent->count();

            yield $recent;
        }
    }
}
