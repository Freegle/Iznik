package utils

// UserNameSQL is a member's name as a select expression on the users table: fullname, else first
// and last name, else an empty string. It is never NULL, so it scans into a string. Scanning a bare fullname
// into a string fails for a member who has none, and the failure is reported to Sentry while the
// caller carries on with "" (Sentry GO-9K, the ModTools chat review queue).
const UserNameSQL = "COALESCE(NULLIF(fullname, ''), NULLIF(TRIM(CONCAT_WS(' ', firstname, lastname)), ''), '')"
