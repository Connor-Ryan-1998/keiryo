package config

import (
	"errors"
	"fmt"
	"math"
	"regexp"
)

// LogCondition matches one field of a JSON log line. Value is a string or a
// float64 (JSON number); gt/ge/lt/le compare numbers only.
type LogCondition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}

// LogPreset is a named log query shown on the Logs tab. Conditions are ANDed
// and evaluated by the agent; GroupBy is the JSON field the hub summarises by.
type LogPreset struct {
	ID         string         `json:"id"`
	Title      string         `json:"title"`
	Container  string         `json:"container"`
	Conditions []LogCondition `json:"conditions,omitempty"`
	GroupBy    string         `json:"group_by,omitempty"`
}

// RawLogPreset is reserved for unfiltered container logs chosen per host.
const RawLogPreset = "raw"

const (
	maxLogConditions  = 8
	maxLogValueBytes  = 256
	maxLogPresets     = 32
	maxLogPresetTitle = 64
	slowRequestNanos  = 2000000000
)

var logField = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}(\.[A-Za-z0-9_]{1,64}){0,3}$`)

func ValidLogField(f string) bool { return logField.MatchString(f) }

func DefaultLogPresets() []LogPreset {
	return []LogPreset{
		{ID: "traefik-5xx", Title: "Traefik · 5xx errors", Container: "traefik", Conditions: []LogCondition{{Field: "DownstreamStatus", Op: "ge", Value: float64(500)}}, GroupBy: "RouterName"},
		{ID: "traefik-slow", Title: "Traefik · slow requests (> 2s)", Container: "traefik", Conditions: []LogCondition{{Field: "Duration", Op: "gt", Value: float64(slowRequestNanos)}}, GroupBy: "RouterName"},
		{ID: "authentik-failed-logins", Title: "Authentik · failed logins", Container: "authentik_server", Conditions: []LogCondition{{Field: "action", Op: "eq", Value: "login_failed"}}, GroupBy: "context.username"},
	}
}

func ValidateLogConditions(cs []LogCondition) error {
	if len(cs) > maxLogConditions {
		return fmt.Errorf("at most %d log conditions are allowed", maxLogConditions)
	}
	for _, c := range cs {
		if !ValidLogField(c.Field) {
			return errors.New("invalid log condition field")
		}
		numeric := false
		switch v := c.Value.(type) {
		case string:
			if len(v) > maxLogValueBytes {
				return errors.New("log condition value too long")
			}
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return errors.New("log condition value must be finite")
			}
			numeric = true
		default:
			return errors.New("log condition value must be a string or number")
		}
		switch c.Op {
		case "eq", "ne":
		case "gt", "ge", "lt", "le":
			if !numeric {
				return errors.New("ordered log conditions require a number")
			}
		default:
			return errors.New("invalid log condition op")
		}
	}
	return nil
}

func (c *Hub) validateLogPresets() error {
	if c.LogQueryTimeoutSeconds < 1 || c.LogQueryTimeoutSeconds > 60 {
		return errors.New("log_query_timeout_seconds must be between 1 and 60")
	}
	if c.LogPresets == nil {
		c.LogPresets = DefaultLogPresets()
	}
	if len(c.LogPresets) > maxLogPresets {
		return fmt.Errorf("at most %d log_presets are allowed", maxLogPresets)
	}
	seen := map[string]bool{}
	for _, p := range c.LogPresets {
		if !ValidID(p.ID) || p.ID == RawLogPreset || seen[p.ID] {
			return errors.New("log preset IDs must be valid, unique and not \"raw\"")
		}
		seen[p.ID] = true
		if p.Title == "" || len(p.Title) > maxLogPresetTitle || !ValidID(p.Container) {
			return fmt.Errorf("log preset %s requires a bounded title and valid container name", p.ID)
		}
		if p.GroupBy != "" && !ValidLogField(p.GroupBy) {
			return fmt.Errorf("log preset %s has an invalid group_by", p.ID)
		}
		if err := ValidateLogConditions(p.Conditions); err != nil {
			return fmt.Errorf("log preset %s: %w", p.ID, err)
		}
	}
	return nil
}
