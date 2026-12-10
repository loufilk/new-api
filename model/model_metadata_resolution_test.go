package model

import (
	"fmt"
	"testing"
)

func TestModelMetadataRuleOrder(t *testing.T) {
	// Row indexes distinguish duplicate records with the same name and rule.
	records := []Model{
		{NameRule: NameRuleContains, ModelName: "part"},
		{NameRule: NameRuleSuffix, ModelName: "end"},
		{NameRule: NameRulePrefix, ModelName: "pre"},
		{NameRule: NameRulePrefix, ModelName: "prefix"},
		{NameRule: NameRuleExact, ModelName: "prefix-end"},
		{NameRule: NameRuleExact, ModelName: "prefix-end"},
		{NameRule: NameRuleExact, ModelName: "unrequested"},
		{NameRule: NameRuleSuffix, ModelName: "-end"},
		{NameRule: NameRuleContains, ModelName: "part-only"},
		{NameRule: NameRulePrefix, ModelName: "pre"},
		{NameRule: 77, ModelName: "invalid"},
		{NameRule: NameRulePrefix, ModelName: "前"},
		{NameRule: NameRuleSuffix, ModelName: "缀"},
	}
	names := []string{"prefix-end", "prefix-part-end", "part-end", "part-only", "part-only", "invalid", "前缀", "后缀", "PRE", ""}
	check := func(records []Model, names []string, want map[string]int) {
		t.Helper()
		got := resolveModelMetadata(records, names)
		if len(got) != len(want) {
			t.Fatalf("resolved %d names, want %d", len(got), len(want))
		}
		for name, index := range want {
			if got[name] != &records[index] {
				t.Errorf("%q should use record %d", name, index)
			}
		}
	}
	check(records, names, map[string]int{"prefix-end": 5, "unrequested": 6, "prefix-part-end": 2, "part-end": 1, "part-only": 0, "前缀": 11, "后缀": 12})
	check(records, nil, map[string]int{"prefix-end": 5, "unrequested": 6})
	check([]Model{
		{NameRule: NameRuleSuffix, ModelName: "long-end"},
		{NameRule: NameRulePrefix, ModelName: "long-prefix"},
		{NameRule: NameRuleSuffix, ModelName: "end"},
		{NameRule: NameRulePrefix, ModelName: "long"},
	}, []string{"long-prefix-a", "a-long-end", "long-prefix-long-end", "l", ""}, map[string]int{
		"long-prefix-a": 1, "a-long-end": 0, "long-prefix-long-end": 1,
	})
	check([]Model{{NameRule: NameRuleContains}, {NameRule: NameRuleSuffix}, {NameRule: NameRulePrefix}}, []string{"", "a"}, map[string]int{"": 2, "a": 2})
}

func BenchmarkModelMetadataResolution(b *testing.B) {
	for _, size := range []int{16, 4096} {
		for _, mode := range []string{"exact", "mixed", "affix_miss"} {
			b.Run(fmt.Sprintf("%s/%d", mode, size), func(b *testing.B) {
				var records []Model
				names := make([]string, size)
				for i := range names {
					names[i] = fmt.Sprintf("vendor-%03d/model-%04d/tier-%03d", i%128, i, i%63)
					if mode == "exact" || mode == "mixed" && i%3 == 0 {
						records = append(records, Model{NameRule: NameRuleExact, ModelName: names[i]})
					}
				}
				if mode != "exact" {
					for i := 0; i < min(128, size); i++ {
						prefix, suffix := fmt.Sprintf("vendor-%03d/", i*2), fmt.Sprintf("/tier-%03d", i*2)
						if mode == "affix_miss" {
							prefix = "other-" + prefix
							suffix += "-other"
						}
						records = append(records, Model{NameRule: NameRulePrefix, ModelName: prefix}, Model{NameRule: NameRuleSuffix, ModelName: suffix})
					}
					records = append(records, Model{NameRule: NameRuleContains, ModelName: "/model-"})
				}
				b.ReportAllocs()
				for b.Loop() {
					if len(resolveModelMetadata(records, names)) != size {
						b.Fatal("incomplete result")
					}
				}
			})
		}
	}
}
