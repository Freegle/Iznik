<?php

namespace App\Services;

use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * Core EEE classification logic.
 *
 * Two-tier strategy:
 *  Tier 1 — Item-type lookup: sample N images per item type, build consensus.
 *            Applied to all messages of that type without individual API calls.
 *  Tier 2 — Per-image analysis: for unknown/ambiguous types and long-tail items.
 */
class EeeClassificationService
{
    protected const SAMPLE_SIZE        = 10;
    protected const CONFIDENCE_MIN     = 0.92;
    protected const AGREE_RATE_MIN     = 0.85;

    protected const EEE_TEXT_SIGNALS = [
        'plug', 'mains', 'electric', 'electrical', 'battery', 'batteries',
        'usb', 'charger', 'charging', 'power supply', 'adaptor', 'adapter',
        'solar', 'rechargeable', 'cordless', 'wireless', 'bluetooth', 'wifi',
        'wi-fi', 'smart', 'digital', 'lcd', 'led', 'screen', 'display',
        'remote control', 'remote', 'speaker', 'headphones', 'earphones',
        'keyboard', 'mouse', 'printer', 'scanner', 'monitor', 'laptop',
        'tablet', 'phone', 'mobile', 'router', 'modem', 'console',
    ];

    protected const NON_EEE_TEXT_SIGNALS = [
        'no batteries', 'not electric', 'no plug', 'manual', 'hand-powered',
        'wind-up', 'non-electric', 'mechanical only',
    ];

    public function __construct(
        protected EeeVisionService $vision,
        protected EeeSqliteService $sqlite,
        protected EeeComponentService $componentService,
        protected EeeProductionStore $productionStore,
    ) {}

    public function withDriver(string $driver): static
    {
        $clone = clone $this;
        $clone->vision = $this->vision->withDriver($driver);
        return $clone;
    }

    // -------------------------------------------------------------------------
    // Tier 1 — Item-type lookup cache
    // -------------------------------------------------------------------------

    /**
     * Classify the top $limit item types by popularity.
     * Skips types already in the cache unless $forceRefresh is true.
     */
    public function classifyItemTypes(int $limit, bool $forceRefresh = false, ?callable $progress = null): array
    {
        $items = DB::table('items')
            ->orderByDesc('popularity')
            ->limit($limit)
            ->pluck('popularity', 'name')
            ->toArray();

        $this->purgeHiddenSamples();

        $toClassify = $forceRefresh
            ? array_keys($items)
            : $this->sqlite->getUnclassifiedItemTypeNames(array_keys($items), $this->vision->getModelName(), $this->vision->getPromptVersion());

        $stats = ['processed' => 0, 'eee' => 0, 'skipped' => 0, 'cost' => 0.0];

        foreach ($toClassify as $itemName) {
            $result = $this->classifySingleItemType($itemName, $items[$itemName] ?? 0);
            if ($result === null) {
                $stats['skipped']++;
            } else {
                $stats['processed']++;
                $stats['cost'] += $result['cost'];
                if ($result['is_eee']) $stats['eee']++;
            }
            if ($progress) {
                ($progress)($itemName, $result);
            }
        }

        return $stats;
    }

    public function classifyNamedItems(array $itemNames, bool $forceRefresh = false, ?callable $progress = null): array
    {
        $popularities = DB::table('items')
            ->whereIn('name', $itemNames)
            ->pluck('popularity', 'name')
            ->toArray();

        $this->purgeHiddenSamples();

        $toClassify = $forceRefresh
            ? $itemNames
            : $this->sqlite->getUnclassifiedItemTypeNames($itemNames, $this->vision->getModelName(), $this->vision->getPromptVersion());

        $stats = ['processed' => 0, 'eee' => 0, 'skipped' => 0, 'cost' => 0.0];

        foreach ($toClassify as $itemName) {
            $result = $this->classifySingleItemType($itemName, $popularities[$itemName] ?? 0);
            if ($result === null) {
                $stats['skipped']++;
            } else {
                $stats['processed']++;
                $stats['cost'] += $result['cost'];
                if ($result['is_eee']) $stats['eee']++;
            }
            if ($progress) {
                ($progress)($itemName, $result);
            }
        }

        return $stats;
    }

    /**
     * Drops sampled posts that members can no longer see (deleted, or no longer approved on any
     * community), because the electricals browser shows each sample's photo and text. Runs before
     * every item-type run and before the store is copied to the browser. Returns rows removed.
     */
    public function purgeHiddenSamples(): int
    {
        $ids = $this->sqlite->getSampleMessageIds(PHP_INT_MAX);
        $hidden = [];
        foreach (array_chunk($ids, 1000) as $chunk) {
            $visible = DB::table('messages as m')
                ->whereIn('m.id', $chunk)
                ->whereNull('m.deleted')
                ->whereExists(function ($query) {
                    $query->from('messages_groups as mg')
                        ->whereColumn('mg.msgid', 'm.id')
                        ->where('mg.collection', 'Approved')
                        ->where('mg.deleted', 0);
                })
                ->pluck('m.id')
                ->map(fn($id) => (int) $id)
                ->all();
            $hidden = array_merge($hidden, array_values(array_diff(array_map('intval', $chunk), $visible)));
        }

        return $hidden ? $this->sqlite->deleteSamplesForMessages($hidden) : 0;
    }

    /** Recent photos of approved, undeleted offers of this item type, as the sample to classify. */
    protected function sampleAttachments(string $itemName): \Illuminate\Support\Collection
    {
        return DB::table('messages_attachments as ma')
            ->join('messages as m', 'm.id', '=', 'ma.msgid')
            ->whereExists(function ($query) use ($itemName) {
                $query->from('messages_items as mi')
                    ->join('items as i', 'i.id', '=', 'mi.itemid')
                    ->whereColumn('mi.msgid', 'm.id')
                    ->where('i.name', $itemName);
            })
            ->whereNotNull('ma.externaluid')
            ->where('ma.archived', 0)
            // Same canonical rule as below. Left as a filter here because this query
            // samples across many messages for one item type and only needs
            // representative photos, not exactly one per message.
            ->where(function ($q) {
                $q->where('ma.primary', 1)
                  ->orWhereNotExists(function ($inner) {
                      $inner->from('messages_attachments as p')
                            ->whereColumn('p.msgid', 'ma.msgid')
                            ->where('p.primary', 1);
                  });
            })
            // Only posts members can see now: not deleted, and approved on a community.
            ->whereNull('m.deleted')
            ->whereExists(function ($query) {
                $query->from('messages_groups as mg')
                    ->whereColumn('mg.msgid', 'm.id')
                    ->where('mg.collection', 'Approved')
                    ->where('mg.deleted', 0);
            })
            ->where('m.type', 'Offer')   // WANTED posts use stock illustrations — exclude
            ->whereJsonDoesntContainKey('ma.externalmods->ai')
            ->orderByDesc('m.arrival')
            ->limit(self::SAMPLE_SIZE)
            ->select(['ma.id as attid', 'ma.externaluid', 'm.id as messageid', 'm.subject', 'm.textbody'])
            ->get();
    }

    protected function classifySingleItemType(string $itemName, int $popularity): ?array
    {
        // Use the canonical sample if it exists — guarantees all models run on the same messages.
        if ($this->sqlite->hasSampleForItemType($itemName)) {
            $attachments = collect($this->sqlite->getSampleForItemType($itemName));
        } else {
            $attachments = $this->sampleAttachments($itemName);

            if ($attachments->isEmpty()) {
                return null;
            }

            // Record the canonical sample so subsequent model runs use the same messages.
            $this->sqlite->recordItemTypeSample($itemName, $attachments->all());
        }

        if ($attachments->isEmpty()) {
            return null;
        }

        $jobs = $attachments->map(fn($att) => [
            'imageUrl' => EeeVisionService::buildImageUrl($att->externaluid),
            'context'  => ['subject' => $att->subject ?? '', 'description' => $att->textbody ?? ''],
        ])->all();

        $rawResults = $this->vision->analyseMany($jobs);

        // rawResults is same-order as $attachments. Store each per-image result in
        // eee_classifications so compare-models can use the same messages later.
        $results = [];
        foreach ($rawResults as $i => $result) {
            if ($result === null) continue;
            $att = $attachments[$i];
            if (!$this->sqlite->hasClassification($att->messageid, $this->vision->getModelName(), $this->vision->getPromptVersion())) {
                $fakeMsg     = (object)['id' => $att->messageid, 'subject' => $att->subject, 'textbody' => $att->textbody];
                $textSignals = $this->extractTextSignals(($att->subject ?? '') . ' ' . ($att->textbody ?? ''));
                $context     = ['subject' => $att->subject ?? '', 'description' => $att->textbody ?? ''];
                $this->storeImageResult($fakeMsg, $att->attid, $result, $textSignals, $context);
            }
            $results[] = $result;
        }

        $totalCost = array_sum(array_map(fn($r) => $r['_meta']['cost_usd'] ?? 0.0, $results));

        if (empty($results)) {
            return null;
        }

        $consensus = $this->computeConsensus($results);

        $this->sqlite->upsertItemType([
            'item_name'                        => $itemName,
            'item_id'                          => DB::table('items')->where('name', $itemName)->value('id'),
            'popularity'                       => $popularity,
            'sample_size'                      => self::SAMPLE_SIZE,
            'images_analysed'                  => count($results),
            'eee_sample_count'                 => $consensus['eee_sample_count'],
            'is_eee'                           => $consensus['is_eee'] !== null ? ($consensus['is_eee'] ? 1 : 0) : null,
            'is_eee_confidence'                => $consensus['is_eee_confidence'],
            'is_eee_agree_rate'                => $consensus['is_eee_agree_rate'],
            'contains_eee_components'          => $consensus['contains_eee_components'],
            'electrical_components_description'=> $consensus['electrical_components_description'],
            'weee_category'                    => $consensus['weee_category'],
            'weee_category_name'               => $consensus['weee_category_name'],
            'weee_category_confidence'         => $consensus['weee_category_confidence'],
            'needs_image_analysis'             => $consensus['needs_image_analysis'] ? 1 : 0,
            'model'                            => $this->vision->getModelName(),
            'prompt_version'                   => $this->vision->getPromptVersion(),
            'classification_mode'              => 'combined',
            'classified_at'                    => now()->toIso8601String(),
        ]);

        return ['is_eee' => $consensus['is_eee'], 'cost' => $totalCost];
    }

    // -------------------------------------------------------------------------
    // Per-message classification
    // -------------------------------------------------------------------------

    /**
     * Classify a message using a specific driver, bypassing the item-type cache.
     * Used by eee:compare-models to run the same images through multiple models.
     */
    public function classifyMessageWithDriver(int $messageid, string $driver): ?array
    {
        $vision = $this->vision->withDriver($driver);

        if ($this->sqlite->hasClassification($messageid, $vision->getModelName())) {
            return null;
        }

        $message = DB::table('messages as m')
            ->where('m.id', $messageid)
            ->select(['m.id', 'm.subject', 'm.textbody'])
            ->first();

        if (!$message) {
            return null;
        }

        $att = DB::table('messages_attachments')
            ->where('msgid', $messageid)
            ->whereNotNull('externaluid')
            ->where('archived', 0)
            // Canonical primary-photo rule: prefer the flagged primary, else the lowest id.
            // A bare `where('primary', 1)` looks right but silently drops 47% of posts - on
            // live only 5,432 of 10,307 OFFERs in a week have any attachment flagged primary.
            // This is the same rule message_list.go uses for thumbnails and the
            // micro-volunteering challenge uses to pick one photo per message.
            ->orderByDesc('primary')
            ->orderBy('id')
            ->first(['id as attid', 'externaluid']);

        if (!$att) {
            return null;
        }

        $context = [
            'subject'     => $message->subject ?? '',
            'description' => $message->textbody ?? '',
        ];

        $result = $vision->analyse(EeeVisionService::buildImageUrl($att->externaluid), $context);
        if ($result === null) {
            return null;
        }

        $meta = $result['_meta'];

        $data = [
            'messageid'                => $message->id,
            'attid'                    => $att->attid,
            'model'                    => $meta['model'],
            'prompt_version'           => $vision->getPromptVersion(),
            'run_at'                   => now()->toIso8601String(),
            'data_sources'             => json_encode(['image' => true, 'type_lookup' => false, 'text' => false, 'chat' => false]),
            'is_eee'                   => ($result['is_eee'] ?? false) ? 1 : 0,
            'is_eee_confidence'        => $result['is_eee_confidence'] ?? 0.0,
            'is_eee_reasoning'         => $result['is_eee_reasoning'] ?? null,
            'is_unusual_eee'           => ($result['is_unusual_eee'] ?? false) ? 1 : 0,
            'unusual_eee_reason'       => $result['unusual_eee_reason'] ?? null,
            'weee_category'            => $result['weee_category'] ?? null,
            'weee_category_name'       => $result['weee_category_name'] ?? null,
            'weee_category_confidence' => $result['weee_category_confidence'] ?? null,
            'weight_kg_min'            => $result['weight_kg_min'] ?? null,
            'weight_kg_max'            => $result['weight_kg_max'] ?? null,
            'weight_kg_confidence'     => $result['weight_kg_confidence'] ?? null,
            'size_cm'                  => isset($result['size_cm']) ? json_encode($result['size_cm']) : null,
            'size_confidence'          => $result['size_confidence'] ?? null,
            'condition'                => $result['condition'] ?? null,
            'condition_confidence'     => $result['condition_confidence'] ?? null,
            'brand'                    => $result['brand'] ?? null,
            'brand_confidence'         => $result['brand_confidence'] ?? null,
            'model_number'             => $result['model_number'] ?? null,
            'model_number_confidence'  => $result['model_number_confidence'] ?? null,
            'material_primary'         => $result['material_primary'] ?? null,
            'material_secondary'       => $result['material_secondary'] ?? null,
            'material_confidence'      => $result['material_confidence'] ?? null,
            'primary_item'             => $result['primary_item'] ?? null,
            'short_description'        => $result['short_description'] ?? null,
            'long_description'         => $result['long_description'] ?? null,
            'photo_quality'            => $result['photo_quality'] ?? null,
            'photo_quality_notes'      => $result['photo_quality_notes'] ?? null,
            'item_complete'            => isset($result['item_complete']) ? ($result['item_complete'] ? 1 : 0) : null,
            'item_complete_confidence' => $result['item_complete_confidence'] ?? null,
            'item_complete_notes'      => $result['item_complete_notes'] ?? null,
            'accessories_visible'      => isset($result['accessories_visible']) ? json_encode($result['accessories_visible']) : null,
            'value_band_gbp'           => $result['value_band_gbp'] ?? null,
            'value_band_confidence'    => $result['value_band_confidence'] ?? null,
            'text_eee_signals'         => null,
            'conflict_flag'            => 0,
            'raw_response'             => $meta['raw_response'] ?? null,
            'input_tokens'             => $meta['input_tokens'] ?? 0,
            'output_tokens'            => $meta['output_tokens'] ?? 0,
            'cost_usd'                 => $meta['cost_usd'] ?? 0.0,
        ];

        $this->sqlite->insertClassification($data);
        $this->productionStore->upsert($data);
        $this->recordClassifiedAttachment((int) $message->id, (int) $att->attid);
        return $data;
    }

    public function classifyMessage(int $messageid): ?array
    {
        if ($this->sqlite->hasClassification($messageid, $this->vision->getModelName())) {
            return null;
        }

        // Approved, undeleted posts only, whoever the caller is: this service sends the
        // post's photo and text to an external API, so content no moderator has passed
        // (held, spam, rejected) must never reach it. Once approved a post stays in the
        // Approved collection, so backfills over history pass this check too.
        $message = DB::table('messages as m')
            ->leftJoin('messages_items as mi', 'mi.msgid', '=', 'm.id')
            ->leftJoin('items as i', 'i.id', '=', 'mi.itemid')
            ->where('m.id', $messageid)
            ->whereNull('m.deleted')
            ->whereExists(function ($q) {
                $q->select(DB::raw(1))
                  ->from('messages_groups')
                  ->whereColumn('messages_groups.msgid', 'm.id')
                  ->where('messages_groups.collection', 'Approved')
                  ->where('messages_groups.deleted', 0);
            })
            ->select(['m.id', 'm.subject', 'm.textbody', 'i.name as item_name'])
            ->first();

        if (!$message) {
            return null;
        }

        $textSignals = $this->extractTextSignals($message->subject . ' ' . $message->textbody);

        // Try the item-type lookup as a definitive skip ONLY for non-EEE homogeneous types.
        // Rules:
        //  1. EEE types: always run per-image (lookup is a prior only; attributes vary by instance).
        //  2. Non-EEE types with any EEE minority (eee_sample_count > 0): always per-image (mixed type).
        //  3. EEE text signals present despite non-EEE type: escalate to per-image.
        //  4. Non-EEE + zero EEE minority + high confidence/agreement + no EEE text: safe to skip.
        if ($message->item_name) {
            $type = $this->sqlite->getItemType($message->item_name, $this->vision->getModelName(), $this->vision->getPromptVersion());
            if ($type
                && !$type['needs_image_analysis']
                && !$type['is_eee']
                && (int) ($type['eee_sample_count'] ?? 1) === 0
                && $type['is_eee_confidence'] >= self::CONFIDENCE_MIN
                && $type['is_eee_agree_rate']  >= self::AGREE_RATE_MIN
                && empty($textSignals['eee'])
            ) {
                return $this->storeTypeLookupResult($message, $type, $textSignals);
            }
        }

        return $this->classifyByImage($message, $textSignals);
    }

    protected function classifyByImage(object $message, array $textSignals): ?array
    {
        $att = DB::table('messages_attachments')
            ->where('msgid', $message->id)
            ->whereNotNull('externaluid')
            ->where('archived', 0)
            // keep-raw: JSON_EXTRACT path test, excluding AI-generated illustrations.
            ->whereRaw("(externalmods IS NULL OR JSON_EXTRACT(externalmods, '$.ai') IS NULL)")
            // Canonical primary-photo rule: prefer the flagged primary, else the lowest id.
            // A bare `where('primary', 1)` looks right but silently drops 47% of posts - on
            // live only 5,432 of 10,307 OFFERs in a week have any attachment flagged primary.
            // This is the same rule message_list.go uses for thumbnails and the
            // micro-volunteering challenge uses to pick one photo per message.
            ->orderByDesc('primary')
            ->orderBy('id')
            ->first(['id as attid', 'externaluid']);

        $context = [
            'subject'     => $message->subject ?? '',
            'description' => $message->textbody ?? '',
        ];

        if (config('freegle.eee.use_chat_data')) {
            $context['chat'] = $this->fetchChatContext($message->id);
        }

        if (!$att) {
            return $this->storeTextOnlyResult($message, $textSignals);
        }

        $result = $this->vision->analyse(EeeVisionService::buildImageUrl($att->externaluid), $context);
        if ($result === null) {
            return null;
        }

        return $this->storeImageResult($message, $att->attid, $result, $textSignals, $context);
    }

    // -------------------------------------------------------------------------
    // Storing results
    // -------------------------------------------------------------------------

    protected function storeTypeLookupResult(object $message, array $type, array $textSignals): array
    {
        $conflictFlag = ($textSignals['non_eee'] && $type['is_eee'])
                     || ($textSignals['eee']     && !$type['is_eee']) ? 1 : 0;

        $data = [
            'messageid'                => $message->id,
            'attid'                    => null,
            'model'                    => $type['model'],
            'prompt_version'           => $type['prompt_version'],
            'run_at'                   => now()->toIso8601String(),
            'data_sources'             => json_encode(['image' => false, 'type_lookup' => true, 'text' => !empty($textSignals['eee']), 'chat' => false]),
            'is_eee'                   => $type['is_eee'],
            // The production row reads is_eee_from_components, not is_eee. This path only
            // fires for a homogeneous non-EEE type with zero EEE minority, so the type
            // consensus IS the component observation; without this key the row would be
            // stored as NULL and excluded from every statistic.
            'is_eee_from_components'   => $type['is_eee'],
            'is_eee_reason'            => 'type_consensus',
            'is_eee_confidence'        => $type['is_eee_confidence'],
            'is_eee_reasoning'         => 'Applied from item-type consensus.',
            'weee_category'            => $type['weee_category'],
            'weee_category_name'       => $type['weee_category_name'],
            'weee_category_confidence' => $type['weee_category_confidence'],
            'text_eee_signals'         => json_encode($textSignals['eee']),
            'conflict_flag'            => $conflictFlag,
            'cost_usd'                 => 0.0,
        ];

        $this->sqlite->insertClassification($data);
        $this->productionStore->upsert($data);
        return $data;
    }

    protected function storeImageResult(object $message, int $attid, array $result, array $textSignals, array $context): array
    {
        $meta            = $result['_meta'];
        $isEee           = $result['is_eee'];               // may be true/false/null
        $isEeeConfidence = (float) ($result['is_eee_confidence'] ?? 0.5);
        $conflictFlag    = 0;

        // Conflict detection only when is_eee is conclusive.
        if ($isEee !== null) {
            if (!empty($textSignals['non_eee']) && $isEee)  $conflictFlag = 1;
            if (!empty($textSignals['eee'])     && !$isEee) $conflictFlag = 1;
        }

        // Component-index derived EEE verdict (deterministic, no model judgment).
        //
        // Material Focus line, per plans/2026-08-25-eee-definition-decision.md: any electrical
        // component is enough, including support/control ones, EXCEPT for the products the
        // Environment Agency names as not EEE. Those are matched on the item name, which is
        // why the name is passed in - a gas cooker's ignition looks identical to any other
        // ignition from the component string alone.
        //
        // Empty component list stays "not EEE" rather than unknown: if the model looked and
        // listed nothing electrical, that is evidence of absence.
        $compDesc = $result['electrical_components_description'] ?? null;
        $itemName = trim((string) ($message->item_name ?? '')) ?: (string) ($message->subject ?? '');
        $isEeeReason = null;

        if (!$compDesc) {
            $isEeeFromComponents = 0;
            $isEeeReason = 'no_electrical_components';
        } elseif (!$this->componentService->needsBuilding()) {
            $components = array_filter(array_map('trim', explode(';', $compDesc)));
            $verdict = $this->componentService->classifyComponents($components, $itemName);

            // Transient: the embedding service was down, so the observed components could
            // not be decided. A stored NULL would never be revisited (a row exists, so the
            // incremental run skips the message for ever). Fail the message instead —
            // nothing is stored, and the next run retries it at the cost of one more call.
            if (($verdict['is_eee_reason'] ?? null) === 'lookup_unavailable') {
                throw new \RuntimeException("Component lookup unavailable for message {$message->id} — retry next run.");
            }

            $isEeeFromComponents = $verdict['is_eee'] !== null ? ($verdict['is_eee'] ? 1 : 0) : null;
            $isEeeReason = $verdict['is_eee_reason'] ?? null;
        } else {
            $isEeeFromComponents = null; // components exist but index not built yet
        }

        $data = [
            'messageid'                        => $message->id,
            'attid'                            => $attid,
            'model'                            => $meta['model'],
            'prompt_version'                   => $this->vision->getPromptVersion(),
            'run_at'                           => now()->toIso8601String(),
            'data_sources'                     => json_encode(['image' => true, 'type_lookup' => false, 'text' => !empty($textSignals['eee']), 'chat' => !empty($context['chat'])]),
            'is_eee'                           => $isEee !== null ? ($isEee ? 1 : 0) : null,
            'is_eee_confidence'                => round($isEeeConfidence, 4),
            'is_eee_reasoning'                 => $result['is_eee_reasoning'] ?? null,
            'is_eee_from_components'           => $isEeeFromComponents,
            'is_eee_reason'                    => $isEeeReason,
            'contains_eee_components'          => ($result['contains_eee_components'] ?? false) ? 1 : 0,
            'electrical_components_description'=> $result['electrical_components_description'] ?? null,
            'weee_category'                    => $result['weee_category'] ?? null,
            'weee_category_name'               => $result['weee_category_name'] ?? null,
            'weee_category_confidence'         => $result['weee_category_confidence'] ?? null,
            'weight_kg_min'                    => $result['weight_kg_min'] ?? null,
            'weight_kg_max'                    => $result['weight_kg_max'] ?? null,
            'weight_kg_confidence'             => $result['weight_kg_confidence'] ?? null,
            'size_cm'                          => isset($result['size_cm']) ? json_encode($result['size_cm']) : null,
            'size_confidence'                  => $result['size_confidence'] ?? null,
            'condition'                        => $result['condition'] ?? null,
            'condition_confidence'             => $result['condition_confidence'] ?? null,
            'brand'                            => $result['brand'] ?? null,
            'brand_confidence'                 => $result['brand_confidence'] ?? null,
            'model_number'                     => $result['model_number'] ?? null,
            'model_number_confidence'          => $result['model_number_confidence'] ?? null,
            'material_primary'                 => $result['material_primary'] ?? null,
            'material_secondary'               => $result['material_secondary'] ?? null,
            'material_confidence'              => $result['material_confidence'] ?? null,
            'primary_item'                     => $result['primary_item'] ?? null,
            'short_description'                => $result['short_description'] ?? null,
            'long_description'                 => $result['long_description'] ?? null,
            'photo_quality'                    => $result['photo_quality'] ?? null,
            'photo_quality_notes'              => $result['photo_quality_notes'] ?? null,
            'item_complete'                    => isset($result['item_complete']) ? ($result['item_complete'] ? 1 : 0) : null,
            'item_complete_confidence'         => $result['item_complete_confidence'] ?? null,
            'item_complete_notes'              => $result['item_complete_notes'] ?? null,
            'accessories_visible'              => isset($result['accessories_visible']) ? json_encode($result['accessories_visible']) : null,
            'value_band_gbp'                   => $result['value_band_gbp'] ?? null,
            'value_band_confidence'            => $result['value_band_confidence'] ?? null,
            'text_eee_signals'                 => json_encode($textSignals['eee']),
            'chat_eee_signals'                 => isset($context['chat'])
                ? json_encode($this->extractTextSignals($context['chat'])['eee'])
                : null,
            'conflict_flag'                    => $conflictFlag,
            'raw_response'                     => $meta['raw_response'] ?? null,
            'input_tokens'                     => $meta['input_tokens'] ?? 0,
            'output_tokens'                    => $meta['output_tokens'] ?? 0,
            'cost_usd'                         => $meta['cost_usd'] ?? 0.0,
        ];

        $this->sqlite->insertClassification($data);
        $this->productionStore->upsert($data);
        $this->recordClassifiedAttachment((int) $message->id, $attid);
        return $data;
    }

    protected function storeTextOnlyResult(object $message, array $textSignals): array
    {
        $isEee = !empty($textSignals['eee']) && empty($textSignals['non_eee']);

        $data = [
            'messageid'         => $message->id,
            'attid'             => null,
            'model'             => 'text-only',
            'prompt_version'    => $this->vision->getPromptVersion(),
            'run_at'            => now()->toIso8601String(),
            'data_sources'      => json_encode(['image' => false, 'type_lookup' => false, 'text' => true, 'chat' => false]),
            'is_eee'            => $isEee ? 1 : 0,
            'is_eee_confidence' => $isEee ? 0.60 : 0.50,
            'is_eee_reasoning'  => 'Text-only: no image available.',
            'text_eee_signals'  => json_encode($textSignals['eee']),
            'conflict_flag'     => 0,
            'cost_usd'          => 0.0,
        ];

        $this->sqlite->insertClassification($data);
        $this->productionStore->upsert($data);
        return $data;
    }

    // -------------------------------------------------------------------------
    // Helpers
    // -------------------------------------------------------------------------

    /**
     * Add (messageid, attid) to the MySQL `eee_classified_attachments` pointer
     * table so the Go micro-volunteering API can serve volunteers the same
     * items the model classified.
     *
     * INSERT IGNORE: re-classifying the same attachment with a newer model or
     * prompt is fine — the pointer already exists. The detailed classification
     * data lives in the iznik-batch SQLite.
     */
    protected function recordClassifiedAttachment(int $messageid, int $attid): void
    {
        if ($attid <= 0) return;
        try {
            DB::table('eee_classified_attachments')->insertOrIgnore(['messageid' => $messageid, 'attid' => $attid]);
        } catch (\Throwable $e) {
            // Best-effort: the classifier's own write to SQLite is what matters,
            // this is only an index for downstream MV serving. A DB error here
            // must never fail a classification run.
            \Illuminate\Support\Facades\Log::warning('eee_classified_attachments upsert failed', [
                'messageid' => $messageid, 'attid' => $attid, 'error' => $e->getMessage(),
            ]);
        }
    }

    protected function computeConsensus(array $results): array
    {
        // Text votes: collect non-null is_eee_from_text values across images.
        $textVotes  = array_values(array_filter(
            array_map(fn($r) => $r['is_eee_from_text'] ?? null, $results),
            fn($v) => $v !== null
        ));
        $eeeTextCount   = count(array_filter($textVotes, fn($v) => $v === true));
        $totalTextVotes = count($textVotes);

        // Component detection: true if any image found electrical components.
        $containsEee = !empty(array_filter($results, fn($r) => !empty($r['electrical_components_observed'])));

        // Union of all component descriptions across images.
        $allComponents = [];
        foreach ($results as $r) {
            foreach ($r['electrical_components_observed'] ?? [] as $c) {
                if (!in_array($c, $allComponents, true)) {
                    $allComponents[] = $c;
                }
            }
        }

        // Determine consensus is_eee and confidence.
        if ($totalTextVotes > 0) {
            $isEee     = ($eeeTextCount / $totalTextVotes) > 0.5;
            $agreeRate = max($eeeTextCount, $totalTextVotes - $eeeTextCount) / $totalTextVotes;
            $confidence = round(0.90 * $agreeRate, 4);
        } elseif (!$containsEee) {
            $isEee      = false;
            $agreeRate  = 1.0;
            $confidence = 0.70;
        } else {
            $isEee      = null;   // uncertain: components present but no text signal
            $agreeRate  = 0.0;
            $confidence = 0.50;
        }

        $eeeSampleCount = count(array_filter($results, fn($r) => $r['is_eee'] ?? false));

        // WEEE category: modal value across images.
        $categories = array_filter(array_map(fn($r) => $r['weee_category'] ?? null, $results));
        $catMode = $catName = null;
        $catConf = 0.0;
        if (!empty($categories)) {
            $freq    = array_count_values(array_map('strval', $categories));
            arsort($freq);
            $top     = (int) array_key_first($freq);
            $catMode = $top;
            $catName = EeeVisionService::WEEE_STREAMS[$top] ?? null;
            $catConf = $freq[strval($top)] / count($categories);
        }

        return [
            'is_eee'                           => $isEee,
            'is_eee_confidence'                => $confidence,
            'is_eee_agree_rate'                => round($agreeRate, 4),
            'eee_sample_count'                 => $eeeSampleCount,
            'contains_eee_components'          => $containsEee ? 1 : 0,
            'electrical_components_description'=> !empty($allComponents) ? implode('; ', $allComponents) : null,
            'weee_category'                    => $catMode,
            'weee_category_name'               => $catName,
            'weee_category_confidence'         => round($catConf, 4),
            'needs_image_analysis'             => $agreeRate < self::AGREE_RATE_MIN || $confidence < self::CONFIDENCE_MIN,
        ];
    }

    public function extractTextSignals(string $text): array
    {
        $lower  = strtolower($text);
        return [
            'eee'     => array_values(array_filter(self::EEE_TEXT_SIGNALS,     fn($s) => str_contains($lower, $s))),
            'non_eee' => array_values(array_filter(self::NON_EEE_TEXT_SIGNALS, fn($s) => str_contains($lower, $s))),
        ];
    }

    protected function fetchChatContext(int $messageid): string
    {
        return DB::table('chatmessages as cm')
            ->join('chat_rooms as cr', 'cr.id', '=', 'cm.chatid')
            ->where('cr.messageid', $messageid)
            ->orderBy('cm.date')
            ->limit(5)
            ->pluck('cm.message')
            ->filter()
            ->implode("\n");
    }
}
