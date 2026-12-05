package doctor

import (
	"context"
	"fmt"
	"strings"

	"mach/internal/factory/models"
)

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
	claude := ""
	if mode != "skip" {
		claude = s.which("claude")
	}
	found, err := s.needs.Models(ctx, ModelsAsk{Project: s.project, Config: s.cfg, Mode: mode, Automatic: automatic, Claude: claude,
		Environ: s.environ, Now: s.now()})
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
		detail := fmt.Sprintf("Not checked: no model's answer said whether it can be used (%s). Nothing was changed.", found.NotChecked)
		if strings.Contains(found.NotChecked, "did not answer within") && s.env("CLAUDECODE") != "" {
			// Seen on 0.50.0: Claude Code ran the doctor in its sandbox, where the Claude Code the doctor starts reached no
			// model and was stopped at the limit; the same check from a terminal answered at once.
			return []Row{row(id, title, NotChecked, detail+" The doctor is running inside Claude Code. Where Claude Code runs commands in its "+
				"sandbox, a Claude Code started from there may not reach its models, and the same check answers from a terminal.",
				"Run .factory/bin/mach doctor --models in a terminal outside Claude Code, in this project. What it finds is kept for this machine.")}
		}
		return []Row{row(id, title, NotChecked, detail, again)}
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
	if models.Family(value) != models.EarlierBuildDefault {
		return nil
	}
	return []Row{row("models.build", "The builder's model", Warn, fmt.Sprintf("models.build is \"%s\" in .factory/config.json. MACH's default for the "+
		"builder is now Opus, at effort high: it costs about twice what Sonnet does per token at Anthropic's published rates, and it fails "+
		"fewer attempts. Your setting is kept as it is; the verifier and the reviewers do not change either way.", value),
		"To build on Opus, set \"build\": \"opus\" under \"models\" in .factory/config.json.")}
}
