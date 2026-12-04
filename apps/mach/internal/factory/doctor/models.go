package doctor

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// ladder is the models MACH knows, strongest first (0.38.1 models.LADDER).
var ladder = []string{"fable", "opus", "sonnet", "haiku"}

// earlierBuildDefault is the builder's default before 0.38.0 (0.38.1 models.EARLIER_BUILD_DEFAULT).
const earlierBuildDefault = "sonnet"

// family is the ladder name a configured model belongs to ("opus" for "opus", "claude-opus-5" or "Opus"), "" when it
// names none of them. 0.38.1: models.family.
func family(model string) string {
	text := strings.ToLower(model)
	for _, name := range ladder {
		if regexp.MustCompile(`(^|[^a-z])` + name + `([^a-z]|$)`).MatchString(text) {
			return name
		}
	}
	return ""
}

// checkModels: which models this account can use, and MACH's model settings on this machine set to match. Never a
// failure; .factory/config.json is never written.
func (s *session) checkModels(ctx context.Context) []Row {
	const id, title = "models", "Models this account can use"
	again := "Run /mach doctor --models to ask each model one short question now."
	if !s.factory {
		return []Row{row(id, title, NotChecked, "MACH is not installed here, so there are no model settings to check.", "Install MACH in this project with install.sh.")}
	}
	if s.needs.Models == nil {
		return []Row{row(id, title, NotChecked, "It could not be checked: the models check is not joined to this program.", "")}
	}
	mode := s.opts.Models
	skip := strings.ToLower(strings.TrimSpace(s.env("MACH_MODEL_CHECK")))
	if s.opts.Quick || skip == "skip" || skip == "off" || skip == "no" || skip == "0" {
		mode = "skip"
	}
	// Asked by itself only in an installed project, and never where the Factory may not start a program.
	automatic := s.manifest != nil && s.env("MACH_FACTORY_NO_START") == ""
	found, err := s.needs.Models(ctx, s.project, s.cfg, mode, automatic)
	if err != nil {
		return []Row{row(id, title, NotChecked, fmt.Sprintf("It could not be checked (%v).", err), again)}
	}
	if found.NotChecked != "" {
		switch found.NotChecked {
		case "skipped":
			return []Row{row(id, title, NotChecked, "Not checked: it was skipped. MACH asks each tier's model as set and steps down to the next one "+
				"that works when a model is refused.", again)}
		case "not yet":
			return []Row{row(id, title, NotChecked, "Not checked: it has not been checked on this machine yet. MACH asks each tier's model as set "+
				"and steps down to the next one that works when a model is refused.", again)}
		case "no claude":
			return []Row{row(id, title, NotChecked, "Not checked: the 'claude' program is not on PATH, so no model could be asked.", again)}
		}
		return []Row{row(id, title, NotChecked, fmt.Sprintf("Not checked: no model's answer said whether it can be used (%s). Nothing was changed.",
			found.NotChecked), again)}
	}
	on := found.At
	if len(on) > 10 {
		on = on[:10]
	}
	lead := fmt.Sprintf("Checked %s: no model answered", on)
	if len(found.Answered) > 0 {
		lead = fmt.Sprintf("Checked %s: %s answered", on, strings.Join(found.Answered, ", "))
	}
	if len(found.Unknown) > 0 {
		lead += fmt.Sprintf("; %s could not be told (%s)", strings.Join(found.Unknown, ", "), found.UnknownWhy)
	}
	if len(found.Changes)+len(found.Stays) > 0 {
		detail := lead + ". On this machine " + strings.Join(append(append([]string(nil), found.Changes...), found.Stays...), "; ") +
			". .factory/config.json is unchanged, so another machine or account keeps its own. MACH tries the set model again after " + found.Until + "."
		if len(found.Stays) == 0 {
			return []Row{row(id, title, OK, detail, "")}
		}
		return []Row{row(id, title, Warn, detail, "Check this account's plan or credits in Claude Code, then run /mach doctor --models again.")}
	}
	if len(found.Untold) > 0 {
		status := NotChecked
		if len(found.Answered) > 0 {
			status = OK
		}
		their := "their"
		if len(found.Untold) == 1 {
			their = "its"
		}
		return []Row{row(id, title, status, fmt.Sprintf("%s. Whether %s can use %s model is not known, so nothing was changed.", lead,
			strings.Join(found.Untold, ", "), their), again)}
	}
	return []Row{row(id, title, OK, lead+". Every tier's model can be used, so nothing was changed.", "")}
}

// checkBuilderModel: the builder's default is Opus since 0.38.0. A project whose settings still set models.build to
// Sonnet (the earlier template's value) is told, as advice; the file is never rewritten and this is never a failure.
func (s *session) checkBuilderModel() []Row {
	if !s.factory || !s.cfgOK {
		return nil
	}
	value := s.cfg.Models.Build
	if family(value) != earlierBuildDefault {
		return nil
	}
	return []Row{row("models.build", "The builder's model", Warn, fmt.Sprintf("models.build is \"%s\" in .factory/config.json. MACH's default for the "+
		"builder is now Opus, at effort high: it costs about twice what Sonnet does per token at Anthropic's published rates, and it fails "+
		"fewer attempts. Your setting is kept as it is; the verifier and the reviewers do not change either way.", value),
		"To build on Opus, set \"build\": \"opus\" under \"models\" in .factory/config.json.")}
}
