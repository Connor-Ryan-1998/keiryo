package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultLogPresets(t *testing.T) {
	want := []LogPreset{
		{ID: "traefik-5xx", Title: "Traefik · 5xx errors", Container: "traefik", Conditions: []LogCondition{{Field: "DownstreamStatus", Op: "ge", Value: float64(500)}}, GroupBy: "RouterName"},
		{ID: "traefik-slow", Title: "Traefik · slow requests (> 2s)", Container: "traefik", Conditions: []LogCondition{{Field: "Duration", Op: "gt", Value: float64(2000000000)}}, GroupBy: "RouterName"},
		{ID: "authentik-failed-logins", Title: "Authentik · failed logins", Container: "authentik_server", Conditions: []LogCondition{{Field: "action", Op: "eq", Value: "login_failed"}}, GroupBy: "context.username"},
	}
	got := DefaultLogPresets()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default presets\n got %#v\nwant %#v", got, want)
	}
	for _, p := range got {
		if err := ValidateLogConditions(p.Conditions); err != nil {
			t.Fatalf("%s: %v", p.ID, err)
		}
	}
}

func TestValidateLogConditions(t *testing.T) {
	nine := make([]LogCondition, 9)
	for i := range nine {
		nine[i] = LogCondition{Field: "a", Op: "eq", Value: "x"}
	}
	bad := map[string][]LogCondition{
		"too many":     nine,
		"deep path":    {{Field: "a.b.c.d.e", Op: "eq", Value: "x"}},
		"bad char":     {{Field: "a-b", Op: "eq", Value: "x"}},
		"empty field":  {{Field: "", Op: "eq", Value: "x"}},
		"unknown op":   {{Field: "a", Op: "contains", Value: "x"}},
		"long value":   {{Field: "a", Op: "eq", Value: strings.Repeat("x", 257)}},
		"gt string":    {{Field: "a", Op: "gt", Value: "5"}},
		"nil value":    {{Field: "a", Op: "eq", Value: nil}},
		"bool value":   {{Field: "a", Op: "eq", Value: true}},
		"long segment": {{Field: strings.Repeat("a", 65), Op: "eq", Value: "x"}},
		"trailing dot": {{Field: "a.", Op: "eq", Value: "x"}},
	}
	for name, cs := range bad {
		if ValidateLogConditions(cs) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	good := []LogCondition{{Field: "a.b.c.d", Op: "le", Value: float64(1)}, {Field: "x", Op: "ne", Value: strings.Repeat("x", 256)}}
	if err := ValidateLogConditions(good); err != nil {
		t.Fatal(err)
	}
}

func loadHubJSON(t *testing.T, body string) (Hub, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return LoadHub(path)
}

func TestLoadHubLogPresets(t *testing.T) {
	c, err := loadHubJSON(t, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.LogPresets, DefaultLogPresets()) || c.LogQueryTimeoutSeconds != 45 {
		t.Fatalf("defaults not applied: %#v %d", c.LogPresets, c.LogQueryTimeoutSeconds)
	}
	c, err = loadHubJSON(t, `{"log_presets":[{"id":"x","title":"X","container":"app","conditions":[{"field":"level","op":"eq","value":"error"}],"group_by":"msg"}]}`)
	if err != nil || len(c.LogPresets) != 1 || c.LogPresets[0].Conditions[0].Value != "error" {
		t.Fatalf("custom preset: %v %#v", err, c.LogPresets)
	}
	many := make([]string, 33)
	for i := range many {
		many[i] = fmt.Sprintf(`{"id":"p%d","title":"P","container":"app"}`, i)
	}
	bad := map[string]string{
		"duplicate id":  `{"log_presets":[{"id":"a","title":"A","container":"app"},{"id":"a","title":"B","container":"app"}]}`,
		"reserved raw":  `{"log_presets":[{"id":"raw","title":"A","container":"app"}]}`,
		"bad id":        `{"log_presets":[{"id":"-a","title":"A","container":"app"}]}`,
		"bad container": `{"log_presets":[{"id":"a","title":"A","container":"/app"}]}`,
		"empty title":   `{"log_presets":[{"id":"a","title":"","container":"app"}]}`,
		"long title":    `{"log_presets":[{"id":"a","title":"` + strings.Repeat("t", 65) + `","container":"app"}]}`,
		"too many":      `{"log_presets":[` + strings.Join(many, ",") + `]}`,
		"bad group_by":  `{"log_presets":[{"id":"a","title":"A","container":"app","group_by":"a-b"}]}`,
		"bad condition": `{"log_presets":[{"id":"a","title":"A","container":"app","conditions":[{"field":"a","op":"gt","value":"x"}]}]}`,
		"timeout zero":  `{"log_query_timeout_seconds":0}`,
		"timeout 61":    `{"log_query_timeout_seconds":61}`,
	}
	for name, body := range bad {
		if _, err := loadHubJSON(t, body); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
