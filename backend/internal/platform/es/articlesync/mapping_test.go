package articlesync_test

import (
	"encoding/json"
	"testing"

	"myblogx/internal/platform/es/articlesync"
)

// TestArticleMappingReplicasAndDateFields verifies BUG-083:
// article_mapping.json must use auto_expand_replicas ("0-1") instead of a fixed
// replica count (avoiding permanent yellow on single-node clusters), and no date
// property may declare an illegal null_value like "null".
func TestArticleMappingReplicasAndDateFields(t *testing.T) {
	var root map[string]any
	if err := json.Unmarshal([]byte((articlesync.ArticleRow{}).Mapping()), &root); err != nil {
		t.Fatalf("parse article_mapping.json failed: %v", err)
	}

	settings, ok := root["settings"].(map[string]any)
	if !ok {
		t.Fatalf("mapping missing settings object: %#v", root)
	}
	if _, hasFixed := settings["number_of_replicas"]; hasFixed {
		t.Fatalf("mapping must not hardcode number_of_replicas: %#v", settings)
	}
	if idxObj, ok := settings["index"].(map[string]any); ok {
		if _, hasFixed := idxObj["number_of_replicas"]; hasFixed {
			t.Fatalf("mapping.settings.index must not hardcode number_of_replicas: %#v", idxObj)
		}
		if got, _ := idxObj["auto_expand_replicas"].(string); got != "0-1" {
			t.Fatalf("auto_expand_replicas = %q, want %q", got, "0-1")
		}
	} else if got, _ := settings["auto_expand_replicas"].(string); got != "0-1" {
		t.Fatalf("auto_expand_replicas = %q, want %q", got, "0-1")
	}

	var checkProps func(path string, props map[string]any)
	checkProps = func(path string, props map[string]any) {
		for field, raw := range props {
			def, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			cur := path + "." + field
			if typ, _ := def["type"].(string); typ == "date" {
				if nv, has := def["null_value"]; has {
					if s, ok := nv.(string); ok && (s == "null" || s == "") {
						t.Fatalf("date field %s has illegal null_value=%q", cur, s)
					}
					if nv == nil {
						t.Fatalf("date field %s has nil null_value", cur)
					}
				}
			}
			if sub, ok := def["properties"].(map[string]any); ok {
				checkProps(cur, sub)
			}
		}
	}

	mappings, ok := root["mappings"].(map[string]any)
	if !ok {
		t.Fatalf("mapping missing mappings object")
	}
	props, ok := mappings["properties"].(map[string]any)
	if !ok {
		t.Fatalf("mapping missing mappings.properties object")
	}
	checkProps("$", props)
}
