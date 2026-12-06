// Package localwriterowners publishes process-local callback owners before
// their producers start. Publication is not a database writer fence.
package localwriterowners

import (
	"errors"
	"sync/atomic"
)

type Kind uint8

const (
	ImmediateRefund Kind = iota
	LegacyRefund
	AuthCacheHydration
	kindCount
)

var (
	errInvalidBindings = errors.New("invalid local writer owner registration")
	errOccupiedSlot    = errors.New("local writer owner already registered")
)

// Every typed slot used by a producer is declared once, in its owning
// package. The identity prevents a different slot/type from reading it.
type slotIdentity struct{ _ byte }

type Slot[T any] struct {
	kind     Kind
	identity *slotIdentity
}

func NewSlot[T any](kind Kind) Slot[T] {
	return Slot[T]{kind: kind, identity: new(slotIdentity)}
}

type Binding struct {
	kind     Kind
	identity *slotIdentity
	owner    any
}

// Prepare has no process side effects. Nil owners cannot be published.
func (s Slot[T]) Prepare(owner *T) Binding {
	if owner == nil {
		return Binding{}
	}
	return Binding{kind: s.kind, identity: s.identity, owner: owner}
}

type ownerSnapshot [kindCount]Binding

// Registry has an empty, usable zero value and no uninstall operation.
// Published entries and slot identities are never replaced.
type Registry struct {
	active atomic.Pointer[ownerSnapshot]
}

var process Registry

func PublishProcess(bindings ...Binding) error { return process.Publish(bindings...) }

// Publish commits every supplied binding together or leaves all of them
// untouched. Existing entries for independent slots are preserved.
// Callers must publish before starting any affected producer; queued work
// cannot be adopted, and a publication is not permission to close resources.
func (r *Registry) Publish(bindings ...Binding) error {
	if len(bindings) == 0 || len(bindings) > int(kindCount) {
		return errInvalidBindings
	}
	var seen [kindCount]bool
	for _, b := range bindings {
		if b.kind >= kindCount || b.identity == nil || b.owner == nil || seen[b.kind] {
			return errInvalidBindings
		}
		seen[b.kind] = true
	}
	for {
		prior := r.active.Load()
		next := new(ownerSnapshot)
		if prior != nil {
			*next = *prior
		}
		for _, b := range bindings {
			if next[b.kind].identity != nil {
				return errOccupiedSlot
			}
			next[b.kind] = b
		}
		if r.active.CompareAndSwap(prior, next) {
			return nil
		}
	}
}

func (s Slot[T]) Load(r *Registry) *T {
	active := r.active.Load()
	if active == nil || s.identity == nil || s.kind >= kindCount {
		return nil
	}
	entry := active[s.kind]
	if entry.identity != s.identity {
		return nil
	}
	owner, _ := entry.owner.(*T)
	return owner
}

func (s Slot[T]) LoadProcess() *T { return s.Load(&process) }
