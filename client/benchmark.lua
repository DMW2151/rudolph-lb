-- Zipf traffic with periodic phase shifts (reshuffled hot keys each phase).
-- WRK_KEY_SPACE_SIZE, WRK_DURATION, WRK_ZIPF_S, WRK_ZIPF_MODE ("fixed"|"ramp").

local n              = tonumber(os.getenv("WRK_KEY_SPACE_SIZE")) or 4096
local phase_duration = 10  -- seconds per phase
local duration       = tonumber(os.getenv("WRK_DURATION")) or 30
local num_phases     = math.max(math.floor(duration / phase_duration), 1)
local zipf_s    = tonumber(os.getenv("WRK_ZIPF_S")) or 1.0
local zipf_mode = os.getenv("WRK_ZIPF_MODE") or "fixed"

local function shuffle(arr)
    for i = #arr, 2, -1 do
        local j = math.random(i)
        arr[i], arr[j] = arr[j], arr[i]
    end
    return arr
end

local function init_zipf_permuted(perm, s)
    local H = 0
    for i = 1, n do H = H + (1 / (i ^ s)) end

    local cdf_keys = {}
    local cumulative = 0
    for rank = 1, n do
        cumulative = cumulative + (1 / (rank ^ s)) / H
        cdf_keys[rank] = {cumulative, perm[rank]}
    end
    return cdf_keys
end

-- ramp mode: s steps 1.0 → 2.0
local zipf_steps = {1.0, 1.2, 1.4, 1.6, 1.8, 2.0}
local phases_per_step = math.ceil(num_phases / #zipf_steps)

local phases = {}
for p = 1, num_phases do
    local s
    if zipf_mode == "ramp" then
        local step = math.min(math.ceil(p / phases_per_step), #zipf_steps)
        s = zipf_steps[step]
    else
        s = zipf_s
    end

    local perm = {}
    for i = 1, n do perm[i] = i - 1 end
    shuffle(perm)
    phases[p] = init_zipf_permuted(perm, s)
end

local test_start = nil

request = function()
    if test_start == nil then
        test_start = os.time()
    end

    local elapsed   = os.time() - test_start
    local phase_idx = math.floor(elapsed / phase_duration) + 1
    phase_idx = math.min(phase_idx, num_phases)

    -- Sample from current phase's Zipf distribution via inverse CDF
    local cdf = phases[phase_idx]
    local u   = math.random()

    local lo, hi = 1, n
    while lo < hi do
        local mid = math.floor((lo + hi) / 2)
        if u <= cdf[mid][1] then
            hi = mid
        else
            lo = mid + 1
        end
    end
    return wrk.format("GET", "/work?request_key=" .. cdf[lo][2])
end
