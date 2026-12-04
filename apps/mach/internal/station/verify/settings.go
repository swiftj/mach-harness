package verify

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"mach/internal/config"
)

// settings is the verify section of .factory/config.json as this station reads it. config.Verify names only
// screen_evidence; the rest are still in its Rest and are read here as 0.38.1 read them, each with its default.
type settings struct {
	proof             jsontext.Value // "drive" or "tests", or one per app type ({"web": "tests", "default": ...})
	maxTries          int            // failed captures of one check before MACH stops trying it: 1 to 20, default 3
	run               jsontext.Value // verify.run: one recipe, or one per app type
	requiredEvidence  map[string][]string
	mergeWithUnproven bool
	neighboursSet     bool           // verify.neighbours is written in the file at all
	neighbours        jsontext.Value // its value as written
	neighboursEvery   bool           // verify.neighbours_every_risk
	screen            string         // prefer, require or never
}

const defaultTries = 3

func readSettings(cfg *config.Config) settings {
	rest := cfg.Verify.Rest
	s := settings{maxTries: defaultTries, proof: rest["proof"], run: rest["run"], screen: "prefer"}
	var n float64
	if raw, ok := rest["max_tries"]; ok && json.Unmarshal(raw, &n) == nil && n == float64(int(n)) && n >= 1 && n <= 20 {
		s.maxTries = int(n)
	}
	if raw, ok := rest["required_evidence"]; ok {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			s.requiredEvidence = map[string][]string{}
			for k, val := range m {
				if list, ok := val.([]any); ok {
					patterns := []string{}
					for _, item := range list {
						if p, ok := item.(string); ok {
							patterns = append(patterns, p)
						}
					}
					s.requiredEvidence[k] = patterns
				}
			}
		}
	}
	var b bool
	if raw, ok := rest["merge_with_unproven"]; ok && json.Unmarshal(raw, &b) == nil {
		s.mergeWithUnproven = b
	}
	if raw, ok := rest["neighbours"]; ok {
		s.neighboursSet, s.neighbours = true, raw
	}
	if raw, ok := rest["neighbours_every_risk"]; ok && json.Unmarshal(raw, &b) == nil {
		s.neighboursEvery = b
	}
	switch cfg.Verify.ScreenEvidence {
	case "prefer", "require", "never":
		s.screen = cfg.Verify.ScreenEvidence
	}
	return s
}

// proofSetting is verify.proof for this app type: ("drive" or "tests", the setting's name), or ("drive", "default").
func (s settings) proofSetting(appType string) (string, string) {
	if len(s.proof) == 0 {
		return "drive", "default"
	}
	var one string
	if json.Unmarshal(s.proof, &one) == nil {
		if one == "drive" || one == "tests" {
			return one, "verify.proof"
		}
		return "drive", "default"
	}
	var each map[string]any
	if json.Unmarshal(s.proof, &each) == nil {
		for _, key := range []string{appType, "default", "*"} {
			if val, ok := each[key].(string); ok && (val == "drive" || val == "tests") {
				if key == appType {
					return val, "verify.proof for " + appType
				}
				return val, "verify.proof"
			}
		}
	}
	return "drive", "default"
}

// rawRecipe is verify.run for this app type as the project wrote it; nil when there is none.
func (s settings) rawRecipe(appType string) jsontext.Value {
	var m map[string]jsontext.Value
	if len(s.run) == 0 || json.Unmarshal(s.run, &m) != nil {
		return nil
	}
	if _, ok := m["start"]; ok {
		return s.run
	}
	if one, ok := m[appType]; ok {
		var inner map[string]jsontext.Value
		if json.Unmarshal(one, &inner) == nil {
			return one
		}
	}
	return nil
}

// override is verify.required_evidence for this app type, which wins over everything else; nil when not set.
func (s settings) override(appType string) []string {
	if s.requiredEvidence == nil {
		return nil
	}
	if p, ok := s.requiredEvidence[appType]; ok {
		return p
	}
	return nil
}
