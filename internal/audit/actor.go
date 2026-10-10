package audit

import "github.com/google/uuid"

// Actor is who is doing something, carried from the HTTP layer down to the row.
//
// It exists because every write in this system needs to record an actor, and
// passing two loose values (a *uuid.UUID and a string) through three layers is
// how one of them ends up forgotten. A single value cannot be half-supplied.
//
// The zero Actor is invalid on purpose: Log refuses an entry with no actor type,
// so a service that forgets to pass one fails immediately and visibly rather
// than writing rows nobody can attribute.
type Actor struct {
	// ID is nil for a system job, and only for a system job.
	ID   *uuid.UUID
	Type string

	// Reason is free text the caller chose. Kept on the Actor rather than
	// passed separately because every call site that has one has it here.
	Reason string
}

// Staff is a signed-in staff member, from a token.
func Staff(id uuid.UUID) Actor {
	return Actor{ID: &id, Type: ActorStaff}
}

// Operator is a signed-in operator user.
func Operator(id uuid.UUID) Actor {
	return Actor{ID: &id, Type: ActorOperator}
}

// Supplier is a signed-in reseller, acting on their own wallet and stock.
func Supplier(id uuid.UUID) Actor {
	return Actor{ID: &id, Type: ActorSupplier}
}

// Customer is a signed-in customer acting on their own account.
func Customer(id uuid.UUID) Actor {
	return Actor{ID: &id, Type: ActorCustomer}
}

// System is a job, a timer, or a command-line tool on the server.
//
// why should say which, because "system" on its own tells a reader nothing when
// they are trying to work out how a router ended up under the wrong operator.
func System(why string) Actor {
	return Actor{Type: ActorSystem, Reason: why}
}

// Entry starts an entry for this actor. The caller fills in the rest.
//
// This is the only way the actor fields should be set, so that adding a field to
// Actor later reaches every call site without touching any of them.
func (a Actor) Entry(action string) Entry {
	return Entry{
		ActorID:   a.ID,
		ActorType: a.Type,
		Action:    action,
		Reason:    a.Reason,
	}
}

// Valid reports whether this actor can be recorded.
//
// Checked by services before they do the work, not only by Log after it. An
// audit row that cannot be written must stop the action, and finding that out
// after the router row is already created is too late.
func (a Actor) Valid() bool {
	if a.Type == "" {
		return false
	}
	// A person without an id is unattributable, and a system job with one is
	// claiming to be a person. Both are wrong in a way that only shows up
	// months later when somebody reads the log.
	if a.Type == ActorSystem {
		return a.ID == nil
	}
	return a.ID != nil
}
