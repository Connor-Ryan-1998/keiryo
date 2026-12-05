package hub

import (
	"context"
	"houselab/monitoring/internal/config"
	"houselab/monitoring/internal/protocol"
	"io"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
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

func proxyRequest(h *Hub, method, target string, form url.Values) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	r := httptest.NewRequest(method, target, body)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Set("X-authentik-username", "test")
	if method == "POST" {
		r.Header.Set("Origin", "https://monitor.example.com")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	h.UIHandler().ServeHTTP(w, r)
	return w
}

func TestFleetLogsViewDoesNotQuery(t *testing.T) {
	h := testHub(t, "proxy")
	seedLogHost(t, h, "node", true, protocol.Container{ID: "t1", Name: "traefik", State: "running"})
	w := proxyRequest(h, "GET", "/?view=logs", nil)
	body := w.Body.String()
	if w.Code != 200 {
		t.Fatal(w.Code, body)
	}
	if !regexp.MustCompile(`<a href="[^"]*view=logs[^"]*" aria-current="page">Logs</a>`).MatchString(body) {
		t.Fatal("Logs tab not current", body)
	}
	for _, want := range []string{`value="1h"`, `value="6h"`, `value="24h"`, `value="2d"`, `value="7d"`, "Traefik · 5xx errors", "Traefik · slow requests (&gt; 2s)", "Authentik · failed logins", "Container · raw", `hx-post="/logs/query"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s", want)
		}
	}
	if strings.Contains(body, `hx-trigger="load"`) || h.logs.next("node") != nil {
		t.Fatal("opening the tab queried agents")
	}
}

func TestFleetLogsViewPrefillAutoFetches(t *testing.T) {
	h := testHub(t, "proxy")
	seedLogHost(t, h, "node", false, protocol.Container{ID: "abc", Name: "app", State: "running"})
	w := proxyRequest(h, "GET", "/?view=logs&scope=node&preset=raw&container=abc&lookback=6h&run=1", nil)
	body := w.Body.String()
	if w.Code != 200 {
		t.Fatal(w.Code, body)
	}
	for _, want := range []string{`<option value="node" selected>`, `<option value="raw" selected>`, `<option value="abc" selected>`, `<option value="6h" selected>`, `hx-trigger="load`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}
	if h.logs.next("node") != nil {
		t.Fatal("GET queued a request; fetch must go through the CSRF-protected POST")
	}
}

func TestLogsQueryValidation(t *testing.T) {
	h := testHub(t, "proxy")
	seedLogHost(t, h, "node", true, protocol.Container{ID: "abc", Name: "app", State: "running"})
	for name, form := range map[string]url.Values{
		"raw all hosts":     {"scope": {"all"}, "preset": {"raw"}, "container": {"abc"}, "lookback": {"1h"}},
		"raw unknown cont.": {"scope": {"node"}, "preset": {"raw"}, "container": {"zzz"}, "lookback": {"1h"}},
		"unknown preset":    {"scope": {"all"}, "preset": {"nope"}, "lookback": {"1h"}},
		"bad lookback":      {"scope": {"all"}, "preset": {"traefik-5xx"}, "lookback": {"3d"}},
		"unknown host":      {"scope": {"ghost"}, "preset": {"traefik-5xx"}, "lookback": {"1h"}},
	} {
		if w := proxyRequest(h, "POST", "/logs/query", form); w.Code != 400 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	for _, q := range []string{"view=logs&lookback=3d", "view=logs&preset=nope", "view=logs&scope=ghost"} {
		if w := proxyRequest(h, "GET", "/?"+q, nil); w.Code != 400 {
			t.Errorf("GET %s: %d", q, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "/logs/query", strings.NewReader("scope=all&preset=traefik-5xx&lookback=1h"))
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Set("X-authentik-username", "test")
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	h.UIHandler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin log query accepted", w.Code)
	}
}

func TestLogsQueryEscapesLinesAndKeys(t *testing.T) {
	h := testHub(t, "proxy")
	seedLogHost(t, h, "node", true, protocol.Container{ID: "t1", Name: "traefik", State: "running"})
	fakeAgent(h, "node", protocol.LogResult{Text: "2026-12-05T02:00:00Z {\"RouterName\":\"<script>x</script>\",\"DownstreamStatus\":500}\n"})
	w := proxyRequest(h, "POST", "/logs/query", url.Values{"scope": {"all"}, "preset": {"traefik-5xx"}, "lookback": {"1h"}})
	body := w.Body.String()
	if w.Code != 200 || strings.Contains(body, "<script>x") || !strings.Contains(body, "&lt;script&gt;x&lt;/script&gt;") {
		t.Fatal(w.Code, body)
	}
}

func TestLogsQueryShowsAtLeastAndStatuses(t *testing.T) {
	h := testHub(t, "proxy")
	seedLogHost(t, h, "a", true, protocol.Container{ID: "t1", Name: "traefik", State: "running"})
	seedLogHost(t, h, "b", false, protocol.Container{ID: "t2", Name: "traefik", State: "running"})
	oldest := time.Now().Add(-10 * time.Minute).UTC()
	scanned := time.Now().Add(-5 * time.Minute).UTC()
	fakeAgent(h, "a", protocol.LogResult{Text: "2026-12-05T02:00:00Z {\"RouterName\":\"erp\",\"DownstreamStatus\":500}\n", Truncated: true, Oldest: &oldest, Incomplete: true, ScannedUntil: &scanned})
	w := proxyRequest(h, "POST", "/logs/query", url.Values{"scope": {"all"}, "preset": {"traefik-5xx"}, "lookback": {"1h"}})
	body := w.Body.String()
	for _, want := range []string{"≥1", "agent does not support filtered queries", "truncated", "oldest available:", "incomplete, scanned up to"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in %s", want, body)
		}
	}
}

func TestHostPageLinksToLogsTab(t *testing.T) {
	h := testHub(t, "proxy")
	seedLogHost(t, h, "node", false, protocol.Container{ID: "abc", Name: "app", State: "running"})
	w := proxyRequest(h, "GET", "/hosts/node", nil)
	body := w.Body.String()
	if !strings.Contains(body, `href="/?view=logs&amp;scope=node&amp;preset=raw&amp;container=abc&amp;lookback=7d&amp;run=1"`) || strings.Contains(body, "Fetch recent logs") {
		t.Fatal(w.Code, body)
	}
}

func TestLogsQueryRawFallsBackToTailOnOldAgent(t *testing.T) {
	h := testHub(t, "proxy")
	seedLogHost(t, h, "node", false, protocol.Container{ID: "abc", Name: "app", State: "running"})
	got := fakeAgent(h, "node", protocol.LogResult{Text: "old agent line\n"})
	w := proxyRequest(h, "POST", "/logs/query", url.Values{"scope": {"node"}, "preset": {"raw"}, "container": {"abc"}, "lookback": {"7d"}})
	body := w.Body.String()
	r := <-got
	if w.Code != 200 || !strings.Contains(body, "old agent line") || !strings.Contains(body, "lookback not supported by this agent") {
		t.Fatal(w.Code, body)
	}
	if r.Since != nil || len(r.Conditions) != 0 || r.ContainerID != "abc" {
		t.Fatalf("old agent got a query it cannot parse: %#v", r)
	}
}
