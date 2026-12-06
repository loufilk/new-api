package scopedoriginalpgqa

import "testing"

func TestScopedOriginalPGSelectionCannotReachOrdinaryWithTagOrOptIn(t *testing.T) {
	for _, tc := range []struct {
		tagged bool
		optIn  string
		want   Mode
	}{
		{false, "", Ordinary}, {false, OptInValue, Refuse}, {true, "", Refuse},
		{true, "wrong", Refuse}, {true, OptInValue, Dedicated},
	} {
		if got := Selection(tc.tagged, tc.optIn); got != tc.want {
			t.Fatal("unexpected test selection routing")
		}
	}
}

func TestScopedOriginalPGSelectionRejectsAlternativeSelectorsWithoutConnecting(t *testing.T) {
	values := map[string]string{"test.run": ExactTest, "test.count": "1", "test.skip": "", "test.list": "", "test.cpu": "", "test.bench": "", "test.fuzz": "", "test.fuzzworker": "false"}
	read := func(key string) (string, bool) { v, ok := values[key]; return v, ok }
	if !ExactSelectors(read, true) || ExactSelectors(read, false) {
		t.Fatal("explicit single run required")
	}
	for key, wrong := range map[string]string{"test.run": "TestScoped", "test.skip": ".", "test.list": ".", "test.count": "0", "test.cpu": "2,4", "test.bench": ".", "test.fuzz": ".", "test.fuzzworker": "true"} {
		before := values[key]
		values[key] = wrong
		if ExactSelectors(read, true) {
			t.Fatalf("alternative selector was accepted: %s", key)
		}
		values[key] = before
	}
	delete(values, "test.skip")
	if ExactSelectors(read, true) {
		t.Fatal("unrecognized selector could not prove test selection")
	}
}
