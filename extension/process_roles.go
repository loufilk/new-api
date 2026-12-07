package extension

import "fmt"

// ProcessRole assigns a runtime contribution to one standalone process. The
// empty value preserves the legacy combined composition and is not a manifest.
type ProcessRole string

const (
	ProcessGateway ProcessRole = "gateway"
	ProcessAdmin   ProcessRole = "admin"
	ProcessWorker  ProcessRole = "worker"
)

func (p ProcessRole) Valid() bool {
	return p == ProcessGateway || p == ProcessAdmin || p == ProcessWorker
}

// ValidateStandaloneManifest checks the whole build before any contribution
// runs. Schema-only extensions also require explicit approval by the host.
// Runtime processes never execute their schema/data migration descriptors.
func (r *Registry) ValidateStandaloneManifest(knownExtensions []string) error {
	if r == nil {
		return ErrNilRegistry
	}
	known := make(map[string]bool, len(knownExtensions))
	for _, name := range knownExtensions {
		known[name] = name != ""
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, set := range r.modelSets {
		if !known[set.Extension] {
			return fmt.Errorf("extension %s has no standalone process manifest", set.Extension)
		}
	}
	for _, step := range r.dataSteps {
		if !known[step.Extension] {
			return fmt.Errorf("extension %s has no standalone process manifest", step.Extension)
		}
	}
	for _, set := range r.routeSets {
		if !known[set.Extension] || (set.Owner != ProcessGateway && set.Owner != ProcessAdmin) {
			return fmt.Errorf("route set %s has no standalone ingress owner", set.id())
		}
	}
	for _, set := range r.lifecycleSets {
		if !known[set.Extension] || !set.Owner.Valid() {
			return fmt.Errorf("lifecycle set %s has no standalone process owner", set.id())
		}
	}
	return nil
}

// ApplyRoutesForProcess retains each descriptor's original middleware scope
// and registration order. Unowned contributions are never silently omitted.
func (r *Registry) ApplyRoutesForProcess(scopes RouteScopes, priority RoutePriority, role ProcessRole) error {
	if !role.Valid() || !priority.valid() || scopes.Engine == nil {
		return fmt.Errorf("extension: invalid standalone route composition")
	}
	for _, set := range r.RouteSets() {
		if set.Owner != ProcessGateway && set.Owner != ProcessAdmin {
			return fmt.Errorf("route set %s has no standalone ingress owner", set.id())
		}
	}
	for _, set := range r.RouteSetsFor(priority) {
		if set.Owner != role {
			continue
		}
		var err error
		if set.RegisterScoped != nil {
			err = set.RegisterScoped(scopes)
		} else {
			err = set.Register(scopes.Engine)
		}
		if err != nil {
			return fmt.Errorf("route set %s failed: %w", set.id(), err)
		}
	}
	return nil
}

func (r *Registry) ApplyLifecycleForProcess(phase LifecyclePhase, role ProcessRole) error {
	if !role.Valid() || !phase.valid() {
		return fmt.Errorf("extension: invalid standalone lifecycle composition")
	}
	for _, set := range r.LifecycleSetsFor(phase) {
		if !set.Owner.Valid() {
			return fmt.Errorf("lifecycle set %s has no standalone process owner", set.id())
		}
		if set.Owner == role {
			if err := set.Run(); err != nil {
				return fmt.Errorf("lifecycle set %s failed: %w", set.id(), err)
			}
		}
	}
	return nil
}
