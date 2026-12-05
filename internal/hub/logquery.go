package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"houselab/monitoring/internal/config"
	"houselab/monitoring/internal/protocol"
	"houselab/monitoring/internal/store"
	"net/http"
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
// "unsupported" (no log_query), "unavailable" (stale or not a keiryō agent)
// or "error" (with Result.Error set).
type hostLogResult struct {
	HostID, Name, Status, Note string
	Result                     protocol.LogResult
	Lines                      []logLine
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
		case !h.canFetchLogs(host):
			results[i].Status = "unavailable"
			continue
		case filtered && !h.canQueryLogs(host):
			results[i].Status = "unsupported"
			continue
		}
		since := q.Since
		if since != nil && !h.canQueryLogs(host) {
			// Agents without log_query only understand tail requests.
			since = nil
			results[i].Note = fmt.Sprintf("lookback not supported by this agent; showing last %d lines", h.config.LogLines)
		}
		req := protocol.LogRequest{HostID: host.ID, ContainerID: container, Since: since}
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

type logPresetOption struct {
	ID, Title string
}

type logHostOption struct {
	ID, Name   string
	Containers []protocol.Container
}

// logForm is a validated Logs tab selection.
type logForm struct {
	Scope, Preset, Container, Lookback string
	query                              logQuery
}

// parseLogForm validates Logs tab parameters. Empty values fall back to
// defaults (all hosts, first preset, 1h).
func (h *Hub) parseLogForm(ctx context.Context, get func(string) string) (logForm, error) {
	f := logForm{Scope: get("scope"), Preset: get("preset"), Container: get("container"), Lookback: get("lookback")}
	presets := h.logPresets()
	if f.Scope == "" {
		f.Scope = "all"
	}
	if f.Preset == "" {
		f.Preset = config.RawLogPreset
		if len(presets) > 0 {
			f.Preset = presets[0].ID
		}
	}
	if f.Lookback == "" {
		f.Lookback = "1h"
	}
	window, ok := logLookbacks[f.Lookback]
	if !ok {
		return f, errors.New("unsupported lookback")
	}
	since := time.Now().Add(-window).UTC()
	f.query.Since = &since
	if f.Scope != "all" {
		if !config.ValidID(f.Scope) {
			return f, errors.New("unknown host")
		}
		host, err := h.store.Host(ctx, f.Scope)
		if err != nil {
			return f, errors.New("unknown host")
		}
		f.query.HostID = host.ID
		if f.Preset == config.RawLogPreset && f.Container != "" && !hostHasContainer(host, f.Container) {
			return f, errors.New("unknown container")
		}
	}
	if f.Preset == config.RawLogPreset {
		f.query.Preset = config.LogPreset{ID: config.RawLogPreset}
		f.query.ContainerID = f.Container
		return f, nil
	}
	for _, p := range presets {
		if p.ID == f.Preset {
			f.query.Preset = p
			return f, nil
		}
	}
	return f, errors.New("unknown preset")
}

// logsView renders the Logs tab. It never contacts agents: with run=1 the
// form submits itself through the CSRF-protected POST once the page loads.
func (h *Hub) logsView(w http.ResponseWriter, r *http.Request, base map[string]any) {
	q := r.URL.Query()
	f, err := h.parseLogForm(r.Context(), q.Get)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	hosts, err := h.allHosts(r.Context())
	if err != nil {
		http.Error(w, "database unavailable", 503)
		return
	}
	options := []logHostOption{}
	for _, host := range hosts {
		options = append(options, logHostOption{ID: host.ID, Name: host.Name, Containers: h.currentReadings(host).Sample.Containers})
	}
	presets := []logPresetOption{}
	for _, p := range h.logPresets() {
		presets = append(presets, logPresetOption{p.ID, p.Title})
	}
	presets = append(presets, logPresetOption{config.RawLogPreset, "Container · raw"})
	base["LogForm"] = f
	base["LogHosts"] = options
	base["LogPresets"] = presets
	base["Lookbacks"] = logLookbackOrder
	base["Run"] = q.Get("run") == "1"
	h.render(w, "logsview", base)
}

type hostLogView struct {
	Name, Status, Note, Error string
	Truncated, Incomplete     bool
	ShortHistory              bool
	Oldest, ScannedUntil      time.Time
}

// logsQuery runs a Logs tab fetch and renders the results fragment.
func (h *Hub) logsQuery(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil {
		http.Error(w, "invalid form", 400)
		return
	}
	f, err := h.parseLogForm(r.Context(), r.PostForm.Get)
	if err == nil && f.Preset == config.RawLogPreset && (f.query.HostID == "" || f.Container == "") {
		err = errors.New("container logs need one host and a container")
	}
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	results := h.queryLogs(r.Context(), f.query)
	names := map[string]string{}
	views := []hostLogView{}
	var lines []logLine
	for _, res := range results {
		name := res.Name
		if name == "" {
			name = res.HostID
		}
		names[res.HostID] = name
		v := hostLogView{Name: name, Status: res.Status, Note: res.Note, Error: res.Result.Error, Truncated: res.Result.Truncated, Incomplete: res.Result.Incomplete}
		if res.Result.Oldest != nil {
			v.Oldest = *res.Result.Oldest
			v.ShortHistory = f.query.Since != nil && res.Result.Oldest.After(*f.query.Since)
		}
		if res.Result.ScannedUntil != nil {
			v.ScannedUntil = *res.Result.ScannedUntil
		}
		views = append(views, v)
		lines = append(lines, res.Lines...)
	}
	sort.SliceStable(lines, func(a, b int) bool { return lines[a].At.After(lines[b].At) })
	rows := []summaryRow{}
	if f.query.Preset.GroupBy != "" {
		rows = summarize(results)
	}
	for i := range rows {
		rows[i].Host = names[rows[i].Host]
	}
	text := strings.Builder{}
	for _, l := range lines {
		text.WriteString(names[l.Host] + "  " + l.Text + "\n")
	}
	h.render(w, "logquery", map[string]any{"Hosts": views, "Summary": rows, "GroupBy": f.query.Preset.GroupBy, "Text": text.String(), "Lines": len(lines), "Targets": len(results)})
}
