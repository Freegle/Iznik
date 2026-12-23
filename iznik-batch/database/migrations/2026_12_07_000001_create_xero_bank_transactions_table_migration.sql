-- Production idempotent SQL: xero_bank_transactions, the audit of what xero:import-donations saw
-- and did. A new, empty table; nothing alters an existing table. Run it before the deploy.
CREATE TABLE IF NOT EXISTS xero_bank_transactions (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  xero_id VARCHAR(64) NOT NULL,
  contact_id VARCHAR(64) NULL,
  payer_name VARCHAR(255) NOT NULL,
  payer_email VARCHAR(255) NULL,
  reference VARCHAR(255) NULL,
  amount DECIMAL(10,2) NOT NULL,
  transaction_date DATE NOT NULL,
  xero_updated_at TIMESTAMP NULL,
  outcome VARCHAR(20) NOT NULL,
  userid BIGINT UNSIGNED NULL,
  match_rule VARCHAR(20) NULL,
  donationid BIGINT UNSIGNED NULL,
  created_at TIMESTAMP NULL,
  updated_at TIMESTAMP NULL,
  PRIMARY KEY (id),
  UNIQUE KEY xero_bank_transactions_xero_id_unique (xero_id),
  KEY xero_bank_transactions_contact_id_index (contact_id),
  KEY xero_bank_transactions_outcome_index (outcome),
  KEY xero_bank_transactions_userid_index (userid),
  KEY xero_bank_transactions_donationid_index (donationid)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
