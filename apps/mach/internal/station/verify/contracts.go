package verify

import (
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mach/internal/proc"
)

// checkContracts checks that each contract the plan listed exists and is well formed, compiling it where a tool is
// at hand, and writes contract-check.log.
func (v *vt) checkContracts(ctx context.Context) Contracts {
	var lines []string
	valid := true
	contracts := v.cell.Contracts
	if contracts == nil {
		contracts = []string{}
	}
	for _, name := range contracts {
		path := filepath.Join(v.work, name)
		data, err := os.ReadFile(path)
		if err != nil || !isFile(path) {
			valid = false
			lines = append(lines, "FAIL "+name+": missing from the ticket's folder.")
			continue
		}
		text := string(data)
		switch {
		case strings.TrimSpace(text) == "":
			valid = false
			lines = append(lines, "FAIL "+name+": empty.")
		case strings.HasSuffix(name, ".json"):
			if probe := jsontext.Value(append([]byte(nil), data...)); probe.Compact() != nil {
				valid = false
				lines = append(lines, "FAIL "+name+": not valid JSON.")
			} else {
				lines = append(lines, "ok   "+name+": valid JSON.")
			}
		case strings.HasSuffix(name, ".proto") && v.n.System.which("protoc") != "":
			res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"protoc", "--proto_path=" + v.work, "--descriptor_set_out=" + os.DevNull, name},
				Dir: v.work, Timeout: 2 * time.Minute})
			if err == nil && res.Code == 0 {
				lines = append(lines, "ok   "+name+": protoc compiled it")
			} else {
				valid = false
				lines = append(lines, "FAIL "+name+": protoc rejected it: "+cut(strings.TrimSpace(res.Stderr), 400))
			}
		case strings.HasSuffix(name, ".py") && v.n.System.which("python3") != "":
			// Compiled with the project's Python, without writing byte code into the checkout.
			res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"python3", "-B", "-c",
				"import sys; compile(open(sys.argv[1], encoding='utf-8', errors='replace').read(), sys.argv[1], 'exec')", name},
				Dir: v.work, Timeout: time.Minute})
			if err == nil && res.Code == 0 {
				lines = append(lines, "ok   "+name+": compiles.")
			} else {
				valid = false
				said := strings.Split(strings.TrimSpace(res.Stderr), "\n")
				lines = append(lines, "FAIL "+name+": "+said[len(said)-1])
			}
		default:
			lines = append(lines, "ok   "+name+": present (no compiler for this format was available here).")
		}
	}
	if len(contracts) == 0 {
		lines = append(lines, "The plan lists no contract files for this slice.")
	}
	os.WriteFile(v.ev(contractLog), []byte("Contract check at "+v.now()+"\n\n"+strings.Join(lines, "\n")+"\n"), 0o644)
	return Contracts{Valid: valid, Files: contracts, Log: contractLog}
}
