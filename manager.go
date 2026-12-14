package location

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"time"
)

// Driver corresponds to PHP's Drivers\Driver and resolves one lookup.
type Driver interface {
	Name() string
	Lookup(ctx context.Context, req Request) (Position, bool, error)
}

// Updatable corresponds to PHP's Drivers\Updatable.
type Updatable interface {
	Update(ctx context.Context) error
}

// Manager is the concurrent-safe equivalent of PHP's LocationManager.
type Manager struct {
	mu           sync.RWMutex
	primary      Driver
	fallbacks    []Driver
	totalTimeout time.Duration
	hasTimeout   bool
	testing      bool
	testingIP    string
	resolver     func(context.Context) Request
}

// ManagerOption configures NewManager.
type ManagerOption func(*Manager)

// WithDriver selects PHP's location.driver, for example WithDriver(IpApiDriver{}).
func WithDriver(d Driver) ManagerOption { return func(m *Manager) { m.primary = d } }

// WithFallbacks sets PHP's location.fallbacks in lookup order.
func WithFallbacks(drivers ...Driver) ManagerOption {
	drivers = slices.Clone(drivers)
	return func(m *Manager) { m.fallbacks = drivers }
}

// WithTotalTimeout sets PHP's location.total_timeout. Zero expires the budget immediately.
func WithTotalTimeout(d time.Duration) ManagerOption {
	return func(m *Manager) { m.totalTimeout, m.hasTimeout = d, true }
}

// WithTesting configures PHP's location.testing.enabled and location.testing.ip.
func WithTesting(enabled bool, ip string) ManagerOption {
	return func(m *Manager) { m.testing, m.testingIP = enabled, ip }
}

// WithRequestResolver sets the request provider, as in PHP's LocationManager::resolveRequestUsing.
func WithRequestResolver(fn func(context.Context) Request) ManagerOption {
	return func(m *Manager) { m.resolver = fn }
}

// NewManager builds a LocationManager with a primary driver and optional fallbacks.
func NewManager(opts ...ManagerOption) (*Manager, error) {
	m := &Manager{}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	for _, d := range m.Drivers() {
		if missingDriver(d) {
			return nil, &Error{Kind: ErrDriverNotFound, Op: "configure"}
		}
	}
	return m, nil
}

func missingDriver(d Driver) bool {
	if d == nil {
		return true
	}
	v := reflect.ValueOf(d)
	switch v.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return v.IsNil()
	default:
		return false
	}
}

// SetDriver replaces the primary driver, as in PHP's LocationManager::setDriver.
func (m *Manager) SetDriver(d Driver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.primary = d
}

// Drivers returns the primary and fallbacks in order, as in PHP's LocationManager::drivers.
func (m *Manager) Drivers() []Driver {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]Driver{m.primary}, m.fallbacks...)
}

func (m *Manager) driverNames() []string {
	var names []string
	if m != nil {
		for _, d := range m.Drivers() {
			if !missingDriver(d) {
				names = append(names, d.Name())
			}
		}
	}
	return names
}

// String describes the manager using its PHP driver names.
func (m *Manager) String() string {
	return fmt.Sprintf("location.Manager{drivers:%v}", m.driverNames())
}

// GoString describes the manager using its PHP driver names.
func (m *Manager) GoString() string { return m.String() }

// LogValue describes the manager for structured logging without driver settings.
func (m *Manager) LogValue() slog.Value { return slog.StringValue(m.String()) }

// MarshalJSON encodes the manager's driver names in lookup order.
func (m *Manager) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string][]string{"drivers": m.driverNames()})
}

// ResolveRequestUsing replaces the resolver, as in PHP's LocationManager::resolveRequestUsing.
func (m *Manager) ResolveRequestUsing(fn func(context.Context) Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resolver = fn
}

// Get resolves an explicit IP or obtains the request from the resolver, as in PHP's
// LocationManager::get. The testing IP takes precedence over the resolved client IP.
func (m *Manager) Get(ctx context.Context, ip string) (Position, bool) {
	ctx, cancel := m.budget(ctx)
	defer cancel()
	if ctx.Err() != nil {
		return Position{}, false
	}
	m.mu.RLock()
	resolver := m.resolver
	m.mu.RUnlock()
	var req Request
	if resolver != nil {
		req = resolver(ctx)
	}
	switch {
	case ip != "":
		req.IP = ip
	case m.testing:
		req.IP = m.testingIP
	case req.IP == "":
		req.IP = peerIP(req.PeerAddr)
	}
	return m.lookup(ctx, req)
}

// Lookup resolves a request against PHP's Driver::fallback chain.
func (m *Manager) Lookup(ctx context.Context, req Request) (Position, bool) {
	ctx, cancel := m.budget(ctx)
	defer cancel()
	if req.IP == "" {
		if m.testing {
			req.IP = m.testingIP
		} else {
			req.IP = peerIP(req.PeerAddr)
		}
	}
	return m.lookup(ctx, req)
}

func (m *Manager) budget(ctx context.Context) (context.Context, context.CancelFunc) {
	if m.hasTimeout {
		return context.WithTimeout(ctx, m.totalTimeout)
	}
	return ctx, func() {}
}

func (m *Manager) lookup(ctx context.Context, req Request) (Position, bool) {
	for _, d := range m.Drivers() {
		if ctx.Err() != nil {
			break
		}
		if missingDriver(d) {
			continue
		}
		pos, ok, err := d.Lookup(ctx, req)
		if err == nil && ok && !pos.IsEmpty() && ctx.Err() == nil {
			pos.IP, pos.Driver = req.IP, d.Name()
			return pos, true
		}
	}
	return Position{}, false
}

// Update runs PHP's location:update flow for Updatable drivers in lookup order.
// It reports "updating", then "updated" or "failed", and stops on the first failure.
func (m *Manager) Update(ctx context.Context, onProgress func(driverName, status string)) error {
	for _, d := range m.Drivers() {
		updatable, ok := d.(Updatable)
		if !ok || missingDriver(d) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name := d.Name()
		if onProgress != nil {
			onProgress(name, "updating")
		}
		if err := updatable.Update(ctx); err != nil {
			if onProgress != nil {
				onProgress(name, "failed")
			}
			return err
		}
		if onProgress != nil {
			onProgress(name, "updated")
		}
	}
	return ctx.Err()
}
