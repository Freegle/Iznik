<?php

namespace Tests\Unit\Services\Concierge;

use App\Services\Concierge\ConciergeEngine;
use App\Services\Concierge\TemplateDrafter;
use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;

/**
 * TemplateDrafter is deliberately pure (no AI, no network - see its class
 * docstring), so these are plain PHPUnit unit tests over fixture arrays.
 */
class TemplateDrafterTest extends TestCase
{
    private TemplateDrafter $drafter;

    protected function setUp(): void
    {
        // TemplateDrafter is declared in Drafter.php, where the autoloader does not look for it.
        if (!class_exists(TemplateDrafter::class)) {
            require_once __DIR__ . '/../../../../app/Services/Concierge/Drafter.php';
        }
        $this->drafter = new TemplateDrafter();
    }

    private function replier(array $overrides = []): array
    {
        return array_merge(['name' => 'Jo'], $overrides);
    }

    private function context(array $overrides = []): array
    {
        return array_merge([
            'items' => [1 => ['name' => 'Filing Cabinet']],
            'collection' => '123 Example Street',
            'signoff' => 'Best wishes, Sam',
            'subject' => 'the office furniture',
        ], $overrides);
    }

    public function test_confirm_collection_drafts_subject_and_body_with_day_and_item(): void
    {
        $action = ['kind' => ConciergeEngine::A_CONFIRM_COLLECTION, 'item' => 1, 'day' => 'Monday'];

        $draft = $this->drafter->draft($action, $this->replier(), $this->context());

        $this->assertNotNull($draft);
        $this->assertStringContainsString('Re: the office furniture', $draft['subject']);
        $this->assertStringContainsString('Jo', $draft['body']);
        $this->assertStringContainsString('Monday', $draft['body']);
        $this->assertStringContainsString('filing cabinet', $draft['body']);
        $this->assertStringContainsString('123 Example Street', $draft['body']);
        $this->assertStringContainsString('Best wishes, Sam', $draft['body']);
    }

    public function test_apologise_shortfall_drafts_have_and_promised_counts(): void
    {
        $action = ['kind' => ConciergeEngine::A_APOLOGISE_SHORTFALL, 'item' => 1, 'have' => 2, 'promised' => 4];

        $draft = $this->drafter->draft($action, $this->replier(), $this->context());

        $this->assertNotNull($draft);
        $this->assertStringContainsString('down to 2', $draft['body']);
        $this->assertStringContainsString('rather than the 4', $draft['body']);
        $this->assertStringContainsString('filing cabinet', $draft['body']);
    }

    public function test_offer_menu_lists_available_items_and_notes_gone_items(): void
    {
        $action = [
            'kind' => ConciergeEngine::A_OFFER_MENU,
            'items' => [1, 2],
            'gone' => [3],
        ];
        $context = $this->context([
            'items' => [
                1 => ['name' => 'Filing Cabinet'],
                2 => ['name' => 'Desk'],
                3 => ['name' => 'Chair'],
            ],
        ]);

        $draft = $this->drafter->draft($action, $this->replier(), $context);

        $this->assertNotNull($draft);
        $this->assertStringContainsString('filing cabinet, desk', $draft['body']);
        $this->assertStringContainsString('chair', $draft['body']);
        $this->assertStringContainsString('has since gone', $draft['body']);
    }

    public function test_offer_menu_without_gone_items_omits_the_gone_clause(): void
    {
        $action = ['kind' => ConciergeEngine::A_OFFER_MENU, 'items' => [1], 'gone' => []];

        $draft = $this->drafter->draft($action, $this->replier(), $this->context());

        $this->assertNotNull($draft);
        $this->assertStringNotContainsString('has since gone', $draft['body']);
    }

    public function test_offer_menu_with_no_items_returns_null(): void
    {
        $action = ['kind' => ConciergeEngine::A_OFFER_MENU, 'items' => [], 'gone' => [5]];

        $draft = $this->drafter->draft($action, $this->replier(), $this->context());

        $this->assertNull($draft);
    }

    public function test_offer_alt_drafts_the_alternative_item(): void
    {
        $action = ['kind' => ConciergeEngine::A_OFFER_ALT, 'item' => 1];

        $draft = $this->drafter->draft($action, $this->replier(), $this->context());

        $this->assertNotNull($draft);
        $this->assertStringContainsString('filing cabinet', $draft['body']);
        $this->assertStringContainsString('gone', $draft['body']);
    }

    public function test_holding_note_drafts_a_generic_holding_message(): void
    {
        $action = ['kind' => ConciergeEngine::A_HOLDING_NOTE];

        $draft = $this->drafter->draft($action, $this->replier(), $this->context());

        $this->assertNotNull($draft);
        $this->assertStringContainsString('double-checking with the donor', $draft['body']);
    }

    public function test_decline_ack_drafts_a_thank_you_message(): void
    {
        $action = ['kind' => ConciergeEngine::A_DECLINE_ACK];

        $draft = $this->drafter->draft($action, $this->replier(), $this->context());

        $this->assertNotNull($draft);
        $this->assertStringContainsString('Thank you so much for letting me know', $draft['body']);
    }

    public static function internalOnlyActionProvider(): array
    {
        return [
            'HOLD' => [ConciergeEngine::A_HOLD],
            'WAITLIST' => [ConciergeEngine::A_WAITLIST],
            'RENEGE_ALERT' => [ConciergeEngine::A_RENEGE_ALERT],
            'unknown kind' => ['SOME_FUTURE_ACTION'],
        ];
    }

    #[DataProvider('internalOnlyActionProvider')]
    public function test_internal_only_and_unknown_actions_produce_no_draft(string $kind): void
    {
        $draft = $this->drafter->draft(['kind' => $kind], $this->replier(), $this->context());

        $this->assertNull($draft);
    }

    public function test_missing_replier_name_defaults_to_there(): void
    {
        $action = ['kind' => ConciergeEngine::A_DECLINE_ACK];

        $draft = $this->drafter->draft($action, [], $this->context());

        $this->assertStringContainsString('Hi there,', $draft['body']);
    }

    public function test_missing_context_falls_back_to_sensible_defaults(): void
    {
        $action = ['kind' => ConciergeEngine::A_CONFIRM_COLLECTION, 'item' => 1, 'day' => 'Friday'];

        $draft = $this->drafter->draft($action, $this->replier(), []);

        $this->assertNotNull($draft);
        $this->assertStringContainsString('Re: the office furniture', $draft['subject']);
        $this->assertStringContainsString('Best wishes', $draft['body']);
        // Item not present in an empty $context['items'] falls back to "#<num>".
        $this->assertStringContainsString('#1', $draft['body']);
    }
}
