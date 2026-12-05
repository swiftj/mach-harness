package adr

import (
	"fmt"
	"slices"
	"strings"
)

// Selection is what decides which ADRs apply to a ticket.
type Selection struct {
	Files       []string // the files the plan changes
	AppType     string   // the app type the plan states; "" when not known
	Topics      []string // the words of the spec and the plan (TicketTopics)
	Named       []string // ADR IDs the plan names
	BindingOnly bool     // leave out ADRs that do not bind (the usual case)
}

// Select is the ADRs that apply, each a copy with Because: the applies-to items that matched (and "named in the
// plan").
func Select(records []*Record, s Selection) []*Record {
	chosen := []*Record{}
	for _, r := range records {
		if s.BindingOnly && !r.Binding {
			continue
		}
		var because []string
		for _, item := range r.AppliesTo {
			kind, value, _ := strings.Cut(item, ":")
			switch {
			case item == "all":
				because = append(because, "all")
			case kind == "app" && s.AppType != "" && value == s.AppType:
				because = append(because, item)
			case kind == "topic" && slices.Contains(s.Topics, value):
				because = append(because, item)
			case kind == "path":
				var matched []string
				for _, name := range s.Files {
					if GlobMatch(value, name) {
						matched = append(matched, name)
					}
				}
				switch {
				case len(matched) == 1:
					because = append(because, fmt.Sprintf("%s (%s)", item, matched[0]))
				case len(matched) > 1:
					because = append(because, fmt.Sprintf("%s (%s and %d more)", item, matched[0], len(matched)-1))
				}
			}
		}
		if r.ID != nil && slices.Contains(s.Named, *r.ID) {
			because = append(because, "named in the plan")
		}
		if len(because) > 0 {
			c := *r
			c.Because = because
			chosen = append(chosen, &c)
		}
	}
	return chosen
}

// PathMatches are the files one ADR's path globs match.
func PathMatches(r *Record, files []string) []string {
	var globs, matched []string
	for _, item := range r.AppliesTo {
		if glob, ok := strings.CutPrefix(item, "path:"); ok {
			globs = append(globs, glob)
		}
	}
	for _, name := range files {
		if slices.ContainsFunc(globs, func(g string) bool { return GlobMatch(g, name) }) {
			matched = append(matched, name)
		}
	}
	return matched
}

// Governing is an accepted ADR whose path rules match files a spec names.
type Governing struct {
	ADR   string   `json:"adr"`
	Title string   `json:"title"`
	Files []string `json:"files"`
}

// GoverningNamed are the accepted ADRs whose path rules match a file the spec's text names, so the question is asked
// while the spec is written and not found by a planning run. An ADR the ticket already has an exception to is left
// out.
func GoverningNamed(records []*Record, text string, excepted []string) []Governing {
	names := NamedFiles(text)
	hits := []Governing{}
	for _, r := range records {
		if !r.Binding || slices.Contains(excepted, r.IDText()) {
			continue
		}
		if files := PathMatches(r, names); len(files) > 0 {
			if len(files) > 10 {
				files = files[:10]
			}
			hits = append(hits, Governing{ADR: r.IDText(), Title: Bounded(r.TitleText(), 200), Files: files})
		}
	}
	return hits
}

// Shown is the ADRs with their bounded text for a model, at most limit with text; the rest are listed with their file
// to read.
func Shown(records []*Record, limit int) []*Record {
	out := make([]*Record, 0, len(records))
	for i, r := range records {
		c := *r
		if i < limit {
			c.ShownText = ptr(Bounded(r.Text, TextLimit))
		} else {
			c.ShownText, c.Read = nil, "Too many to show here: read this ADR's file."
		}
		out = append(out, &c)
	}
	return out
}

// Need is one published technical need, as the ADR rules read it.
type Need struct {
	NeedID   string `json:"need_id"`
	Revision int    `json:"revision"`
	Status   string `json:"status"`
}

// ServesFlag is an ADR serving a technical need at another revision than the published one, or a need now retired
// or missing.
type ServesFlag struct {
	ID                *string `json:"id"`
	File              string  `json:"file"`
	Status            string  `json:"status"`
	NeedID            string  `json:"need_id"`
	ServedRevision    int     `json:"served_revision"`
	PublishedRevision *int    `json:"published_revision"`
	Change            string  `json:"change"` // "missing", "retired", "older-revision" or "unknown-revision"
	Say               string  `json:"say"`
}

// ServesFlags are the accepted and proposed ADRs that serve a need at another revision than the published one, or a
// need now retired or missing. needs is every published need; nil when the published file cannot be read, so nothing
// is judged. A flag says so in a sentence; nothing is blocked, reopened or restarted.
func ServesFlags(records []*Record, needs []Need) []ServesFlag {
	if needs == nil {
		return nil
	}
	published := map[string]Need{}
	for _, n := range needs {
		published[n.NeedID] = n
	}
	flags := []ServesFlag{}
	for _, r := range records {
		if status := r.StatusText(); status != "accepted" && status != "proposed" {
			continue
		}
		ident := r.IDText()
		if ident == "" {
			ident = r.File
		}
		for _, served := range r.Serves {
			said := fmt.Sprintf("%s serves %s at revision %d", ident, served.NeedID, served.Revision)
			need, ok := published[served.NeedID]
			var change, text string
			switch {
			case !ok:
				change, text = "missing", said+", which the published technical needs do not have."
			case need.Status == "retired":
				change, text = "retired", said+", which the product manager has retired."
			case need.Revision != served.Revision:
				change = "unknown-revision"
				if served.Revision < need.Revision {
					change = "older-revision"
				}
				text = fmt.Sprintf("%s; the published need is at revision %d.", said, need.Revision)
			default:
				continue
			}
			f := ServesFlag{ID: r.ID, File: r.File, Status: r.StatusText(), NeedID: served.NeedID, ServedRevision: served.Revision, Change: change,
				Say: text + " An engineer reads the need and supersedes the ADR if the change matters; nothing is reopened or blocked."}
			if ok {
				f.PublishedRevision = ptr(need.Revision)
			}
			flags = append(flags, f)
		}
	}
	return flags
}
