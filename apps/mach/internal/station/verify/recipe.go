package verify

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mach/internal/proc"
)

// verify.run, the recipe MACH starts the app with (0.38.1 app_run.py):
//
//	"verify": {"run": {"start": "npm run dev -- --port {port}", "ready": "http://127.0.0.1:{port}/",
//	                   "stop": "docker compose down", "env": {"APP_ENV": "test"}, "seed": "...", "base_url": "...",
//	                   "detached": true, "timeout": 120}}
//
// ready is an address that answers ({"url"}), a port that opens ({"port"}) or a line the app prints ({"log"}), or the
// same as a plain string or number. {port} anywhere makes MACH pick a free port for each start. Only this machine.

const (
	readyTimeout = 120
	portToken    = "{port}"
)

var (
	secretNameRE = regexp.MustCompile(`(?i)(TOKEN|SECRET|PASSWORD|PASSWD|PRIVATE|API_?KEY|CREDENTIAL)`)
	killGroupRE  = regexp.MustCompile(`(?i)^\s*kill( the)? process group\s*$`)
	httpRE       = regexp.MustCompile(`(?i)^https?://`)
)

// Port is a ready port: a number, or {port} for one MACH picks.
type Port struct {
	N     int
	Token bool
}

func (p Port) MarshalJSON() ([]byte, error) {
	if p.Token {
		return json.Marshal(portToken)
	}
	return json.Marshal(p.N)
}

func (p *Port) UnmarshalJSON(data []byte) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	switch x := v.(type) {
	case float64:
		p.N = int(x)
	case string:
		if strings.TrimSpace(x) == portToken {
			p.Token = true
			return nil
		}
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil {
			return errors.New("not a port")
		}
		p.N = n
	default:
		return errors.New("not a port")
	}
	return nil
}

// Ready is how MACH knows the app is ready.
type Ready struct {
	URL  string `json:"url,omitzero"`
	Port *Port  `json:"port,omitzero"`
	Log  string `json:"log,omitzero"`
}

// Recipe is verify.run checked and in one shape.
type Recipe struct {
	Start    string            `json:"start"`
	Ready    Ready             `json:"ready"`
	Stop     string            `json:"stop,omitzero"`
	Seed     string            `json:"seed,omitzero"`
	Env      map[string]string `json:"env,omitzero"`
	BaseURL  string            `json:"base_url,omitzero"`
	Detached bool              `json:"detached,omitzero"`
	Timeout  int               `json:"timeout"`
}

// RecipeError is a recipe that cannot be used as written; the message says what to change.
type RecipeError struct{ Message string }

func (e *RecipeError) Error() string { return e.Message }

func recipeErr(format string, args ...any) error {
	return &RecipeError{Message: fmt.Sprintf(format, args...)}
}

// normalise reads a recipe as the project wrote it (0.38.1 app_run.normalise).
func normalise(raw jsontext.Value) (*Recipe, error) {
	var m map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, recipeErr("verify.run must be an object with at least 'start' and 'ready'.")
	}
	start, _ := m["start"].(string)
	if strings.TrimSpace(start) == "" {
		return nil, recipeErr("verify.run needs 'start': the command that starts the app.")
	}
	if _, err := proc.Split(start); err != nil {
		return nil, recipeErr("verify.run 'start' cannot be read as a command: %v.", err)
	}
	r := &Recipe{Start: strings.TrimSpace(start)}
	readyMap := map[string]any{}
	switch x := m["ready"].(type) {
	case float64:
		readyMap["port"] = x
	case string:
		text := strings.TrimSpace(x)
		switch {
		case httpRE.MatchString(text):
			readyMap["url"] = text
		case isDigits(text):
			n, _ := strconv.Atoi(text)
			readyMap["port"] = float64(n)
		case text == portToken:
			readyMap["port"] = portToken
		default:
			readyMap["log"] = text
		}
	case map[string]any:
		readyMap = x
	}
	_, hasURL := readyMap["url"]
	_, hasPort := readyMap["port"]
	_, hasLog := readyMap["log"]
	if !hasURL && !hasPort && !hasLog {
		return nil, recipeErr("verify.run needs 'ready': an address to answer (url), a port to open (port) or a line the app prints (log).")
	}
	if u, ok := readyMap["url"].(string); ok && strings.TrimSpace(u) != "" {
		u = strings.TrimSpace(u)
		if !isLocal(u) {
			return nil, recipeErr("verify.run 'ready' address %s is not on this machine. MACH runs the app on localhost only.", u)
		}
		r.Ready.URL = u
	}
	if p, ok := readyMap["port"]; ok && p != nil {
		switch x := p.(type) {
		case string:
			if strings.TrimSpace(x) == portToken {
				r.Ready.Port = &Port{Token: true}
			} else if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				r.Ready.Port = &Port{N: n}
			} else {
				return nil, recipeErr("verify.run 'ready' port must be a number, or %s for one MACH picks.", portToken)
			}
		case float64:
			r.Ready.Port = &Port{N: int(x)}
		default:
			return nil, recipeErr("verify.run 'ready' port must be a number, or %s for one MACH picks.", portToken)
		}
		if !r.Ready.Port.Token && (r.Ready.Port.N < 1 || r.Ready.Port.N > 65535) {
			return nil, recipeErr("verify.run 'ready' port must be from 1 to 65535.")
		}
	}
	if l, ok := readyMap["log"].(string); ok && l != "" {
		r.Ready.Log = l
	}
	if s, ok := m["stop"].(string); ok && strings.TrimSpace(s) != "" && !killGroupRE.MatchString(s) {
		r.Stop = strings.TrimSpace(s)
	}
	if s, ok := m["seed"].(string); ok && strings.TrimSpace(s) != "" {
		r.Seed = strings.TrimSpace(s)
	}
	if env, ok := m["env"]; ok && env != nil {
		obj, ok := env.(map[string]any)
		if !ok {
			return nil, recipeErr("verify.run 'env' must map names to plain values.")
		}
		r.Env = map[string]string{}
		for k, v := range obj {
			text, ok := plainValue(v)
			if !ok {
				return nil, recipeErr("verify.run 'env' must map names to plain values.")
			}
			r.Env[k] = text
		}
	}
	base, _ := m["base_url"].(string)
	if base == "" {
		base = baseFrom(r.Ready)
	}
	if base != "" {
		if !isLocal(base) {
			return nil, recipeErr("verify.run 'base_url' %s is not on this machine. MACH runs the app on localhost only.", base)
		}
		r.BaseURL = strings.TrimRight(base, "/")
	}
	if d, ok := m["detached"].(bool); ok && d {
		r.Detached = true
	}
	r.Timeout = readyTimeout
	if t, ok := m["timeout"].(float64); ok && t >= 1 && t <= 1800 {
		r.Timeout = int(t)
	}
	return r, nil
}

// plainValue is a string or a number as the app's environment holds it.
func plainValue(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10), true
		}
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return "", false
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// isLocal reports whether an address is on this machine.
func isLocal(address string) bool {
	u, err := url.Parse(strings.ReplaceAll(address, portToken, "1")) // {port} is filled in at each start

	if err != nil {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func baseFrom(r Ready) string {
	if r.URL != "" { // scheme and host, read by hand: {port} is not a port url.Parse accepts
		scheme, rest, ok := strings.Cut(r.URL, "://")
		if ok {
			host, _, _ := strings.Cut(rest, "/")
			host, _, _ = strings.Cut(host, "?")
			return scheme + "://" + host
		}
	}
	if r.Port != nil {
		return "http://127.0.0.1:" + r.Port.String()
	}
	return ""
}

func (p Port) String() string {
	if p.Token {
		return portToken
	}
	return strconv.Itoa(p.N)
}

// likelyStop is the command that most likely stops what a background start started, when the start's form says it.
func likelyStop(start string) string {
	for _, pair := range [][2]string{{`\bdocker compose\b(.*?)\bup\b`, "docker compose%s down"}, {`\bdocker-compose\b(.*?)\bup\b`, "docker-compose%s down"},
		{`\bpodman compose\b(.*?)\bup\b`, "podman compose%s down"}} {
		if m := regexp.MustCompile(pair[0]).FindStringSubmatch(start); m != nil {
			files := strings.Join(regexp.MustCompile(`(?:-f|--file|-p|--project-name)\s+\S+`).FindAllString(m[1], -1), " ")
			if files != "" {
				files = " " + files
			}
			return fmt.Sprintf(pair[1], files)
		}
	}
	if m := regexp.MustCompile(`\bdocker run\b.*?--name[ =](\S+)`).FindStringSubmatch(start); m != nil {
		return "docker rm -f " + m[1]
	}
	return ""
}

// secretNames are the names that look like they hold a secret. A recipe is kept in the project's settings, so it
// holds none.
func secretNames(env map[string]string) []string {
	var out []string
	for name := range env {
		if secretNameRE.MatchString(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// describe is the recipe in a sentence.
func describe(r *Recipe) string {
	how := ""
	switch {
	case r.Ready.URL != "":
		how = r.Ready.URL + " answers"
	case r.Ready.Port != nil:
		how = "port " + r.Ready.Port.String() + " opens"
	default:
		how = "it prints '" + r.Ready.Log + "'"
	}
	s := "MACH starts the app with '" + r.Start + "'"
	if r.Detached {
		s += " (in the background)"
	}
	s += fmt.Sprintf(", waits up to %d seconds until %s", r.Timeout, how)
	if r.Seed != "" {
		s += ", seeds it with '" + r.Seed + "'"
	}
	if r.Stop != "" {
		return s + ", and stops it with '" + r.Stop + "' and by ending its process group."
	}
	return s + ", and stops it by ending its process group."
}

// filled is the recipe with {port} replaced by port everywhere it is written.
func (r *Recipe) filled(port int) *Recipe {
	p := strconv.Itoa(port)
	out := *r
	rep := func(s string) string { return strings.ReplaceAll(s, portToken, p) }
	out.Start, out.Stop, out.Seed, out.BaseURL = rep(r.Start), rep(r.Stop), rep(r.Seed), rep(r.BaseURL)
	out.Ready = Ready{URL: rep(r.Ready.URL), Log: rep(r.Ready.Log)}
	if r.Ready.Port != nil {
		if r.Ready.Port.Token {
			out.Ready.Port = &Port{N: port}
		} else {
			out.Ready.Port = &Port{N: r.Ready.Port.N}
		}
	}
	if r.Env != nil {
		out.Env = map[string]string{}
		for k, v := range r.Env {
			out.Env[k] = rep(v)
		}
	}
	return &out
}

// hasToken reports whether the recipe leaves the port to MACH.
func (r *Recipe) hasToken() bool {
	data, _ := json.Marshal(r)
	return strings.Contains(string(data), portToken)
}
