package location

import "errors"

var (
	// ErrDriverNotFound corresponds to PHP's DriverDoesNotExistException.
	ErrDriverNotFound = errors.New("driver not found")
	// ErrInvalidConfig identifies invalid location settings.
	ErrInvalidConfig = errors.New("invalid configuration")
	// ErrInvalidIP identifies a malformed IP address.
	ErrInvalidIP = errors.New("invalid IP address")
	// ErrNotFound indicates that the provider has no usable position.
	ErrNotFound = errors.New("position not found")
	// ErrTimeout indicates an expired operation deadline.
	ErrTimeout = errors.New("operation timed out")
	// ErrResponseTooLarge indicates that a body exceeded its configured limit.
	ErrResponseTooLarge = errors.New("response too large")
	// ErrUntrustedProxy indicates that a direct peer cannot supply Cloudflare headers.
	ErrUntrustedProxy = errors.New("untrusted proxy")
	// ErrUnsafeURL indicates an invalid or unsupported HTTP endpoint.
	ErrUnsafeURL = errors.New("unsafe URL")
	// ErrArchiveInvalid indicates an invalid or unsafe MaxMind update archive.
	ErrArchiveInvalid = errors.New("invalid database archive")
	// ErrDatabaseInvalid indicates that a MaxMind database cannot be used.
	ErrDatabaseInvalid = errors.New("invalid database")
	// ErrSSRFBlocked indicates an outbound connection blocked by the network policy.
	ErrSSRFBlocked = errors.New("outbound target blocked")
)

// Error describes a location failure. Match Kind with errors.Is.
type Error struct {
	Kind    error
	Driver  string
	Op      string
	Message string
}

// Error returns a description of the failed operation.
func (e *Error) Error() string {
	message := "location"
	if e.Driver != "" {
		message += " " + e.Driver
	}
	if e.Op != "" {
		message += " " + e.Op
	}
	if e.Kind != nil {
		message += ": " + e.Kind.Error()
	}
	if e.Message != "" {
		message += ": " + e.Message
	}
	return message
}

// Unwrap returns the error category.
func (e *Error) Unwrap() error { return e.Kind }
