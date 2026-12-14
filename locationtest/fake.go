// Package locationtest provides the Go equivalent of PHP's LocationFake.
package locationtest

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/bowerbird-si/laravel-go-location"
)

// Rule maps an IP pattern to a position, as in PHP's Location::fake response map.
type Rule struct {
	Pattern  string
	Position location.Position
}

// Fake is a concurrent-safe implementation of PHP's LocationFake.
type Fake struct {
	rules   []Rule
	manager *location.Manager
	mu      sync.Mutex
	lookups []string
}

var _ location.Driver = (*Fake)(nil)

// NewFake builds a LocationFake from a map. Exact keys are tried first, then
// wildcard keys in lexical order. Use NewFakeOrdered for PHP insertion order.
func NewFake(responses map[string]location.Position, manager ...*location.Manager) *Fake {
	keys := make([]string, 0, len(responses))
	for key := range responses {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left, right := strings.Contains(keys[i], "*"), strings.Contains(keys[j], "*")
		if left != right {
			return !left
		}
		return keys[i] < keys[j]
	})
	rules := make([]Rule, 0, len(keys))
	for _, key := range keys {
		rules = append(rules, Rule{Pattern: key, Position: responses[key]})
	}
	return NewFakeOrdered(rules, manager...)
}

// NewFakeOrdered builds a LocationFake that uses the first matching rule, as in PHP.
func NewFakeOrdered(rules []Rule, manager ...*location.Manager) *Fake {
	f := &Fake{rules: slices.Clone(rules)}
	if len(manager) > 0 {
		f.manager = manager[0]
	}
	return f
}

// Name identifies this driver as a fake.
func (*Fake) Name() string { return "fake" }

// IsLocationTestFake identifies PHP's LocationFake equivalent to framework adapters.
func (*Fake) IsLocationTestFake() bool { return true }

// Get mirrors PHP's LocationFake::get and records the IP, including unmatched requests.
func (f *Fake) Get(ctx context.Context, ip string) (location.Position, bool) {
	pos, ok, _ := f.Lookup(ctx, location.Request{IP: ip})
	return pos, ok
}

// Lookup implements location.Driver using the same rules as PHP's LocationFake::get.
func (f *Fake) Lookup(ctx context.Context, req location.Request) (location.Position, bool, error) {
	if err := ctx.Err(); err != nil {
		return location.Position{}, false, err
	}
	ip := req.IP
	if ip == "" {
		ip = "127.0.0.1"
	}
	f.mu.Lock()
	f.lookups = append(f.lookups, ip)
	f.mu.Unlock()
	for _, rule := range f.rules {
		if matches(rule.Pattern, ip) {
			pos := rule.Position
			pos.IP = ip
			return pos, true, nil
		}
	}
	return location.Position{}, false, nil
}

// Drivers forwards to the optional manager, as in PHP's LocationFake::__call.
func (f *Fake) Drivers() []location.Driver {
	if f.manager == nil {
		return nil
	}
	return f.manager.Drivers()
}

// Lookups returns a copy of the IPs passed to the fake, in recorded order.
func (f *Fake) Lookups() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.lookups)
}

// Reset clears recorded IPs and retains the configured responses.
func (f *Fake) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups = nil
}

func matches(pattern, value string) bool {
	prefix, rest, wildcard := strings.Cut(pattern, "*")
	if !wildcard {
		return prefix == value
	}
	value, ok := strings.CutPrefix(value, prefix)
	if !ok {
		return false
	}
	for {
		part, next, more := strings.Cut(rest, "*")
		if !more {
			return strings.HasSuffix(value, part)
		}
		_, value, ok = strings.Cut(value, part)
		if !ok {
			return false
		}
		rest = next
	}
}
