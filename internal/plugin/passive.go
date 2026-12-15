package plugin

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
)

// These models have a known baseline. Others must first return a complete pair.
var baselineModels = []string{"gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.2-sol"}

const maxPassiveModels = 200

type passiveSettings struct {
	Enabled      bool     `json:"enabled"`
	AutoDiscover bool     `json:"auto_discover"`
	Models       []string `json:"models"`
	Excluded     []string `json:"excluded,omitempty"`
	// Discovery is server-owned, independent of the operator's selections.
	Discovered []string `json:"discovered,omitempty"`
}

func validPassiveModel(model string) bool {
	return validModelName(model, false) && strings.TrimSpace(model) == model
}

func savePassiveSettings(body []byte) managementResponse {
	var settings passiveSettings
	if err := json.Unmarshal(body, &settings); err != nil || settings.Models == nil || len(settings.Models) > maxPassiveModels || len(settings.Excluded) > maxPassiveModels {
		return jsonError(http.StatusBadRequest, "监测模型列表无效")
	}
	if settings.Enabled && !settings.AutoDiscover && len(settings.Models) == 0 {
		return jsonError(http.StatusBadRequest, "开启前请至少选择一个模型")
	}
	for _, model := range slices.Concat(settings.Models, settings.Excluded) {
		if !validPassiveModel(model) {
			return jsonError(http.StatusBadRequest, "请使用上游模型 ID，不含推理强度")
		}
	}
	slices.Sort(settings.Models)
	settings.Models = slices.Compact(settings.Models)
	slices.Sort(settings.Excluded)
	settings.Excluded = slices.DeleteFunc(slices.Compact(settings.Excluded), func(model string) bool {
		return slices.Contains(settings.Models, model)
	})
	mu.Lock()
	defer mu.Unlock()
	previous := records.PassiveSettings
	// A new model may have been observed since the settings page loaded.
	settings.Discovered = previous.Discovered
	records.PassiveSettings = settings
	if err := saveStateLocked(); err != nil {
		records.PassiveSettings = previous
		return jsonError(http.StatusInternalServerError, storageError)
	}
	return jsonResponse(http.StatusOK, settings)
}

// One summary per credential and model.
type passiveSample struct {
	CheckedAt   time.Time         `json:"checked_at,omitzero"`
	Missing     int               `json:"missing"`
	LastMissing time.Time         `json:"last_missing,omitzero"`
	Overload    time.Time         `json:"overload,omitzero"`
	Overloaded  bool              `json:"overloaded,omitempty"`
	Total       int               `json:"total"`
	Failures    int               `json:"failures"`
	Recent      []passiveCheck    `json:"recent,omitempty"`
	Incidents   []passiveIncident `json:"incidents,omitempty"`
}

type passiveCheck struct {
	At      time.Time `json:"at"`
	Missing bool      `json:"missing,omitempty"`
}

type passiveIncident struct {
	Start      time.Time `json:"start"`
	Last       time.Time `json:"last"`
	Count      int       `json:"count"`
	Overloaded bool      `json:"overloaded,omitempty"`
	Recovered  time.Time `json:"recovered,omitzero"`
	// Keep only recent miss times in memory to split an ongoing incident
	// when a slower, successful request finishes out of order.
	prior []time.Time
}

const signalWindow = 30 * time.Minute
const incidentRetention = 90 * 24 * time.Hour

func (s *state) pruneIncidents(now time.Time) {
	cutoff := now.Add(-incidentRetention)
	for _, models := range s.Passive {
		for id, sample := range models {
			n := 0
			for n < len(sample.Incidents) && sample.Incidents[n].Last.Before(cutoff) {
				n++
			}
			if n > 0 {
				sample.Incidents = slices.Delete(sample.Incidents, 0, n)
				models[id] = sample
			}
			for i := range sample.Incidents {
				if sample.Incidents[i].Last.Before(now.Add(-signalWindow)) {
					sample.Incidents[i].prior = nil
				}
			}
		}
	}
}

func (e passiveIncident) near(at time.Time) bool {
	return !at.Before(e.Start.Add(-signalWindow)) && !at.After(e.Last.Add(signalWindow))
}

// Apply a check in request order. Keep incidents independent of the 20 marks.
func (s *passiveSample) record(at time.Time, missing bool) bool {
	if s.CheckedAt.Sub(at) > signalWindow || at.Equal(s.CheckedAt) {
		return false
	}
	i, found := slices.BinarySearchFunc(s.Recent, at, func(c passiveCheck, t time.Time) int { return c.At.Compare(t) })
	if found {
		return false
	}
	s.Total++
	if missing {
		s.Failures++
		if at.After(s.LastMissing) {
			s.LastMissing = at
		}
		s.miss(at, i)
	} else {
		s.recover(at)
	}
	s.Recent = slices.Insert(s.Recent, i, passiveCheck{at, missing})
	if len(s.Recent) > historyLimit {
		s.Recent = s.Recent[1:]
	}
	if at.After(s.CheckedAt) {
		s.CheckedAt = at
	}
	s.Missing, s.Overloaded = 0, false
	if n := len(s.Incidents); n > 0 {
		last := s.Incidents[n-1]
		if last.Last.Equal(s.CheckedAt) {
			s.Missing, s.Overloaded = last.Count, last.Overloaded
		}
	}
	return true
}

func (s *passiveSample) miss(at time.Time, next int) {
	// A late miss may already have a recovery or belong to the following run.
	var recovery time.Time
	if next < len(s.Recent) && !s.Recent[next].Missing {
		recovery = s.Recent[next].At
	}
	i := len(s.Incidents)
	for i > 0 && s.Incidents[i-1].Start.After(at) {
		i--
	}
	if i > 0 {
		e := &s.Incidents[i-1]
		if e.near(at) && (e.Recovered.IsZero() || at.Before(e.Recovered)) {
			e.Count++
			if at.After(e.Last) {
				e.prior = append(e.prior, e.Last)
				e.Last = at
			} else {
				j, _ := slices.BinarySearchFunc(e.prior, at, time.Time.Compare)
				e.prior = slices.Insert(e.prior, j, at)
			}
			for len(e.prior) > 0 && e.Last.Sub(e.prior[0]) > signalWindow {
				e.prior = e.prior[1:]
			}
			e.Overloaded = e.Overloaded || e.near(s.Overload)
			return
		}
	}
	if i < len(s.Incidents) && recovery.IsZero() && s.Incidents[i].near(at) {
		e := &s.Incidents[i]
		e.Start = at
		e.Count++
		e.prior = slices.Insert(e.prior, 0, at)
		e.Overloaded = e.Overloaded || e.near(s.Overload)
		return
	}
	e := passiveIncident{Start: at, Last: at, Count: 1, Recovered: recovery}
	e.Overloaded = e.near(s.Overload)
	s.Incidents = slices.Insert(s.Incidents, i, e)
}

func (s *passiveSample) recover(at time.Time) {
	for i := len(s.Incidents) - 1; i >= 0; i-- {
		e := &s.Incidents[i]
		if at.Before(e.Start) {
			continue
		}
		if !e.Recovered.IsZero() && !at.Before(e.Recovered) {
			return
		}
		if at.After(e.Last) {
			e.Recovered = at
			return
		}
		// A late success separates the earlier misses from the newer ones.
		j, _ := slices.BinarySearchFunc(e.prior, at, time.Time.Compare)
		if j > 0 {
			tail := *e
			tail.prior = e.prior[j:]
			tail.Start = tail.Last
			if len(tail.prior) > 0 {
				tail.Start = tail.prior[0]
			}
			tail.Count = len(tail.prior) + 1
			tail.Overloaded = tail.near(s.Overload)
			e.Last, e.Count, e.Recovered = e.prior[j-1], e.Count-tail.Count, at
			e.prior = e.prior[: j-1 : j-1]
			e.Overloaded = e.near(s.Overload)
			s.Incidents = slices.Insert(s.Incidents, i+1, tail)
		}
		return
	}
}

// usage.handle receives the host's UsageRecord directly. Ignore client keys,
// prompts and other fields unrelated to the observation.
func observeUsage(data []byte) error {
	mu.Lock()
	enabled := records.PassiveSettings.Enabled
	mu.Unlock()
	if !enabled {
		return nil
	}
	var r struct {
		Provider, AuthID, Model string
		Generate, Failed        bool
		RequestedAt             time.Time
		Failure                 struct {
			StatusCode int
			Body       string
		}
		ResponseHeaders http.Header
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	if r.Provider != "codex" || r.AuthID == "" || !r.Generate || r.RequestedAt.IsZero() {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	settings := &records.PassiveSettings
	if !settings.Enabled || !validPassiveModel(r.Model) || slices.Contains(settings.Excluded, r.Model) {
		return nil
	}
	manual := slices.Contains(settings.Models, r.Model)
	if !manual && !settings.AutoDiscover {
		return nil
	}
	missing := false
	if r.Failed {
		if r.Failure.StatusCode != 502 || !strings.Contains(r.Failure.Body, "server_is_overloaded") {
			return nil
		}
	} else {
		var valid bool
		missing, valid = missingBuffering(r.ResponseHeaders)
		if !valid {
			return nil
		}
	}

	newDiscovery := !manual && !slices.Contains(settings.Discovered, r.Model)
	if newDiscovery {
		// Only a successful generation with a complete pair can enroll a new ID.
		if r.Failed || missing || len(settings.Discovered) >= maxPassiveModels {
			return nil
		}
		settings.Discovered = append(settings.Discovered, r.Model)
	}
	if missing && !slices.Contains(baselineModels, r.Model) && records.Passive[r.AuthID][r.Model].CheckedAt.IsZero() {
		return nil
	}
	if records.Passive == nil {
		records.Passive = make(map[string]map[string]passiveSample)
	}
	models := records.Passive[r.AuthID]
	if models == nil {
		models = make(map[string]passiveSample)
		records.Passive[r.AuthID] = models
	}
	sample := models[r.Model]
	at := r.RequestedAt.UTC()
	if r.Failed {
		if at.After(sample.Overload) {
			sample.Overload = at
		}
		changed := false
		for i := len(sample.Incidents) - 1; i >= 0; i-- {
			e := &sample.Incidents[i]
			if at.Sub(e.Last) > signalWindow {
				break
			}
			if !e.Overloaded && e.near(at) {
				e.Overloaded, changed = true, true
				if e.Last.Equal(sample.CheckedAt) {
					sample.Overloaded = true
				}
			}
		}
		models[r.Model] = sample
		if changed {
			_ = saveStateLocked()
		}
		return nil
	}
	previous := sample
	if !sample.record(at, missing) {
		return nil
	}
	models[r.Model] = sample
	records.passiveDirty = true
	// Save new incidents and alert changes immediately, batch stable counts.
	changed := len(previous.Incidents) != len(sample.Incidents) || previous.Overloaded != sample.Overloaded ||
		min(previous.Missing, 2) != min(sample.Missing, 2)
	if newDiscovery || previous.CheckedAt.IsZero() || changed || time.Since(records.lastSnapshot) >= 5*time.Minute {
		_ = saveStateLocked()
	}
	return nil
}

// missingBuffering returns whether both headers disappeared and whether the
// response carries enough information to judge.
func missingBuffering(headers http.Header) (missing, valid bool) {
	// A missing header collection or a generic proxy response is not evidence.
	// Presence matters: an empty/false value or a partial pair is inconclusive.
	var codex, enabled, faster bool
	for name, values := range headers {
		switch strings.ToLower(name) {
		case "x-codex-plan-type", "x-codex-primary-used-percent", "x-codex-turn-state":
			codex = codex || len(values) > 0 && strings.TrimSpace(values[0]) != ""
		case "x-codex-safety-buffering-enabled":
			enabled = true
			if len(values) == 0 || !strings.EqualFold(strings.TrimSpace(values[0]), "true") {
				return false, false
			}
		case "x-codex-safety-buffering-faster-model":
			faster = true
			if len(values) == 0 || strings.TrimSpace(values[0]) == "" {
				return false, false
			}
		}
	}
	if enabled != faster || !enabled && !codex {
		return false, false
	}
	return !enabled, true
}
