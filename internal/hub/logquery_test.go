package hub

import (
	"context"
	"houselab/monitoring/internal/config"
	"houselab/monitoring/internal/protocol"
	"reflect"
	"testing"
	"time"
)

func seedLogHost(t *testing.T, h *Hub, id string, query bool, containers ...protocol.Container) {
	t.Helper()
	now := time.Now().UTC()
	if err := h.store.IngestState(context.Background(), protocol.AgentState{Version: 1, HostID: id, ID: "s-" + id, At: now, LogFetch: true, LogQuery: query, Containers: containers}, now, 300); err != nil {
		t.Fatal(err)
	}
}

// fakeAgent answers the first request it claims for host with text and
// returns the claimed request.
func fakeAgent(h *Hub, host string, result protocol.LogResult) <-chan protocol.LogRequest {
	got := make(chan protocol.LogRequest, 1)
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if r := h.logs.next(host); r != nil {
				result.ID = r.ID
				h.logs.complete(host, result, h.config.LogBytes)
				got <- *r
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		close(got)
	}()
	return got
}

func preset(t *testing.T, id string) config.LogPreset {
	for _, p := range config.DefaultLogPresets() {
		if p.ID == id {
			return p
		}
	}
	t.Fatal("no preset", id)
	return config.LogPreset{}
}

func byHost(rs []hostLogResult) map[string]hostLogResult {
	m := map[string]hostLogResult{}
	for _, r := range rs {
		m[r.HostID] = r
	}
	return m
}

func TestQueryLogsTargetsOnlyHostsWithContainer(t *testing.T) {
	h := testHub(t, "local")
	traefik := protocol.Container{ID: "t1", Name: "traefik", State: "running"}
	seedLogHost(t, h, "a", true, traefik)
	seedLogHost(t, h, "b", true, protocol.Container{ID: "t2", Name: "traefik", State: "running"})
	seedLogHost(t, h, "c", true, protocol.Container{ID: "x", Name: "other", State: "running"})
	fakeAgent(h, "a", protocol.LogResult{Text: "x\n"})
	fakeAgent(h, "b", protocol.LogResult{Text: "y\n"})
	rs := h.queryLogs(context.Background(), logQuery{Preset: preset(t, "traefik-5xx")})
	m := byHost(rs)
	if len(rs) != 2 || m["a"].Status != "ok" || m["b"].Status != "ok" {
		t.Fatalf("%#v", rs)
	}
}

func TestQueryLogsSkipsAgentsWithoutLogQuery(t *testing.T) {
	h := testHub(t, "local")
	h.config.LogQueryTimeoutSeconds = 5
	seedLogHost(t, h, "a", false, protocol.Container{ID: "t1", Name: "traefik", State: "running"})
	start := time.Now()
	rs := h.queryLogs(context.Background(), logQuery{Preset: preset(t, "traefik-5xx")})
	if len(rs) != 1 || rs[0].Status != "unsupported" {
		t.Fatalf("%#v", rs)
	}
	if h.logs.next("a") != nil {
		t.Fatal("request queued for unsupported agent")
	}
	if time.Since(start) > time.Second {
		t.Fatal("waited for an agent that cannot answer")
	}
}

func TestQueryLogsReportsBusyHost(t *testing.T) {
	h := testHub(t, "local")
	seedLogHost(t, h, "a", true, protocol.Container{ID: "t1", Name: "traefik", State: "running"})
	seedLogHost(t, h, "b", true, protocol.Container{ID: "t2", Name: "traefik", State: "running"})
	pending, _, err := h.logs.create(protocol.LogRequest{HostID: "a", ContainerID: "t1"}, time.Minute, h.config)
	if err != nil {
		t.Fatal(err)
	}
	defer h.logs.remove(pending.ID)
	fakeAgent(h, "b", protocol.LogResult{Text: "y\n"})
	m := byHost(h.queryLogs(context.Background(), logQuery{Preset: preset(t, "traefik-5xx")}))
	if m["a"].Status != "busy" || m["b"].Status != "ok" {
		t.Fatalf("%#v", m)
	}
}

func TestQueryLogsNoResponse(t *testing.T) {
	h := testHub(t, "local")
	h.config.LogQueryTimeoutSeconds = 1
	seedLogHost(t, h, "a", true, protocol.Container{ID: "t1", Name: "traefik", State: "running"})
	start := time.Now()
	rs := h.queryLogs(context.Background(), logQuery{Preset: preset(t, "traefik-5xx")})
	if len(rs) != 1 || rs[0].Status != "no response" {
		t.Fatalf("%#v", rs)
	}
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatal("ignored timeout")
	}
	h.logs.mu.Lock()
	left := len(h.logs.items)
	h.logs.mu.Unlock()
	if left != 0 {
		t.Fatal("request left in queue")
	}
}

func TestQueryLogsSendsSinceAndConditions(t *testing.T) {
	h := testHub(t, "local")
	seedLogHost(t, h, "a", true, protocol.Container{ID: "t1", Name: "traefik", State: "running"})
	got := fakeAgent(h, "a", protocol.LogResult{})
	since := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	p := preset(t, "traefik-5xx")
	h.queryLogs(context.Background(), logQuery{Preset: p, Since: &since})
	r := <-got
	if r.ContainerID != "t1" || r.Since == nil || !r.Since.Equal(since) || !reflect.DeepEqual(r.Conditions, p.Conditions) {
		t.Fatalf("%#v", r)
	}
}

func TestQueryLogsRawUsesSingleHostAndContainer(t *testing.T) {
	h := testHub(t, "local")
	seedLogHost(t, h, "a", false, protocol.Container{ID: "c1", Name: "app", State: "running"})
	got := fakeAgent(h, "a", protocol.LogResult{Text: "hello\n"})
	rs := h.queryLogs(context.Background(), logQuery{Preset: config.LogPreset{ID: config.RawLogPreset}, HostID: "a", ContainerID: "c1"})
	r := <-got
	if len(rs) != 1 || rs[0].Status != "ok" || r.ContainerID != "c1" || r.Since != nil || len(r.Conditions) != 0 {
		t.Fatalf("%#v %#v", rs, r)
	}
}

func TestParseLogLinesGroupsByField(t *testing.T) {
	lines := parseLogLines("a", "2026-12-05T02:00:00Z {\"RouterName\":\"erp@docker\",\"DownstreamStatus\":502}\nplain text\n", "RouterName")
	if len(lines) != 2 {
		t.Fatalf("%#v", lines)
	}
	if !lines[0].At.Equal(time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC)) || lines[0].Key != "erp@docker" || lines[0].Host != "a" {
		t.Fatalf("%#v", lines[0])
	}
	if !lines[1].At.IsZero() || lines[1].Key != "(none)" {
		t.Fatalf("%#v", lines[1])
	}
	nested := parseLogLines("a", "2026-12-05T02:00:00Z {\"context\":{\"username\":\"alice\"}}\n", "context.username")
	if nested[0].Key != "alice" {
		t.Fatalf("%#v", nested)
	}
}

func TestSummarizeMarksTruncatedAsAtLeast(t *testing.T) {
	var lines []logLine
	for range 200 {
		lines = append(lines, logLine{Host: "a", Key: "erp", At: time.Unix(10, 0)})
	}
	rows := summarize([]hostLogResult{
		{HostID: "a", Status: "ok", Result: protocol.LogResult{Truncated: true}, Lines: lines},
		{HostID: "b", Status: "ok", Lines: []logLine{{Host: "b", Key: "zot", At: time.Unix(20, 0)}}},
	})
	if len(rows) != 2 || rows[0].Key != "erp" || rows[0].Count != 200 || !rows[0].AtLeast || rows[1].AtLeast || !rows[1].Last.Equal(time.Unix(20, 0)) {
		t.Fatalf("%#v", rows)
	}
}
