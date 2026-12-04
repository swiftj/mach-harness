package verify

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"mach/internal/config"
)

// settings is the verify section of .factory/config.json as this station uses it, from config.Verify.
type settings struct {
	proof             jsontext.Value // "drive" or "tests", or one per app type ({"web": "tests", "default": ...})
	maxTries          int            // failed captures of one check before MACH stops trying it: 1 to 20
	run               jsontext.Value // verify.run: one recipe, or one per app type
	requiredEvidence  map[string][]string
	mergeWithUnproven bool
	neighboursSet     bool           // verify.neighbours is written in the file at all
	neighbours        jsontext.Value // its value as written
	neighboursEvery   bool           // verify.neighbours_every_risk
	screen            string         // prefer, require or never
}

func readSettings(cfg *config.Config) settings {
	v, d := cfg.Verify, config.Default().Verify
	s := settings{maxTries: v.MaxTries, proof: v.Proof, run: v.Run, requiredEvidence: v.RequiredEvidence,
		mergeWithUnproven: v.MergeWithUnproven, neighboursEvery: v.NeighboursEveryRisk, screen: v.ScreenEvidence}
	if s.maxTries < 1 || s.maxTries > 20 {
		s.maxTries = d.MaxTries
	}
	if len(v.Neighbours) > 0 {
		s.neighboursSet, s.neighbours = true, v.Neighbours
	}
	switch s.screen {
	case "prefer", "require", "never":
	default:
		s.screen = d.ScreenEvidence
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
