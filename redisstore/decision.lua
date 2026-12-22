-- All arithmetic is integer-valued and bounded below 2^53 by Config validation.
-- KEYS[1]: policy state hash. KEYS[2]: exact sliding-log events sorted set.
local algorithm = ARGV[1]
local limit, window, burst, cost = tonumber(ARGV[2]), tonumber(ARGV[3]), tonumber(ARGV[4]), tonumber(ARGV[5])
local clock = redis.call('TIME')
local wall = tonumber(clock[1]) * 1000000 + tonumber(clock[2])
local old = redis.call('HMGET', KEYS[1], 'last', 'start', 'current', 'previous', 'debt', 'tat', 'credit')
local now = math.max(wall, tonumber(old[1]) or wall)
local start = tonumber(old[2]) or math.floor(now / window) * window
local current, previous = tonumber(old[3]) or 0, tonumber(old[4]) or 0
local debt, tat, credit = tonumber(old[5]) or 0, tonumber(old[6]) or 0, tonumber(old[7]) or burst * window
local last = tonumber(old[1]) or now
local allowed, remaining, retry, reset = 0, 0, 0, now
local function ceildiv(a, b) return math.ceil(a / b) end
if algorithm == 'fixed-window' then
    local aligned = math.floor(now / window) * window
    if start ~= aligned then start, current = aligned, 0 end
    if current + cost <= limit then allowed, current = 1, current + cost end
    remaining, reset = limit - current, start + window
    if allowed == 0 then retry = reset - now end
elseif algorithm == 'sliding-window-log' then
    local expired = redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', now - window)
    for _, member in ipairs(expired) do
        current = current - tonumber(string.match(member, ':(%d+)$'))
        redis.call('ZREM', KEYS[2], member)
    end
    if current + cost <= limit then
        allowed, current = 1, current + cost
        -- Sequence makes events unique even when TIME returns identical timestamps.
        redis.call('HINCRBY', KEYS[1], 'seq', 1)
        local sequence = redis.call('HGET', KEYS[1], 'seq')
        redis.call('ZADD', KEYS[2], now, sequence .. ':' .. string.format('%d', cost))
    end
    local newest = redis.call('ZREVRANGE', KEYS[2], 0, 0, 'WITHSCORES')
    reset, remaining = tonumber(newest[2]) + window, limit - current
    if allowed == 0 then
        local needed = current + cost - limit
        local events = redis.call('ZRANGE', KEYS[2], 0, -1, 'WITHSCORES')
        for i = 1, #events, 2 do
            needed = needed - tonumber(string.match(events[i], ':(%d+)$'))
            if needed <= 0 then retry = tonumber(events[i+1]) + window - now; break end
        end
    end
elseif algorithm == 'sliding-window-counter' then
    local aligned = math.floor(now / window) * window
    if start ~= aligned then
        previous = 0
        if start + window == aligned then previous = current end
        current, start = 0, aligned
    end
    local elapsed = now - start
    local used = current * window + previous * (window - elapsed)
    if used + cost * window <= limit * window then
        allowed, current, used = 1, current + cost, used + cost * window
    end
    remaining, reset = math.floor((limit * window - used) / window), start + window
    if current > 0 then reset = reset + window end
    if allowed == 0 then
        if previous > 0 and current + cost <= limit then
            retry = ceildiv(used + cost * window - limit * window, previous)
        else
            retry = window - elapsed
            if current + cost > limit then retry = retry + ceildiv((current + cost - limit) * window, current) end
        end
    end
elseif algorithm == 'token-bucket' then
    local elapsed = now - last
    local capacity = burst * window
    if elapsed >= ceildiv(capacity - credit, limit) then credit = capacity else credit = credit + elapsed * limit end
    if cost * window <= credit then allowed, credit = 1, credit - cost * window end
    remaining, reset = math.floor(credit / window), now + ceildiv(capacity - credit, limit)
    if allowed == 0 then retry = ceildiv(cost * window - credit, limit) end
elseif algorithm == 'leaky-bucket' then
    local elapsed = now - last
    if elapsed >= ceildiv(debt, limit) then debt = 0 else debt = debt - elapsed * limit end
    local capacity = burst * window
    if debt + cost * window <= capacity then allowed, debt = 1, debt + cost * window end
    remaining, reset = math.floor((capacity - debt) / window), now + ceildiv(debt, limit)
    if allowed == 0 then retry = ceildiv(debt + cost * window - capacity, limit) end
elseif algorithm == 'gcra' then
    local interval = ceildiv(window, limit)
    debt = math.max(0, tat - now)
    -- Compare relative debt before adding absolute wall time. Rejected large
    -- costs must not produce intermediate timestamps beyond Lua's exact range.
    local next_debt = debt + cost * interval
    if next_debt <= burst * interval then
        allowed, debt = 1, next_debt
        tat = now + debt
    end
    remaining, reset = math.floor((burst * interval - debt) / interval), now + debt
    if allowed == 0 then retry = next_debt - burst * interval end
else
    return redis.error_reply('unknown trafik algorithm')
end
redis.call('HSET', KEYS[1], 'last', now, 'start', start, 'current', current, 'previous', previous, 'debt', debt, 'tat', tat, 'credit', credit)
local ttl = math.max(1, ceildiv(reset - wall, 1000))
redis.call('PEXPIRE', KEYS[1], ttl)
if algorithm == 'sliding-window-log' then redis.call('PEXPIRE', KEYS[2], ttl) end
return {allowed, remaining, retry, reset}
