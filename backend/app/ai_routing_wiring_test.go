package app

import (
	"reflect"
	"testing"

	"myblogx/conf"
)

func TestReferencedAIProfiles_MatchesPrimaryAndFallbackSorted(t *testing.T) {
	profiles := map[string]conf.AIProfile{
		"default": {ProviderID: "1001", FallbackProviderID: "1002"},
		"fast":    {ProviderID: "1003", FallbackProviderID: "1001"},
		"strong":  {ProviderID: "1002"},
	}

	got1001 := referencedAIProfiles(profiles, "1001")
	want1001 := []string{"default", "fast"}
	if !reflect.DeepEqual(got1001, want1001) {
		t.Fatalf("1001 引用档位 = %v, want %v", got1001, want1001)
	}

	got1002 := referencedAIProfiles(profiles, "1002")
	want1002 := []string{"default", "strong"}
	if !reflect.DeepEqual(got1002, want1002) {
		t.Fatalf("1002 引用档位 = %v, want %v", got1002, want1002)
	}

	if gotNone := referencedAIProfiles(profiles, "9999"); len(gotNone) != 0 {
		t.Fatalf("未引用的配置应返回空，得到 %v", gotNone)
	}
}
