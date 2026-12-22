<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;

/**
 * A donation-coded bank transaction seen in Xero, and what the import did with it.
 *
 * @property int $id
 * @property string $xero_id
 * @property string|null $contact_id
 * @property string $payer_name
 * @property string|null $payer_email
 * @property string|null $reference
 * @property numeric $amount
 * @property \Illuminate\Support\Carbon $transaction_date
 * @property \Illuminate\Support\Carbon|null $xero_updated_at
 * @property string $outcome
 * @property int|null $userid
 * @property string|null $match_rule
 * @property int|null $donationid
 */
class XeroBankTransaction extends Model
{
    // Written to users_donations.
    public const RECORDED = 'recorded';

    // Matched to a member; written once XERO_WRITE_DONATIONS is on.
    public const MATCHED = 'matched';

    // The same gift was already recorded by hand.
    public const ALREADY_RECORDED = 'already_recorded';

    // Nobody matched; a person links it with xero:link.
    public const UNMATCHED = 'unmatched';

    // Tagged as coming through the Charities Aid Foundation: Gift Aid is already
    // claimed on it, so it never becomes a donation here.
    public const CAF = 'caf';

    // Not in pounds, so its amount cannot be recorded as it stands: a person records it in ModTools.
    public const FOREIGN_CURRENCY = 'foreign_currency';

    // Deleted or voided in Xero after it was seen.
    public const VOIDED = 'voided';

    // Was a donation, then recoded away from the donation accounts or moved to an
    // excluded contact.
    public const NOT_DONATION = 'not_donation';

    protected $table = 'xero_bank_transactions';

    protected $guarded = ['id'];

    protected $casts = [
        'amount' => 'decimal:2',
        'transaction_date' => 'date',
        'xero_updated_at' => 'datetime',
    ];

    /**
     * Whether the table exists, asked of the write node (Schema::hasTable asks the
     * read node, which can be behind just after the table is made).
     */
    public static function tableExists(): bool
    {
        $model = new static();

        // keep-raw: the schema check Schema::hasTable makes, answered by the write node instead of the read node.
        return $model->getConnection()->selectFromWriteConnection(
            "select 1 from information_schema.tables where table_schema = schema() and table_name = ? and table_type = 'BASE TABLE' limit 1",
            [$model->getTable()]
        ) !== [];
    }
}
