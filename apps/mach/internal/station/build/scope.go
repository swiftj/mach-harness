package build

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/adr"
	"mach/internal/refusal"
	"mach/internal/scan"
	"mach/internal/station/build/core"
	"mach/internal/store"
	"mach/internal/workspace"
)

// SecretRemedy is what a step refused for a secret says to do.
const SecretRemedy = "Never commit a credential. Read it at run time from the environment or a secret store; in a test, build a fake one at run " +
	"time (for example by joining two strings) so that no file holds it. If what was found is not a secret at all, rerun with " +
	"--not-a-secret \"<why>\"; the reason and the places (never the value) go to the reviewers. Never use it for a real credential."

// checkScope is the scope gate (0.38.1 check_scope): a task changes only the files the plan gave it, and never a
// committed test unless it says so. No task writes Claude Code's configuration or an architecture decision record, and
// no lane changes another lane's files; no override allows those.
func (s *station) checkScope(b *core.Build, task *core.Task, files []string, o *Options) error {
	if len(files) == 0 {
		return refusal.Newf("changed-no-files", "%s changed no files. Do the task's work in %s first.", task.ID, b.Work())
	}
	var config []string
	for _, name := range files {
		if workspace.Protected(name) {
			config = append(config, name)
		}
	}
	if len(config) > 0 {
		return refusal.Newf("claude-config", "%s writes Claude Code configuration (%s), which a ticket's workspace never holds. Remove it; a person "+
			"makes that change outside the factory. No override allows it.", task.ID, strings.Join(head(config, 3), ", "))
	}
	if decisions := adrFiles(b, files); len(decisions) > 0 {
		return refusal.Newf("adr-files", "%s changes architecture decision records (%s). Only people change an ADR, by pull request; no override "+
			"allows it. Undo those changes. If the code cannot follow an ADR, stop and report it.", task.ID, strings.Join(head(decisions, 3), ", "))
	}
	if b.Kind == core.LaneBuild {
		other := b.ForeignFiles()
		var foreign []string
		for _, name := range files {
			if slices.Contains(other, name) {
				foreign = append(foreign, name)
			}
		}
		if foreign = sortedSet(foreign); len(foreign) > 0 {
			return refusal.Newf("lane-scope", "%s is in lane %s but changes files the plan gives another lane: %s. Lanes are built at the same "+
				"time from the same starting point, so a lane never changes another lane's file, and no override allows it (neither "+
				"--allow-extra nor --amend-test). Undo those changes. If this lane cannot be built without them, the plan's claim that its "+
				"lanes are independent is wrong for it. Hand the lane's remaining tasks back to the ticket's builder, who builds them one "+
				"at a time after the join and may change any file their plan gives them: %s hand-back %s --lane %s --reason \"<which "+
				"file, and why>\". This lane's committed work is kept and lands at the join. Report it too, naming the file, so the plan "+
				"is put right.", task.ID, b.LaneName, strings.Join(head(foreign, 5), ", "), b.Command(), b.ID, b.LaneName)
		}
	}
	var frozen []string
	if task.Kind != "test" {
		for _, name := range files {
			if slices.Contains(b.Record.TestFiles, name) {
				frozen = append(frozen, name)
			}
		}
		frozen = sortedSet(frozen)
	}
	if len(frozen) > 0 {
		if o.AmendTest == "" {
			return refusal.Newf("frozen-tests", "%s is a [%s] task but it changes tests that are already committed: %s. Make the code satisfy "+
				"the tests, not the reverse. If a test is genuinely wrong, rerun with --amend-test \"<why>\"; the reason goes to the reviewers.",
				task.ID, task.Kind, strings.Join(frozen, ", "))
		}
		b.Deviation(task.ID, "test-amended", strings.Join(frozen, ", ")+": "+o.AmendTest)
	}
	installed := s.installedFiles(task) // what install changed for this task needs no reason
	var extra []string
	for _, name := range files {
		if len(task.Files) > 0 && !slices.Contains(task.Files, name) && !installed[name] && !slices.Contains(frozen, name) {
			extra = append(extra, name)
		}
	}
	if len(extra) > 0 {
		if o.AllowExtra == "" {
			return refusal.Newf("scope", "%s changed files the plan did not give it: %s. Its files are: %s. Undo the extra changes, or if they are "+
				"truly needed rerun with --allow-extra \"<why>\"; the reason goes to the reviewers.", task.ID, strings.Join(extra, ", "),
				strings.Join(sortedSet(task.Files), ", "))
		}
		b.Deviation(task.ID, "files-outside-plan", strings.Join(extra, ", ")+": "+o.AllowExtra)
	}
	return checkSecrets(b, task, files, o)
}

// adrFiles are the files among these that are architecture decision records.
func adrFiles(b *core.Build, files []string) []string {
	folder := adrFolder(b)
	var out []string
	for _, name := range files {
		if adr.InFolder(strings.TrimPrefix(name, "./"), folder) {
			out = append(out, name)
		}
	}
	return out
}

// adrFolder is the decision records' folder, relative to the repository root.
func adrFolder(b *core.Build) string {
	if b.Config.ADR.Dir != "" {
		return b.Config.ADR.Dir
	}
	return "docs/adr"
}

// checkSecrets is the secrets gate (0.38.1 check_secrets): no secret enters the branch. A candidate refuses the step
// unless the builder records why it is not a secret; the record keeps the places, never the value.
func checkSecrets(b *core.Build, task *core.Task, files []string, o *Options) error {
	if len(files) == 0 || !b.Config.Security.Scan.Enabled {
		return nil
	}
	found := scan.FindSecrets(pendingDiff(b, files))
	if len(found.Candidates) == 0 {
		return nil
	}
	var places []string
	for _, c := range found.Candidates[:min(10, len(found.Candidates))] {
		places = append(places, fmt.Sprintf("%s:%d (%s)", c.File, c.Line, c.Kind))
	}
	placesText := strings.Join(places, "; ")
	if found.Total > 10 {
		placesText += fmt.Sprintf("; and %d more", found.Total-10)
	}
	if o.NotASecret == "" {
		return refusal.Newf("secret-candidate", "%s: what is about to be committed looks like it holds a secret: %s. Nothing was committed. %s",
			task.ID, placesText, SecretRemedy)
	}
	if len(scan.InText(o.NotASecret)) > 0 {
		return refusal.New("secret-in-reason", "--not-a-secret: the reason itself looks like it holds a secret. Say why in words; never quote the value.")
	}
	d := b.Deviation(task.ID, "not-a-secret", placesText+": "+o.NotASecret)
	type place struct {
		File string `json:"file"`
		Line int    `json:"line"`
		Kind string `json:"kind"`
	}
	kept := make([]place, 0, len(found.Candidates))
	for _, c := range found.Candidates {
		kept = append(kept, place{c.File, c.Line, c.Kind})
	}
	if raw := core.Raw(kept); raw != nil {
		if d.Rest == nil {
			d.Rest = store.Rest{}
		}
		d.Rest["candidates"] = raw
	}
	return nil
}

// pendingDiff is what is about to be committed, as a diff against HEAD: tracked files from Git, new files as wholly
// added (0.38.1 pending_diff).
func pendingDiff(b *core.Build, files []string) string {
	tracked := map[string]bool{}
	if len(files) > 0 {
		for _, name := range strings.Split(b.Git(b.Work(), append([]string{"ls-files", "--"}, files...)...).Stdout, "\n") {
			tracked[name] = true
		}
	}
	var out strings.Builder
	for _, name := range files {
		if tracked[name] {
			out.WriteString(b.Git(b.Work(), "diff", "--unified=0", "--no-color", "--no-ext-diff", "HEAD", "--", name).Stdout)
			continue
		}
		path := filepath.Join(b.Work(), name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		data = data[:min(len(data), 4_000_000)]
		if slices.Contains(data, 0) {
			continue
		}
		text := strings.ToValidUTF8(string(data), "�")
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
		lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
		if text == "" {
			lines = nil
		}
		fmt.Fprintf(&out, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", name, name, name, len(lines))
		for _, line := range lines {
			out.WriteString("+" + line + "\n")
		}
	}
	return out.String()
}
