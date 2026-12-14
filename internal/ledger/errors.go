// Package ledger holds the business rules for bookings (price tier, spending
// limit, cancellation eligibility, kiosk targets) and the transactional
// operations that book against a user's tab. Member, kiosk and admin handlers
// share it, and each modal uses the same rule functions as its action.
package ledger

// Kind classifies a ledger error so handlers can map it to an HTTP status.
type Kind int

const (
	// NotFound: the referenced record does not exist (404).
	NotFound Kind = iota + 1
	// Forbidden: the actor may not do this (403).
	Forbidden
	// Invalid: the request violates a business rule or validation (400).
	Invalid
	// Conflict: the state changed concurrently, e.g. already cancelled (409).
	Conflict
)

func (k Kind) String() string {
	switch k {
	case NotFound:
		return "not_found"
	case Forbidden:
		return "forbidden"
	case Invalid:
		return "invalid"
	case Conflict:
		return "conflict"
	}
	return "unknown"
}

// Error is a typed, user-presentable (German) ledger error.
type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func notFound(msg string) *Error  { return &Error{Kind: NotFound, Msg: msg} }
func forbidden(msg string) *Error { return &Error{Kind: Forbidden, Msg: msg} }
func invalid(msg string) *Error   { return &Error{Kind: Invalid, Msg: msg} }
func conflict(msg string) *Error  { return &Error{Kind: Conflict, Msg: msg} }
