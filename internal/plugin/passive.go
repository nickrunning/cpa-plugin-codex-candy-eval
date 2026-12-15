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
	CheckedAt   time.Time `json:"checked_at,omitzero"`
	Missing     int       `json:"missing"`
	LastMissing time.Time `json:"last_missing,omitzero"`
	Overload    time.Time `json:"overload,omitzero"`
	Overloaded  bool      `json:"overloaded,omitempty"`
	// Prior misses within the window, only in memory for out-of-order completions.
	prior []time.Time
}

const signalWindow = 30 * time.Minute

func (s *passiveSample) trimPrior(cutoff time.Time) {
	for len(s.prior) > 0 && s.prior[0].Before(cutoff) {
		s.prior = s.prior[1:]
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
		// Keep the latest 502 for the next request, without losing a match
		// already observed for the current alert.
		matched := sample.Missing > 0 && !sample.Overloaded && at.Sub(sample.CheckedAt).Abs() <= signalWindow
		if at.After(sample.Overload) {
			sample.Overload = at
		}
		sample.Overloaded = sample.Overloaded || matched
		models[r.Model] = sample
		if matched {
			_ = saveStateLocked()
		}
		return nil
	}
	if !at.After(sample.CheckedAt) {
		// A late complete pair can break a streak, but never clear a newer miss.
		if missing || at.Equal(sample.CheckedAt) || len(sample.prior) == 0 || sample.CheckedAt.Sub(at) > signalWindow {
			return nil
		}
		sample.trimPrior(at)
		if n := len(sample.prior) + 1; n < sample.Missing {
			sample.Missing = n
			models[r.Model] = sample
			_ = saveStateLocked()
		}
		return nil
	}
	previous := sample.Missing
	wasOverloaded := sample.Overloaded
	newWindow := at.Sub(sample.CheckedAt) > signalWindow
	if !missing || newWindow {
		sample.Missing = 0
		sample.prior = nil
	}
	if missing {
		if sample.Missing > 0 {
			sample.prior = append(sample.prior, sample.CheckedAt)
			sample.trimPrior(at.Add(-signalWindow))
		}
		sample.Missing++
		sample.LastMissing = at
	}
	sample.Overloaded = missing && at.Sub(sample.Overload).Abs() <= signalWindow
	sample.CheckedAt = at
	models[r.Model] = sample
	// Avoid rewriting all test histories for every successful request.
	changed := wasOverloaded != sample.Overloaded || min(previous, 2) != min(sample.Missing, 2)
	if newDiscovery || newWindow || changed || time.Since(records.lastSnapshot) >= 5*time.Minute {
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
