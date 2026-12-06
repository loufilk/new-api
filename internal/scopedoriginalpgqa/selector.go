// Package scopedoriginalpgqa contains only a pure selector for the scoped
// original-PG test harness. Only test files import it; it cannot open a socket
// or change bootstrap, schema, or ordinary application configuration.
package scopedoriginalpgqa

const (
	OptInEnvironment = "TEST_SCOPED_CHAT_ORIGINAL_PG"
	OptInValue       = "owned-disposable-original-owner-no-egress"
	ExactTest        = "^TestScopedChatOriginalPGFreshHold$"
)

type Mode uint8

const (
	Refuse Mode = iota
	Ordinary
	Dedicated
)

func Selection(tagged bool, optIn string) Mode {
	if tagged {
		if optIn != OptInValue {
			return Refuse
		}
		return Dedicated
	}
	if optIn != "" {
		return Refuse
	}
	return Ordinary
}

// Read a parsed flag, returning both its value and whether it is registered.
// Reject unsupported/missing flags instead of permitting generic selection.
func ExactSelectors(read func(string) (string, bool), countExplicit bool) bool {
	if read == nil || !countExplicit {
		return false
	}
	for key, want := range map[string]string{
		"test.run": ExactTest, "test.count": "1", "test.skip": "", "test.list": "", "test.cpu": "",
		"test.bench": "", "test.fuzz": "", "test.fuzzworker": "false",
	} {
		if got, exists := read(key); !exists || got != want {
			return false
		}
	}
	return true
}
