-- HAProxy Lua script for per-user rate limiting with graduated delays
-- Instead of rejecting requests, delays responses for heavy users

-- Configuration
local config = {
    -- Requests per second thresholds
    soft_limit = 10,     -- Start delaying above this
    hard_limit = 30,     -- Maximum delay at this rate

    -- Delay settings (milliseconds)
    min_delay_ms = 100,  -- Minimum delay when over soft limit
    max_delay_ms = 3000, -- Maximum delay for worst offenders (3 seconds)

    -- Safety limits
    max_concurrent_delays = 500,  -- Don't delay more than this many at once
}

-- Track concurrent delays (approximate - not perfectly thread-safe but good enough)
local concurrent_delays = 0

-- Get user identifier from request
-- Priority: X-User-Id header (set from loggedInAs query param) > IP address
local function get_user_id(txn)
    -- Try X-User-Id header (now set by HAProxy from loggedInAs query param)
    local user_id = txn.sf:req_hdr("X-User-Id")
    if user_id and user_id ~= "" then
        return "user:" .. user_id, true  -- return user_id and flag indicating logged-in
    end

    -- Fall back to source IP
    local ip = txn.sf:src()
    return "ip:" .. ip, false  -- return IP and flag indicating not logged-in
end

-- Get request rate from appropriate stick counter
-- Uses sc1 (per-user) for logged-in users, sc0 (per-IP) for anonymous
local function get_request_rate(txn, is_logged_in)
    if is_logged_in then
        -- sc1 tracks per-user rate (keyed by loggedInAs)
        local rate_str = txn.sf:sc1_http_req_rate()
        return tonumber(rate_str) or 0
    else
        -- sc0 tracks per-IP rate (fallback for anonymous)
        local rate_str = txn.sf:sc0_http_req_rate()
        return tonumber(rate_str) or 0
    end
end

-- Calculate delay based on request rate
-- Returns delay in milliseconds, or 0 if no delay needed
local function calculate_delay(rate)
    -- Ensure rate is a number
    rate = tonumber(rate) or 0

    if rate <= config.soft_limit then
        return 0
    end

    -- Linear interpolation between soft and hard limits
    local excess = rate - config.soft_limit
    local range = config.hard_limit - config.soft_limit
    local ratio = math.min(excess / range, 1.0)

    local delay = config.min_delay_ms + (config.max_delay_ms - config.min_delay_ms) * ratio
    return math.floor(delay)
end

-- Main rate limiting function - call from http-request, except for moderators (haproxy.cfg, is_privileged)
-- Returns: sets variable txn.rate_delay_ms with delay amount
core.register_action("rate_check", { "http-req" }, function(txn)
    local user_id, is_logged_in = get_user_id(txn)

    -- Get current request rate from appropriate stick counter:
    -- sc1 for logged-in users (per-user tracking via loggedInAs)
    -- sc0 for anonymous users (per-IP tracking)
    local rate = get_request_rate(txn, is_logged_in)

    local delay_ms = calculate_delay(rate)

    -- Safety check - don't delay if too many already waiting
    if delay_ms > 0 and concurrent_delays >= config.max_concurrent_delays then
        delay_ms = 0  -- Skip delay, let request through at full speed
    end

    -- Store for use in response phase or logging
    txn:set_var("txn.rate_delay_ms", delay_ms)
    txn:set_var("txn.rate_current", rate)
    txn:set_var("txn.rate_user_id", user_id)
end, 0)

-- Response delay function - call from http-response
-- Actually applies the delay before sending response to client
core.register_action("rate_delay", { "http-res" }, function(txn)
    local delay_ms = tonumber(txn:get_var("txn.rate_delay_ms")) or 0

    if delay_ms > 0 then
        concurrent_delays = concurrent_delays + 1

        -- core.msleep takes milliseconds; preserves the configured 100ms–3000ms range.
        core.msleep(delay_ms)

        concurrent_delays = concurrent_delays - 1

        -- Add header so client knows they were throttled (optional, for debugging)
        txn.http:res_add_header("X-Rate-Delayed", tostring(delay_ms) .. "ms")
    end
end, 0)

-- Fetch for logging/debugging - returns current delay for this request
core.register_fetches("rate_delay_ms", function(txn)
    return txn:get_var("txn.rate_delay_ms") or 0
end)

core.register_fetches("rate_current", function(txn)
    return txn:get_var("txn.rate_current") or 0
end)

