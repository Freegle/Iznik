<?php

namespace Tests\Unit\CodeHealth;

use App\Services\Concierge\LlmExtractor;
use App\Services\Concierge\RuleBasedExtractor;
use App\Services\Concierge\TemplateDrafter;
use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;

/**
 * Composer finds a class by its file name. A class in a file named after another one is found only
 * if something has already loaded that file, so it can work in a test and fail when it is used:
 * concierge:run stopped with "Class LlmExtractor not found" this way.
 */
class ClassFileNamesTest extends TestCase
{
    public function test_every_class_in_app_is_in_a_file_of_its_own_name(): void
    {
        $app = dirname(__DIR__, 3) . '/app';
        $misplaced = [];
        $seen = 0;

        $files = new \RecursiveIteratorIterator(new \RecursiveDirectoryIterator($app, \FilesystemIterator::SKIP_DOTS));
        foreach ($files as $file) {
            if ($file->getExtension() !== 'php') {
                continue;
            }
            foreach ($this->typesDeclaredIn(file_get_contents($file->getPathname())) as $type) {
                $seen++;
                if ($type !== $file->getBasename('.php')) {
                    $misplaced[] = substr($file->getPathname(), strlen($app) + 1) . ' declares ' . $type;
                }
            }
        }

        $this->assertGreaterThan(500, $seen, 'the search found the app\'s classes');
        $this->assertSame([], $misplaced);
    }

    public static function conciergeClasses(): array
    {
        return [[LlmExtractor::class], [RuleBasedExtractor::class], [TemplateDrafter::class]];
    }

    #[DataProvider('conciergeClasses')]
    public function test_a_concierge_class_can_be_used_without_loading_another_first(string $class): void
    {
        $this->assertInstanceOf($class, new $class());
    }

    /** @return string[] the classes, interfaces, traits and enums declared at the top level */
    private function typesDeclaredIn(string $code): array
    {
        $types = [];
        $depth = 0;
        $declaring = false;
        $previous = null;

        foreach (\PhpToken::tokenize($code) as $token) {
            if ($token->isIgnorable()) {
                continue;
            }
            if ($token->is(['{', T_CURLY_OPEN, T_DOLLAR_OPEN_CURLY_BRACES])) {
                $depth++;
                $declaring = false;
            } elseif ($token->is('}')) {
                $depth--;
            } elseif ($depth === 0 && $token->is([T_CLASS, T_INTERFACE, T_TRAIT, T_ENUM]) && ! $previous?->is([T_DOUBLE_COLON, T_NEW])) {
                $declaring = true;
            } elseif ($declaring && $token->is(T_STRING)) {
                $types[] = $token->text;
                $declaring = false;
            }
            $previous = $token;
        }

        return $types;
    }
}
