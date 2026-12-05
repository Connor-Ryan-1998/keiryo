package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"houselab/monitoring/internal/config"
	"houselab/monitoring/internal/protocol"
	"houselab/monitoring/internal/store"
	"sort"
	"strings"
	"time"
)

// logLookbacks are the only lookback windows the Logs tab offers.
var logLookbacks = map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "2d": 48 * time.Hour, "7d": 168 * time.Hour}

// logLookbackOrder is the display order of logLookbacks.
var logLookbackOrder = []string{"1h", "6h", "24h", "2d", "7d"}

// logQuery is one Logs tab fetch. HostID "" targets every host running the
// preset's container; ContainerID is only used by the raw preset.
type logQuery struct {
	Preset      config.LogPreset
	HostID      string
	ContainerID string
	Since       *time.Time
}

// hostLogResult is one host's answer. Status is "ok", "no response", "busy",
// "unsupported" or "error" (with Result.Error set).
type hostLogResult struct {
	HostID, Name, Status string
	Result               protocol.LogResult
	Lines                []logLine
}

type logLine struct {
	Host      string
	At        time.Time
	Key, Text string
}

type summaryRow struct {
	Key, Host string
	Count     int
	AtLeast   bool
	Last      time.Time
}

func (h *Hub) logPresets() []config.LogPreset {
	if h.config.LogPresets == nil {
		return config.DefaultLogPresets()
	}
	return h.config.LogPresets
}

func (h *Hub) allHosts(ctx context.Context) ([]store.Host, error) {
	var out []store.Host
	for offset := 0; ; offset += 100 {
		page, err := h.store.HostsPage(ctx, offset, 100)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(page) < 100 {
			return out, nil
		}
	}
}

func containerID(host store.Host, name string) string {
	for _, c := range host.Sample.Containers {
		if c.Name == name {
			return c.ID
		}
	}
	return ""
}

func hostHasContainer(host store.Host, id string) bool {
	for _, c := range host.Sample.Containers {
		if c.ID == id {
			return true
		}
	}
	return false
}

type pendingQuery struct {
	index int
	id    string
	done  <-chan protocol.LogResult
}

// queryLogs sends one request per target host and waits for all of them up to
// a shared deadline. Hosts that cannot answer are reported, not queued.
func (h *Hub) queryLogs(ctx context.Context, q logQuery) []hostLogResult {
	raw := q.Preset.ID == config.RawLogPreset
	filtered := !raw && len(q.Preset.Conditions) > 0
	timeout := time.Duration(h.config.LogTimeoutSeconds) * time.Second
	if q.Since != nil || filtered {
		timeout = time.Duration(h.config.LogQueryTimeoutSeconds) * time.Second
	}
	var hosts []store.Host
	if q.HostID != "" {
		host, err := h.store.Host(ctx, q.HostID)
		if err != nil {
			return []hostLogResult{{HostID: q.HostID, Status: "error", Result: protocol.LogResult{Error: "unknown host"}}}
		}
		hosts = []store.Host{host}
	} else {
		all, err := h.allHosts(ctx)
		if err != nil {
			return []hostLogResult{{Status: "error", Result: protocol.LogResult{Error: "hosts unavailable"}}}
		}
		for _, host := range all {
			if containerID(h.currentReadings(host), q.Preset.Container) != "" {
				hosts = append(hosts, host)
			}
		}
	}
	results := make([]hostLogResult, len(hosts))
	var pending []pendingQuery
	for i, host := range hosts {
		current := h.currentReadings(host)
		results[i] = hostLogResult{HostID: host.ID, Name: host.Name}
		container := q.ContainerID
		if !raw {
			container = containerID(current, q.Preset.Container)
		}
		switch {
		case container == "" || (raw && !hostHasContainer(current, container)):
			results[i].Status, results[i].Result.Error = "error", "container not found on this host"
			continue
		case (filtered || q.Since != nil) && !h.canQueryLogs(host):
			results[i].Status = "unsupported"
			continue
		case !h.canFetchLogs(host):
			results[i].Status = "no response"
			continue
		}
		req := protocol.LogRequest{HostID: host.ID, ContainerID: container, Since: q.Since}
		if !raw {
			req.Conditions = q.Preset.Conditions
		}
		r, done, err := h.logs.create(req, timeout, h.config)
		if err != nil {
			results[i].Status = "busy"
			if errors.Is(err, errQueueFull) {
				results[i].Status, results[i].Result.Error = "error", "hub log queue full"
			}
			continue
		}
		pending = append(pending, pendingQuery{index: i, id: r.ID, done: done})
	}
	deadline, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for _, p := range pending {
		select {
		case result := <-p.done:
			results[p.index].Status, results[p.index].Result = "ok", result
			if result.Error != "" {
				results[p.index].Status = "error"
			}
			results[p.index].Lines = parseLogLines(results[p.index].HostID, result.Text, q.Preset.GroupBy)
		case <-deadline.Done():
			results[p.index].Status = "no response"
		}
		h.logs.remove(p.id)
	}
	return results
}

// parseLogLines splits agent text into lines with their Docker timestamp and
// the groupBy field of the JSON payload ("(none)" when absent).
func parseLogLines(host, text, groupBy string) []logLine {
	var out []logLine
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			continue
		}
		l := logLine{Host: host, Text: line}
		payload := line
		if stamp, rest, ok := strings.Cut(line, " "); ok {
			if at, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				l.At, payload = at, rest
			}
		}
		if groupBy != "" {
			l.Key = "(none)"
			var v any
			if json.Unmarshal([]byte(payload), &v) == nil {
				for _, segment := range strings.Split(groupBy, ".") {
					m, ok := v.(map[string]any)
					if !ok {
						v = nil
						break
					}
					v = m[segment]
				}
				if v != nil {
					l.Key = fmt.Sprint(v)
				}
			}
		}
		out = append(out, l)
	}
	return out
}

// summarize counts returned lines per (key, host). Counts from a truncated
// host are lower bounds.
func summarize(rs []hostLogResult) []summaryRow {
	index := map[[2]string]int{}
	var rows []summaryRow
	for _, r := range rs {
		for _, l := range r.Lines {
			k := [2]string{l.Key, r.HostID}
			i, ok := index[k]
			if !ok {
				i = len(rows)
				index[k] = i
				rows = append(rows, summaryRow{Key: l.Key, Host: r.HostID, AtLeast: r.Result.Truncated})
			}
			rows[i].Count++
			if l.At.After(rows[i].Last) {
				rows[i].Last = l.At
			}
		}
	}
	sort.SliceStable(rows, func(a, b int) bool {
		if rows[a].Count != rows[b].Count {
			return rows[a].Count > rows[b].Count
		}
		return rows[a].Key < rows[b].Key
	})
	return rows
}
