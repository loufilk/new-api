package jsplugin

import "errors"

var errUntrackedScheduledHook = errors.New("standalone runtime rejects provider scheduled hooks without durable execution evidence")

// RejectUntrackedScheduledHooks installs a permanent process restriction before
// startup sync. It also protects subsequent uploads, activation, reloads and
// router-preparer replacements; a worker session lock cannot deduplicate a
// provider POST whose successful response was lost.
func (r *Registry) RejectUntrackedScheduledHooks() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, plugin := range effectivePlugins(filterDisabledFactory(r.factory, r.disabledFactory), r.override) {
		if plugin.HasProviderHook("scheduled") {
			return errUntrackedScheduledHook
		}
	}
	r.rejectUntrackedScheduledHooks = true
	return nil
}

func (r *Registry) ValidateRuntimePlugin(plugin *LoadedPlugin) error {
	if plugin == nil {
		return errors.New("runtime plugin is unavailable")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.rejectUntrackedScheduledHooks && plugin.HasProviderHook("scheduled") {
		return errUntrackedScheduledHook
	}
	return nil
}
