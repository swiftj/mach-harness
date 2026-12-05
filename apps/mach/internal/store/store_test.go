package store

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type sub struct {
	By   string `json:"by"`
	Rest Rest   `json:"-"`
}

type ticket struct {
	ID    string `json:"id"`
	Stage string `json:"stage"`
	Sub   []sub  `json:"sub"`
	Rest  Rest   `json:"-"`
}

func TestARecordKeepsWhatItDoesNotKnow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "cell.json")
	if err := WriteFile(path, []byte(`{"id": "14", "stage": "built", "parkings": [{"by": "Dana"}], "risk": "High", "sub": [{"by": "Sam", "why": "later"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var c ticket
	if err := Read(path, &c); err != nil {
		t.Fatal(err)
	}
	c.Stage = "verified"
	if err := Write(path, c); err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(path)
	for _, want := range []string{`"stage": "verified"`, `"risk": "High"`, `"by": "Dana"`, `"why": "later"`} {
		if !strings.Contains(string(text), want) {
			t.Errorf("%s is missing from\n%s", want, text)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*")); len(left) != 0 {
		t.Errorf("temporary files were left: %v", left)
	}
}

func TestMissingAndBroken(t *testing.T) {
	dir := t.TempDir()
	var c ticket
	if err := Read(filepath.Join(dir, "none.json"), &c); !Missing(err) {
		t.Fatalf("a missing record: %v", err)
	}
	if found, err := ReadOr(filepath.Join(dir, "none.json"), &c); found || err != nil {
		t.Fatal(found, err)
	}
	_ = os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{"), 0o644)
	if err := Read(filepath.Join(dir, "bad.json"), &c); err == nil || Missing(err) || !strings.Contains(err.Error(), "bad.json") {
		t.Fatalf("a broken record must be an error naming the file: %v", err)
	}
}

func TestStamp(t *testing.T) {
	at := time.Date(2026, 12, 4, 9, 15, 2, 999, time.FixedZone("x", 3600))
	if got := Stamp(at); got != "2026-12-04T08:15:02+00:00" {
		t.Fatal(got)
	}
	for _, s := range []string{"2026-12-04T08:15:02+00:00", "2026-12-04T08:15:02Z", "2026-12-04T08:15:02.123456+00:00", "2026-12-04T08:15:02"} {
		if got, ok := Time(s); !ok || got.Unix() != at.Unix() {
			t.Errorf("%s read as %v %v", s, got, ok)
		}
	}
	if _, ok := Time(""); ok {
		t.Error("an empty stamp was read as a time")
	}
}

func TestEventsSkipATornLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	for i := 0; i < 3; i++ {
		if err := Append(path, map[string]int{"seq": i}); err != nil {
			t.Fatal(err)
		}
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString(`{"seq": 3, "da`)
	f.Close()
	events, torn, err := Events[map[string]int](path)
	if err != nil || len(events) != 3 || torn != 1 || events[2]["seq"] != 2 {
		t.Fatal(events, torn, err)
	}
	if events, _, err := Events[map[string]int](path + ".none"); err != nil || events != nil {
		t.Fatal(events, err)
	}
}

func TestUpdateLosesNoChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "count.json")
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var c counter
			if err := Update(path, &c, func(c *counter) error { c.N++; return nil }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var c counter
	if err := Read(path, &c); err != nil || c.N != 40 {
		t.Fatal(c, err)
	}
}

func TestTryLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	unlock, held, err := TryLock(path)
	if err != nil || held {
		t.Fatal(held, err)
	}
	if _, held, _ := TryLock(path); !held {
		t.Fatal("a held lock was taken twice")
	}
	unlock()
	if unlock, held, _ := TryLock(path); held {
		t.Fatal("a released lock is still held")
	} else {
		unlock()
	}
}

type counter struct {
	N int `json:"n"`
}
