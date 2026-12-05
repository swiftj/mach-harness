package supervise

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 0.38.1's tests/test_security_exception.py::UnattendedTest: no unattended path can reach a person's security exception. The
// review station refuses it inside an execution (internal/station/review TestWhenAnExceptionMayBeRecorded); here, the
// parts that drive unattended work (the belt's workflow, the belt, the supervisor and its executor and monitoring,
// intake and pickup) never call it or prescribe it.
func TestTheBeltAndTheSupervisorNeverNameIt(t *testing.T) {
	named := regexp.MustCompile(`['"]except['"]|\bexcept <ticket>|\bexcept [A-Z]+-\d|\.Except\(|ExceptionState\(`)
	files := []string{filepath.Join("..", "..", "..", "..", "..", "workflows", "belt.js")}
	for _, dir := range []string{".", "../belt", "../intake", "../pickup"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				files = append(files, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if strings.Contains(text, "security_exception") || named.MatchString(text) {
			t.Errorf("%s names the security exception", path)
		}
	}
}
