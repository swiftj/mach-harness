package cleanup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/proc"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/work"
)

func archiveFolder(project string) string {
	return filepath.Join(store.In(project).Factory(), "archive")
}

// nextArchive is .factory/archive/<ticket>.tar.gz, or <ticket>-<n>.tar.gz when an earlier one is there: an archive is
// never overwritten.
func nextArchive(project, id string) string {
	folder := archiveFolder(project)
	path := filepath.Join(folder, id+".tar.gz")
	for n := 2; exists(path); n++ {
		path = filepath.Join(folder, fmt.Sprintf("%s-%d.tar.gz", id, n))
	}
	return path
}

var earlierRE = regexp.MustCompile(`^-\d+$`)

// earlierArchives are the archives an earlier cleanup of this ticket kept, never a link.
func earlierArchives(project, id string) []string {
	found := []string{}
	matches, _ := filepath.Glob(filepath.Join(archiveFolder(project), id+"*.tar.gz"))
	slices.Sort(matches)
	for _, path := range matches {
		name := filepath.Base(path)
		rest := name[len(id) : len(name)-len(".tar.gz")]
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && (rest == "" || earlierRE.MatchString(rest)) {
			found = append(found, rel(project, path))
		}
	}
	return found
}

// archiveFailed is the refusal of an archive that could not be written whole: nothing was deleted.
func archiveFailed(err error) error {
	return refusal.New("archive-failed", "Archiving failed, so nothing was deleted. "+err.Error()).
		Then("Fix the cause, then run cleanup again.")
}

// tarWriter adds members to the archive and remembers their names.
type tarWriter struct {
	tw    *tar.Writer
	names []string
	now   time.Time
}

func (t *tarWriter) bytes(name string, data []byte) error {
	if err := t.tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), ModTime: t.now, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := t.tw.Write(data)
	t.names = append(t.names, name)
	return err
}

// file adds one file or link as name; a folder with everything in it, skipping what skip says.
func (t *tarWriter) path(path, name string, skip func(name string) bool) error {
	return filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		member := name
		if p != path {
			member = name + "/" + filepath.ToSlash(rel(path, p))
		}
		if skip != nil && skip(member) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			if link, err = os.Readlink(p); err != nil {
				return err
			}
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name = member
		if d.IsDir() {
			header.Name += "/"
		}
		if err := t.tw.WriteHeader(header); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(t.tw, f)
			f.Close()
			if err != nil {
				return err
			}
		}
		if !d.IsDir() {
			t.names = append(t.names, member)
		}
		return nil
	})
}

// bundle saves the commits refs reach that excludes do not as a Git bundle at path, and checks Git can read it back.
func bundle(ctx context.Context, project string, refs, excludes []string, path, what, code string) error {
	git := gitx.At(project)
	args := append([]string{"bundle", "create", path}, refs...)
	if len(excludes) > 0 {
		args = append(append(args, "--not"), excludes...)
	}
	res, err := git.Run(ctx, args...)
	if err == nil && !res.OK() && len(excludes) > 0 && code == "branch-bundle-failed" {
		res, err = git.Run(ctx, append([]string{"bundle", "create", path}, refs...)...)
	}
	if info, statErr := os.Stat(path); err != nil || !res.OK() || statErr != nil || info.Size() == 0 {
		return refusal.Newf(code, "git could not bundle %s: %s", what, strings.TrimSpace(res.Stderr))
	}
	if check, err := git.Run(ctx, "bundle", "verify", path); err != nil || !check.OK() {
		return refusal.Newf(strings.Replace(code, "failed", "unverified", 1), "The bundle of %s does not verify: %s", what, strings.TrimSpace(check.Stderr))
	}
	return nil
}

// saveUncommitted adds a checkout's uncommitted changes as uncommitted.patch and its untracked files under untracked/,
// beneath prefix; what test runs leave behind is not saved.
func saveUncommitted(ctx context.Context, t *tarWriter, repo, prefix, code string) error {
	raw, err := gitx.At(repo).Raw(ctx, "diff", "HEAD", "--binary")
	if err != nil {
		return refusal.Newf(code, "git could not write the uncommitted changes of %s as a patch: %v", repo, err)
	}
	if raw != "" {
		if err := t.bytes(prefix+"/uncommitted.patch", []byte(raw)); err != nil {
			return err
		}
	}
	listed, _ := gitx.At(repo).Raw(ctx, "ls-files", "--others", "--exclude-standard", "-z")
	for _, name := range strings.Split(listed, "\x00") {
		name = strings.TrimSuffix(name, "/")
		if name != "" && !IsByproduct(name) {
			if err := t.path(filepath.Join(repo, name), prefix+"/untracked/"+name, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// archiveInput is what goes into a ticket's archive besides its folder.
type archiveInput struct {
	target     string
	dirty      bool     // the checkout's uncommitted work is saved
	branchFrom []string // when not nil: the branch is bundled against these refs
	mergedAs   string   // cell.json is archived with merged_as
	log        []byte   // the lifecycle log with cleanup's closing records, archived in place of the file
	replans    []string // the kept refs to bundle, and what holds their commits already
	replanNot  []string
	lanes      *LaneSurvey
}

// writeArchive writes the archive beside the others, checks it, and returns its member names. On any failure nothing
// is left behind and nothing has been deleted.
func writeArchive(ctx context.Context, c *cell, in archiveInput, now time.Time) (names []string, err error) {
	tmp := filepath.Join(store.In(c.project).Factory(), "tmp")
	base := filepath.Base(in.target)
	partial := filepath.Join(tmp, "cleanup-"+base+".partial")
	bundles := map[string]string{"branch": filepath.Join(tmp, "cleanup-"+base+".bundle"), "replans": filepath.Join(tmp, "cleanup-"+base+".replans.bundle"),
		"lanes": filepath.Join(tmp, "cleanup-"+base+".lanes.bundle")}
	defer func() {
		for _, b := range bundles {
			_ = os.Remove(b)
		}
		if err != nil {
			_ = os.Remove(partial)
			if r, ok := refusal.As(err); ok && r.Code == "archive-failed" {
				return
			}
			err = archiveFailed(err)
		}
	}()
	expected := []string{}
	for _, m := range c.members() {
		expected = append(expected, c.id+"/"+m)
	}
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(in.target), 0o755); err != nil {
		return nil, err
	}
	f, err := os.Create(partial)
	if err != nil {
		return nil, err
	}
	gz := gzip.NewWriter(f)
	t := &tarWriter{tw: tar.NewWriter(gz), now: now}
	fail := func(e error) ([]string, error) { t.tw.Close(); gz.Close(); f.Close(); return nil, e }
	entries, _ := os.ReadDir(c.root)
	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(c.root, name)
		var err error
		switch {
		case name == "repo":
		case name == "cell.json" && in.mergedAs != "":
			var info map[string]jsontext.Value
			if err = store.Unmarshal(c.raw, &info); err == nil {
				info["merged_as"] = jsontext.Value(`"` + in.mergedAs + `"`)
				var data []byte
				if data, err = store.Marshal(info); err == nil {
					err = t.bytes(c.id+"/cell.json", data)
				}
			}
		case name == work.LogFile && in.log != nil:
			err = t.bytes(c.id+"/"+work.LogFile, in.log)
		case name == lanesFolder: // every lane's state files, never a lane's checkout
			err = t.path(path, c.id+"/"+name, func(member string) bool { return isLaneTree(strings.Split(member, "/")[1:]) })
		default:
			err = t.path(path, c.id+"/"+name, nil)
		}
		if err != nil {
			return fail(err)
		}
	}
	add := func(kind string, refs, not []string, member, what, code string) error {
		if err := bundle(ctx, c.project, refs, not, bundles[kind], what, code); err != nil {
			return err
		}
		expected = append(expected, c.id+"/"+member)
		return t.path(bundles[kind], c.id+"/"+member, nil)
	}
	if in.branchFrom != nil {
		if err := add("branch", []string{"refs/heads/" + c.info.Branch}, in.branchFrom, "branch.bundle", "the branch "+c.info.Branch, "branch-bundle-failed"); err != nil {
			return fail(err)
		}
	}
	if in.replans != nil {
		if err := add("replans", in.replans, in.replanNot, "replans.bundle", "the refs MACH kept for this ticket", "kept-refs-bundle-failed"); err != nil {
			return fail(err)
		}
	}
	if in.dirty {
		if err := saveUncommitted(ctx, t, c.repo, c.id, "patch-failed"); err != nil {
			return fail(err)
		}
	}
	if in.lanes != nil && in.lanes.UnkeptCommits > 0 {
		if err := add("lanes", in.lanes.BundleRefs, in.lanes.BundleExcludes, lanesBundle, "the lane branches", "lanes-bundle-failed"); err != nil {
			return fail(err)
		}
	}
	if in.lanes != nil {
		for _, lane := range in.lanes.lanesWithFiles() {
			if err := saveUncommitted(ctx, t, in.lanes.Worktrees[lane], c.id+"/"+lanesSaved+"/"+lane, "lane-patch-failed"); err != nil {
				return fail(err)
			}
		}
	}
	for _, closer := range []io.Closer{t.tw, gz, f} {
		if err := closer.Close(); err != nil {
			return nil, err
		}
	}
	listed, err := listArchive(partial)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, name := range expected {
		if !slices.Contains(listed, name) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 || !slices.Contains(listed, c.id+"/cell.json") {
		return nil, fmt.Errorf("The archive did not come out complete (missing: %s).", or(strings.Join(missing[:min(5, len(missing))], ", "), "cell.json"))
	}
	for _, name := range listed {
		parts := strings.Split(name, "/")
		if len(parts) > 1 && parts[1] == "repo" {
			return nil, errors.New("The archive unexpectedly contains the worktree.")
		}
		if isLaneTree(parts[1:]) {
			return nil, errors.New("The archive unexpectedly contains a lane's worktree.")
		}
	}
	if exists(in.target) {
		return nil, fmt.Errorf("%s appeared while archiving; refusing to overwrite it.", in.target)
	}
	if err := os.Rename(partial, in.target); err != nil {
		return nil, err
	}
	slices.Sort(listed)
	return listed, nil
}

// listArchive is every file's name in a .tar.gz archive.
func listArchive(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	r := tar.NewReader(gz)
	var names []string
	for {
		h, err := r.Next()
		if err == io.EOF {
			return names, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeDir {
			names = append(names, h.Name)
		}
	}
}

// ReadMember is one file of a ticket's archive, for a person or a test checking what was kept.
func ReadMember(archive, member string) ([]byte, error) {
	f, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	r := tar.NewReader(gz)
	for {
		h, err := r.Next()
		if err != nil {
			return nil, fmt.Errorf("%s is not in %s", member, archive)
		}
		if h.Name == member {
			var b bytes.Buffer
			_, err := io.Copy(&b, r)
			return b.Bytes(), err
		}
	}
}

// ArchiveMembers is every file's name in a ticket's archive.
func ArchiveMembers(archive string) ([]string, error) { return listArchive(archive) }

// publishCommand is records.publish_command: a list of strings run without a shell. {archive} is the archive's path
// and {ticket} the ticket ID; with no {archive} the path is the last argument. The problem when it is malformed.
func publishCommand(cfg *config.Config) ([]string, string) {
	raw, ok := cfg.Records.Rest["publish_command"]
	if !ok || string(raw) == "null" {
		return nil, ""
	}
	var argv []string
	if store.Unmarshal(raw, &argv) != nil || len(argv) == 0 || slices.Contains(argv, "") {
		return nil, `records.publish_command in .factory/config.json must be a list of strings, such as ["tool", "{archive}"].`
	}
	return argv, ""
}

const publishTimeout = 300 * time.Second

// publish hands the written and checked archive to the team's own command. It never fails a cleanup: what happened is
// returned for the run record; nil when no command is set.
func publish(ctx context.Context, project string, cfg *config.Config, id, archive string) *Published {
	template, problem := publishCommand(cfg)
	if problem != "" {
		return &Published{Note: &problem}
	}
	if template == nil {
		return nil
	}
	var argv []string
	named := false
	for _, part := range template {
		named = named || strings.Contains(part, "{archive}")
		argv = append(argv, strings.ReplaceAll(strings.ReplaceAll(part, "{archive}", archive), "{ticket}", id))
	}
	if !named {
		argv = append(argv, archive)
	}
	program := argv[0]
	if strings.Contains(program, "/") && !filepath.IsAbs(program) {
		argv[0] = filepath.Join(project, program)
	}
	res, err := proc.Run(ctx, proc.Cmd{Argv: argv, Dir: project, Timeout: publishTimeout})
	if err != nil {
		note := fmt.Sprintf("The command could not be started: %v.", err)
		var missing *proc.NotFound
		if errors.As(err, &missing) {
			note = fmt.Sprintf("'%s' is not installed or not on PATH, so the archive was not published.", program[:min(80, len(program))])
		}
		return &Published{Note: &note}
	}
	if res.TimedOut {
		note := fmt.Sprintf("Still running after %d seconds; stopped.", int(publishTimeout.Seconds()))
		return &Published{Ran: true, Note: &note}
	}
	out := strings.TrimSpace(res.Stderr)
	if out == "" {
		out = strings.TrimSpace(res.Stdout)
	}
	code := res.Code
	p := &Published{Ran: true, OK: res.OK(), ExitCode: &code}
	if out != "" {
		lines := strings.Split(out, "\n")
		last := strings.Join(strings.Fields(lines[len(lines)-1]), " ")
		last = string([]rune(last)[:min(200, len([]rune(last)))])
		if note := rules.Redact(last); note != "" {
			p.Note = &note
		}
	}
	return p
}

// OldArchives is said once per project: the archives .factory/archive/ held from before, when the project no longer
// keeps every archive.
type OldArchives struct {
	Count  int    `json:"count"`
	Folder string `json:"folder"`
	Note   string `json:"note"`
}

const notesFile = "notes.json"

func noteOldArchives(project, setting, made string, now time.Time) *OldArchives {
	if setting == "all" {
		return nil
	}
	folder := archiveFolder(project)
	var notes map[string]jsontext.Value
	readJSON(filepath.Join(folder, notesFile), &notes)
	if present(notes["old_archives_noted_at"]) {
		return nil
	}
	var old []string
	matches, _ := filepath.Glob(filepath.Join(folder, "*.tar.gz"))
	for _, path := range matches {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && (made == "" || filepath.Base(path) != filepath.Base(made)) {
			old = append(old, filepath.Base(path))
		}
	}
	slices.Sort(old)
	if len(old) == 0 {
		return nil
	}
	if notes == nil {
		notes = map[string]jsontext.Value{}
	}
	notes["old_archives_noted_at"] = jsontext.Value(`"` + store.Stamp(now) + `"`)
	_ = store.Write(filepath.Join(folder, notesFile), notes)
	return &OldArchives{Count: len(old), Folder: ".factory/archive/", Note: fmt.Sprintf(".factory/archive/ holds %d archive(s) from before (such as %s). "+
		"Cleanup never deletes them. To clear one ticket's: mach cleanup forget <ticket> --confirm; every finished ticket's older than some days: "+
		"mach cleanup forget --older-than <days> --confirm (without --confirm each only lists). This is said once.", len(old), old[0])}
}

// observeDue is whether enough tickets have finished since the last observe pass for another one.
func observeDue(project string, cfg *config.Config) (bool, int) {
	every := cfg.Observe.Every
	if every <= 0 {
		every = config.Default().Observe.Every
	}
	total := 0
	if data, err := os.ReadFile(filepath.Join(archiveFolder(project), RunLog)); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) != "" {
				total++
			}
		}
	}
	var last struct {
		RunsTotal int `json:"runs_total"`
	}
	readLoose(filepath.Join(store.In(project).Factory(), "observations", "last-pass.json"), &last)
	since := total - last.RunsTotal
	return since >= every, since
}

// Names Claude Code's sandbox never lets a command write or delete inside the working folder. A ticket's checkout is
// made without the first two, but Claude Code itself, or an editor, can put any of them there while the ticket is
// worked on, and Git inside the sandbox is then refused when it removes the checkout.
var sandboxNames = []string{".claude", ".mcp.json", ".vscode", ".idea", ".gitmodules", ".gitconfig", ".bashrc", ".bash_profile", ".zshrc", ".zprofile",
	".profile", ".ripgreprc"}

// SandboxNamesIn are the sandbox-protected names a checkout holds, at its top and one folder down.
func SandboxNamesIn(repo string) []string {
	found := []string{}
	tops, err := os.ReadDir(repo)
	if err != nil {
		return found
	}
	for _, top := range tops {
		if slices.Contains(sandboxNames, top.Name()) {
			found = append(found, top.Name())
		} else if top.IsDir() && top.Name() != ".git" {
			inner, _ := os.ReadDir(filepath.Join(repo, top.Name()))
			for _, e := range inner {
				if slices.Contains(sandboxNames, e.Name()) {
					found = append(found, top.Name()+"/"+e.Name())
				}
			}
		}
	}
	return found
}

// Removal is cell.json's "cleanup_removal": Git began removing the checkout and was refused part of the way.
type Removal struct {
	At           string   `json:"at"`
	GitSaid      string   `json:"git_said"`
	SandboxNames []string `json:"sandbox_names"`
}

var notPermittedRE = regexp.MustCompile(`(?i)not permitted`)

// removalRefused records on the ticket that Git began removing its checkout and was refused part of the way (what it
// had already removed now shows as deleted, which a later look could take for someone's changes), and says it in full:
// what Git said, that nothing is lost, what the sandbox protects there, and the one command that finishes it (0.37.1).
func removalRefused(c *cell, t *work.Ticket, gitSaid, kept string, now time.Time) error {
	held := SandboxNamesIn(c.repo)
	_, _ = t.Update(func(cell *work.Cell) error {
		return cell.SetExtra("cleanup_removal", Removal{At: store.Stamp(now), GitSaid: gitSaid[:min(600, len(gitSaid))], SandboxNames: held})
	})
	why := ""
	switch {
	case len(held) > 0:
		why = fmt.Sprintf(" The checkout holds %s, which Claude Code's sandbox never lets a command write or delete, so Git cannot remove it from inside the sandbox.",
			strings.Join(held[:min(4, len(held))], ", "))
	case notPermittedRE.MatchString(gitSaid):
		why = " This is what Claude Code's sandbox does to a folder a shell in this session has worked in (a `cd` into the checkout): it protects it " +
			"the way it protects the project's own .claude paths, and then no command inside the sandbox can remove it. Nothing is wrong with the ticket."
	}
	return refusal.New("cell-worktree-not-removed", fmt.Sprintf("Git began removing the ticket's checkout %s and was refused part of the way: %s.%s Nothing is lost: %s "+
		"The files Git had already removed there show as deleted in that checkout, and the commit still holds each of them.",
		c.repo, or(gitSaid, "it gave no reason"), why, kept)).
		Then(fmt.Sprintf(`To finish, remove the checkout from a terminal outside Claude Code: git -C "%s" worktree remove --force "%s". Then run cleanup again, `+
			"and it finishes from here. To keep this from happening, never `cd` into a ticket's checkout: use an absolute path or git -C.", c.project, c.repo))
}
