<?php

namespace App\Services;

use Illuminate\Contracts\Encryption\DecryptException;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

/**
 * JSON values in the shared `config` table, so they survive redeploys.
 *
 * Secrets go through the encrypted pair (APP_KEY), so they are never readable as
 * plain text there. The plain pair is for values another program has to read,
 * such as the Go API, which does not have APP_KEY.
 */
class ConfigTableStore
{
    public function readEncrypted(string $key): ?array
    {
        $value = $this->raw($key);
        if ($value === null) {
            return null;
        }

        try {
            $decoded = json_decode(Crypt::decryptString($value), true);
        } catch (DecryptException) {
            // Written under a different APP_KEY: as good as never written.
            return null;
        }

        return is_array($decoded) ? $decoded : null;
    }

    public function writeEncrypted(string $key, array $value): void
    {
        $this->put($key, Crypt::encryptString(json_encode($value)));
    }

    public function readPlain(string $key): ?array
    {
        $value = $this->raw($key);
        $decoded = $value === null ? null : json_decode($value, true);

        return is_array($decoded) ? $decoded : null;
    }

    public function writePlain(string $key, array $value): void
    {
        $this->put($key, json_encode($value));
    }

    public function forget(string $key): void
    {
        DB::table('config')->where('key', $key)->delete();
    }

    private function raw(string $key): ?string
    {
        // The write node: these values are written and read back within seconds, and
        // the read node may not have the row yet.
        $row = DB::selectOne('SELECT `value` FROM config WHERE `key` = ?', [$key], false);

        return $row?->value;
    }

    private function put(string $key, string $value): void
    {
        DB::table('config')->upsert([['key' => $key, 'value' => $value]], ['key'], ['value']);
    }
}
