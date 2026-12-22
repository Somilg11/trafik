package trafik

// All times and durations below are integer microseconds. Bucket debt is stored
// as microseconds * quota units, avoiding floating-point token drift.
type event struct{ at, cost int64 }
type state struct {
	key                      string
	index                    int
	expires                  int64
	start, current, previous int64
	last, debt, tat, credit  int64
	events                   []event
}

func evaluate(c Config, s *state, now, cost int64) Decision {
	w := c.Window.Microseconds()
	if now < s.last {
		now = s.last
	}
	s.last = now
	var remaining, retry, reset int64
	allowed := false
	switch c.Algorithm {
	case FixedWindow:
		start := now / w * w
		if s.start != start {
			s.start, s.current = start, 0
		}
		allowed = s.current+cost <= c.Limit
		if allowed {
			s.current += cost
		}
		remaining = c.Limit - s.current
		reset = start + w
		if !allowed {
			retry = reset - now
		}
	case SlidingWindowLog:
		cut := 0
		for cut < len(s.events) && s.events[cut].at <= now-w {
			s.current -= s.events[cut].cost
			cut++
		}
		if cut > 0 {
			// Copy live entries so an expired prefix cannot retain an unbounded backing array.
			copy(s.events, s.events[cut:])
			s.events = s.events[:len(s.events)-cut]
			if len(s.events) == 0 {
				s.events = nil
			}
		}
		allowed = s.current+cost <= c.Limit
		if allowed {
			s.events = append(s.events, event{now, cost})
			s.current += cost
		}
		remaining = c.Limit - s.current
		reset = s.events[len(s.events)-1].at + w
		if !allowed {
			needed := s.current + cost - c.Limit
			for _, e := range s.events {
				needed -= e.cost
				if needed <= 0 {
					retry = e.at + w - now
					break
				}
			}
		}
	case SlidingWindowCounter:
		start := now / w * w
		if s.start != start {
			s.previous = 0
			if s.start+w == start {
				s.previous = s.current
			}
			s.current, s.start = 0, start
		}
		elapsed := now - start
		used := s.current*w + s.previous*(w-elapsed)
		allowed = used+cost*w <= c.Limit*w
		if allowed {
			s.current += cost
			used += cost * w
		}
		remaining = (c.Limit*w - used) / w
		reset = start + w
		if s.current > 0 {
			reset += w
		}
		if !allowed {
			excess := used + cost*w - c.Limit*w
			if s.previous > 0 && s.current+cost <= c.Limit {
				retry = ceil(excess, s.previous)
			} else {
				retry = w - elapsed
				if s.current+cost > c.Limit {
					retry += ceil((s.current+cost-c.Limit)*w, s.current)
				}
			}
		}
	case TokenBucket:
		capacity := c.Burst * w
		elapsed := now - s.start
		if elapsed < 0 {
			elapsed = 0
		}
		if elapsed >= ceil(capacity-s.credit, c.Limit) {
			s.credit = capacity
		} else {
			s.credit += elapsed * c.Limit
		}
		s.start = now
		allowed = cost*w <= s.credit
		if allowed {
			s.credit -= cost * w
		}
		remaining = s.credit / w
		reset = now + ceil(capacity-s.credit, c.Limit)
		if !allowed {
			retry = ceil(cost*w-s.credit, c.Limit)
		}
	case LeakyBucket:
		elapsed := now - s.start
		if elapsed < 0 {
			elapsed = 0
		}
		if elapsed >= ceil(s.debt, c.Limit) {
			s.debt = 0
		} else {
			s.debt -= elapsed * c.Limit
		}
		s.start = now
		capacity := c.Burst * w
		allowed = s.debt+cost*w <= capacity
		if allowed {
			s.debt += cost * w
		}
		remaining = (capacity - s.debt) / w
		reset = now + ceil(s.debt, c.Limit)
		if !allowed {
			retry = ceil(s.debt+cost*w-capacity, c.Limit)
		}
	case GCRA:
		interval := ceil(w, c.Limit)
		debt := s.tat - now
		if debt < 0 {
			debt = 0
		}
		nextDebt := debt + cost*interval
		allowed = nextDebt <= c.Burst*interval
		if allowed {
			debt = nextDebt
			s.tat = now + debt
		}
		remaining = (c.Burst*interval - debt) / interval
		reset = now + debt
		if !allowed {
			retry = nextDebt - c.Burst*interval
		}

	}
	s.expires = reset
	return Decision{allowed, remaining, duration(retry), fromMicros(reset)}
}
