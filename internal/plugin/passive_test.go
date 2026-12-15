package plugin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"
)

func TestPassiveSignals(t *testing.T) {
	setupTest(t)
	records.PassiveSettings.Enabled = true
	if !bytes.Contains(HandleMethod("plugin.register", nil), []byte(`"usage_plugin":true`)) {
		t.Fatal("usage capability not registered")
	}
	const model = "gpt-6.3-astra"
	start := time.Now().UTC()
	r := map[string]any{
		"Provider": "codex", "AuthID": "a", "Model": model, "Generate": true,
		"APIKey": "private-client", "ResponseHeaders": http.Header{"x-codex-turn-state": {"private-header"}},
	}
	send := func(minute int) passiveSample {
		t.Helper()
		r["RequestedAt"] = start.Add(time.Duration(minute) * time.Minute)
		data, _ := json.Marshal(r)
		if result := HandleMethod("usage.handle", data); !bytes.Contains(result, []byte(`"ok":true`)) {
			t.Fatal(string(result))
		}
		return records.Passive["a"][model]
	}
	if send(0).Missing != 1 || send(0).Missing != 1 {
		t.Fatal("a replay counted as another missing pair")
	}
	r["Failed"] = true
	r["Failure"] = map[string]any{"StatusCode": 502, "Body": "server_is_overloaded"}
	if s := send(1); s.Missing != 1 || s.Overload.IsZero() {
		t.Fatal(s)
	}
	r["Failed"] = false
	r["AuthID"] = "b"
	send(2)
	r["AuthID"] = "a"
	r["Model"] = "gpt-6.2-sol"
	send(3)
	r["Model"] = model
	if send(4).Missing != 2 {
		t.Fatal("wrong credential or model attribution")
	}
	raw, err := os.ReadFile(statePath)
	if err != nil || bytes.Contains(raw, []byte("private-")) {
		t.Fatalf("unsafe or missing snapshot: %v", err)
	}
	records, loaded = emptyState(), false
	loadState()
	if s := records.Passive["a"][model]; s.Missing != 2 || !s.Overloaded {
		t.Fatal(s)
	}
	complete := http.Header{"X-Codex-Safety-Buffering-Enabled": {"true"}, "x-codex-safety-buffering-faster-model": {"gpt-6-luna"}}
	send(6)
	send(8)
	r["ResponseHeaders"] = complete
	if s := send(5); s.Missing != 2 || !s.CheckedAt.Equal(start.Add(8*time.Minute)) {
		t.Fatal("a late success should preserve only the two newer misses")
	}
	if send(7).Missing != 1 || send(5).Missing != 1 {
		t.Fatal("a late success did not interrupt the streak")
	}
	r["Failed"] = true
	if s := send(40); !s.Overloaded || !s.Overload.Equal(start.Add(40*time.Minute)) {
		t.Fatal("an unrelated 502 erased the overload marker")
	}
	r["Failed"] = false
	r["ResponseHeaders"] = http.Header{"X-Codex-Plan-Type": {"pro"}}
	if send(9).Missing != 2 || send(41).Missing != 1 {
		t.Fatal("old streak did not expire")
	}
	r["ResponseHeaders"] = complete
	if send(39).Missing != 1 {
		t.Fatal("late response cleared a newer alert")
	}
	if s := send(42); s.Missing != 0 || s.Overloaded || s.LastMissing.IsZero() {
		t.Fatal(s)
	}
	if clearRecordsResponse("all").StatusCode != 200 || len(records.Passive) != 0 {
		t.Fatal("passive state not cleared")
	}
}

func TestPassiveIgnoresInconclusiveUsage(t *testing.T) {
	setupTest(t)
	records.PassiveSettings.Enabled = true
	for name, override := range map[string]map[string]any{
		"luna":             {"Model": "gpt-6-luna"},
		"another provider": {"Provider": "openai"},
		"non generation":   {"Generate": false},
		"ordinary 502":     {"Failed": true, "Failure": map[string]int{"StatusCode": 502}},
		"no headers":       {"ResponseHeaders": nil},
		"generic headers":  {"ResponseHeaders": http.Header{"Date": {"today"}}},
		"partial":          {"ResponseHeaders": http.Header{"X-Codex-Plan-Type": {"pro"}, "X-Codex-Safety-Buffering-Enabled": {"true"}}},
		"not missing":      {"ResponseHeaders": http.Header{"X-Codex-Plan-Type": {"pro"}, "X-Codex-Safety-Buffering-Enabled": {"false"}, "X-Codex-Safety-Buffering-Faster-Model": {""}}},
	} {
		t.Run(name, func(t *testing.T) {
			r := map[string]any{"Provider": "codex", "AuthID": "a", "Model": "gpt-6.2-astra", "Generate": true, "RequestedAt": time.Now(), "ResponseHeaders": http.Header{"X-Codex-Plan-Type": {"pro"}}}
			for k, v := range override {
				r[k] = v
			}
			data, _ := json.Marshal(r)
			if err := observeUsage(data); err != nil || len(records.Passive) != 0 {
				t.Fatalf("unexpected observation: %v, %v", records.Passive, err)
			}
		})
	}
}

func TestPassiveSettings(t *testing.T) {
	setupTest(t)
	const model = "gpt-6.1-sol"
	observe := func(model string, full bool) {
		t.Helper()
		headers := http.Header{"X-Codex-Plan-Type": {"pro"}}
		if full {
			headers.Set("X-Codex-Safety-Buffering-Enabled", "true")
			headers.Set("X-Codex-Safety-Buffering-Faster-Model", "gpt-6-luna")
		}
		data, _ := json.Marshal(map[string]any{"Provider": "codex", "AuthID": "a", "Model": model, "Generate": true, "RequestedAt": time.Now(), "ResponseHeaders": headers})
		if err := observeUsage(data); err != nil {
			t.Fatal(err)
		}
	}
	save := func(body string, want int) {
		t.Helper()
		res := handleManagement(managementRequest{Method: http.MethodPut, Path: managementBase + "/passive/settings", Body: []byte(body)})
		if res.StatusCode != want {
			t.Fatalf("save settings: %s", res.Body)
		}
	}
	observe("gpt-6.3-astra", true)
	if records.PassiveSettings.Enabled || len(records.Passive) != 0 {
		t.Fatal("monitoring must be opt-in")
	}
	save(`{"enabled":true,"models":[]}`, 400)
	save(`{"enabled":true,"models":["gpt-6.1-sol"]}`, 200)
	clearRecordsResponse("all")
	records, loaded = emptyState(), false
	loadState()
	observe("gpt-6.3-astra", true)
	observe(model, false)
	if len(records.Passive) != 0 {
		t.Fatal("unexpected signal for an unselected or unverified model")
	}
	observe(model, true)
	observe(model, false)
	if records.Passive["a"][model].Missing != 1 {
		t.Fatal("selection did not survive clear and restart")
	}
	save(`{"enabled":false,"models":["gpt-6.1-sol"]}`, 200)
	observe(model, true)
	if records.Passive["a"][model].Missing != 1 {
		t.Fatal("disabled monitor updated history")
	}
	statePath = t.TempDir() + "/missing/state.json"
	save(`{"enabled":true,"models":["gpt-6.3-astra"]}`, 500)
	if records.PassiveSettings.Enabled {
		t.Fatal("failed save enabled monitoring")
	}
}

func TestPassiveDiscovery(t *testing.T) {
	setupTest(t)
	const model = "new-codex"
	if !records.PassiveSettings.AutoDiscover {
		t.Fatal("discovery should default on")
	}
	records.PassiveSettings.Enabled = true
	headers := http.Header{"X-Codex-Plan-Type": {"pro"}}
	observe := func(id string, failed bool) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{
			"Provider": "codex", "AuthID": id, "Model": model, "Generate": true, "RequestedAt": time.Now(),
			"Failed": failed, "Failure": map[string]any{"StatusCode": 502, "Body": "server_is_overloaded"}, "ResponseHeaders": headers,
		})
		if err := observeUsage(data); err != nil {
			t.Fatal(err)
		}
	}
	observe("a", false)
	headers.Set("X-Codex-Safety-Buffering-Enabled", "true")
	observe("a", false)
	headers.Set("X-Codex-Safety-Buffering-Faster-Model", "another-model")
	observe("a", true)
	if len(records.PassiveSettings.Discovered) != 0 {
		t.Fatal("invalid sample added a model")
	}
	observe("a", false)
	observe("a", false)
	records, loaded = emptyState(), false
	loadState()
	if !slices.Equal(records.PassiveSettings.Discovered, []string{model}) {
		t.Fatal("expected one saved discovery")
	}
	headers = http.Header{"X-Codex-Plan-Type": {"pro"}}
	observe("b", false)
	observe("a", false)
	if records.Passive["a"][model].Missing != 1 || len(records.Passive["b"]) != 0 {
		t.Fatal("discovery must not share a baseline between credentials")
	}

	// The client can have an older list when the operator switches modes.
	for _, body := range []string{
		`{"enabled":true,"auto_discover":false,"models":["gpt-6.3-astra"]}`,
		`{"enabled":true,"auto_discover":true,"models":[],"excluded":["new-codex"]}`,
	} {
		if res := savePassiveSettings([]byte(body)); res.StatusCode != 200 {
			t.Fatal(string(res.Body))
		}
		records, loaded = emptyState(), false
		loadState()
		observe("a", false)
		if records.Passive["a"][model].Missing != 1 || len(records.PassiveSettings.Discovered) != 1 {
			t.Fatal("manual selection or exclusion did not survive reload")
		}
	}
}

func TestPassiveHistorySurvivesNormalTraffic(t *testing.T) {
	setupTest(t)
	now := time.Now().UTC()
	const model = "gpt-6.3-astra"
	records.PassiveSettings.Enabled = true
	send := func(i int, missing bool) {
		t.Helper()
		h := http.Header{"X-Codex-Plan-Type": {"team"}}
		if !missing {
			h.Set("X-Codex-Safety-Buffering-Enabled", "true")
			h.Set("X-Codex-Safety-Buffering-Faster-Model", "fast")
		}
		data, _ := json.Marshal(map[string]any{"AuthID": "a", "Model": model, "Provider": "codex", "RequestedAt": now.Add(time.Duration(i) * time.Second), "Generate": true, "ResponseHeaders": h})
		if err := observeUsage(data); err != nil {
			t.Fatal(err)
		}
	}
	send(0, true)
	send(1, true)
	send(1, true)
	send(2, false)
	snapshot := records.lastSnapshot
	for i := 3; i <= 1001; i++ {
		send(i, false)
	}
	if records.lastSnapshot != snapshot {
		t.Fatal("rewrote unchanged status on ordinary traffic")
	}
	Quiesce()
	records, loaded = emptyState(), false
	loadState()
	s := records.Passive["a"][model]
	if s.Total != 1002 || s.Failures != 2 || len(s.Recent) != 20 || len(s.Incidents) != 1 || s.Missing != 0 {
		t.Fatalf("unexpected history: %+v", s)
	}
	for _, r := range s.Recent {
		if r.Missing {
			t.Fatal("old miss in recent marks")
		}
	}
	e := s.Incidents[0]
	if e.Count != 2 || !e.Start.Equal(now) || !e.Recovered.Equal(now.Add(2*time.Second)) {
		t.Fatal(e)
	}
	records.pruneIncidents(now.Add(incidentRetention + 2*time.Second))
	s = records.Passive["a"][model]
	if len(s.Incidents) != 0 || s.Failures != 2 || s.Total != 1002 {
		t.Fatal("expiry changed lifetime totals")
	}
}

func TestPassiveLateChecks(t *testing.T) {
	var s passiveSample
	now := time.Now().UTC()
	send := func(i int, missing bool) { s.record(now.Add(time.Duration(i)*time.Second), missing) }
	send(1, true)
	send(3, true)
	send(2, false)
	send(5, false)
	send(4, true)
	if len(s.Incidents) != 2 || s.Incidents[0].Count != 1 || s.Incidents[1].Count != 2 || s.Missing != 0 || s.Failures != 3 || s.Total != 5 {
		t.Fatal(s)
	}
	if !s.Incidents[1].Recovered.Equal(now.Add(5 * time.Second)) {
		t.Fatal(s)
	}
}
