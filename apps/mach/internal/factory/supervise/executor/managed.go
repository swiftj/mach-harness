package executor

import (
	"encoding/json/v2"
	"os"
)

// SideloadKey is the managed setting that switches off Claude Code's --plugin-dir, which every Factory execution uses to
// load MACH.
const SideloadKey = "disableSideloadFlags"

// ManagedSettingsEnv names the one managed settings file to read instead of the computer's own (tests name their own).
const ManagedSettingsEnv = "MACH_MANAGED_SETTINGS"

// ManagedSettingsFiles are the files Claude Code reads an organization's managed settings from on this computer.
// 0.38.1: doctor.MANAGED_SETTINGS.
func ManagedSettingsFiles() []string {
	return []string{"/Library/Application Support/ClaudeCode/managed-settings.json", "/etc/claude-code/managed-settings.json"}
}

// SideloadSwitchedOff is the one reading of the organization's managed settings, for the doctor, pull's hand-over and
// the supervisor: the file that switches off --plugin-dir ("" when none does), and every file that could be read. The
// file MACH_MANAGED_SETTINGS names is read instead of files when it is set. Reads files only.
// 0.38.1: doctor.sideload_switched_off.
func SideloadSwitchedOff(getenv func(string) string, files []string) (string, []string) {
	if getenv != nil {
		if named := getenv(ManagedSettingsEnv); named != "" {
			files = []string{named}
		}
	}
	read := []string{}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var settings any
		if json.Unmarshal(data, &settings) != nil {
			continue
		}
		read = append(read, path)
		if m, ok := settings.(map[string]any); ok && truthy(m[SideloadKey]) {
			return path, read
		}
	}
	return "", read
}

// truthy is whether a JSON value says yes as 0.38.1 read it (Python's truth): not absent, null, false, 0, "", [] or {}.
func truthy(x any) bool {
	switch t := x.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}
