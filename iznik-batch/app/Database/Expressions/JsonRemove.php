<?php

namespace App\Database\Expressions;

use App\Database\Expressions\Concerns\PostgresDialect;
use App\Database\Expressions\Concerns\RendersOperands;
use Illuminate\Contracts\Database\Query\Expression as ExpressionContract;
use Illuminate\Database\Grammar;
use InvalidArgumentException;

/**
 * JSON_REMOVE(column, path, path ...): the document with each member removed. A path that is not there is
 * left alone, as on MySQL.
 *
 * $paths are JSON paths such as '$.a.b'. On PostgreSQL the column, which may be text or jsonb, is cast to
 * jsonb and each path is taken out with the `#-` operator, in order.
 *
 * Operand rendering (see RendersOperands): a bare string column is a column name. NOT BOUND: paths are
 * rendered via Grammar::escape().
 */
final class JsonRemove implements ExpressionContract
{
    use RendersOperands;
    use PostgresDialect;

    /** @param  array<int, string>  $paths */
    public function __construct(
        private readonly mixed $operand,
        private readonly array $paths,
    ) {
        if ($paths === []) {
            throw new InvalidArgumentException('JsonRemove needs at least one path.');
        }
    }

    public function getValue(Grammar $grammar): string
    {
        $column = $this->renderOperand($this->operand, $grammar);

        if ($this->isPostgres($grammar)) {
            $sql = 'CAST('.$column.' AS jsonb)';
            foreach ($this->paths as $path) {
                $sql = '('.$sql.' #- '.$grammar->escape($this->jsonPathArray($path)).'::text[])';
            }

            return $sql;
        }

        $args = array_map(fn (string $path) => (string) $grammar->escape($path), $this->paths);

        return 'JSON_REMOVE('.$column.', '.implode(', ', $args).')';
    }
}
