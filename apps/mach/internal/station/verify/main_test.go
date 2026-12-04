package verify

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"mach/internal/cli"
	"mach/internal/store"
)

// The test binary is also every program the tests have a driver or a recipe start, so no test needs Python:
//
//	<test binary> standin mach ...            mach, as a driver calls it (the verify commands only)
//	<test binary> standin serve PORT          a small app on 127.0.0.1:PORT (a cart; see serveCart)
//	<test binary> standin wrapper PIDS PORT   an app that runs serve as its child and writes both process IDs
//	<test binary> standin background PID PORT a start that leaves serve running in its own session and ends
//	<test binary> standin stop PID MARK       a stop command: ends that serve and leaves a mark
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "standin" {
		os.Exit(standIn(os.Args[2], os.Args[3:]))
	}
	os.Exit(m.Run())
}

func standIn(role string, args []string) int {
	switch role {
	case "mach":
		root := &cli.Command{Name: "mach", Sub: Commands(Needs{})}
		return cli.Run(context.Background(), root, args, cli.System())
	case "serve":
		port, _ := strconv.Atoi(args[0])
		return serveCart(port)
	}
	return standInApp(role, args)
}

// serveCart is the stand-in app: / links to the cart, GET /cart lists it, POST /cart {"item": N} adds N and answers
// 201, and anything else is 404.
func serveCart(port int) int {
	var mu sync.Mutex
	items := []int{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<h1>Shop</h1><a href="/cart">Cart</a> <a href="/missing">Gone</a>`)
	})
	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			var in struct {
				Item int `json:"item"`
			}
			if json.UnmarshalRead(r.Body, &in) != nil || in.Item == 0 {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error": "say which item"}`)
				return
			}
			items = append(items, in.Item)
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"added": %d, "count": %d}`, in.Item, len(items))
			return
		}
		data, _ := json.Marshal(map[string]any{"items": items, "count": len(items)})
		w.Write(data)
	})
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := http.Serve(l, mux); err != nil {
		return 1
	}
	return 0
}

// machStandIn is a program named mach that runs the test binary as mach, for Needs.System.Self: the station puts its
// folder first on a driver's PATH.
func machStandIn(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mach-bin", "mach")
	if err := store.WriteFile(path, []byte("#!/bin/sh\nexec "+shellQuote(self)+" standin mach \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// testBinary is this test binary, for a recipe that starts one of the stand-in apps.
func testBinary(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return self
}
