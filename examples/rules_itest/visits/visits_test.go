package main

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
)

func call(t *testing.T, method, url string) counts {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %s", method, url, resp.Status)
	}
	var c counts
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil {
		t.Fatalf("%s %s: decode: %v", method, url, err)
	}
	return c
}

// TestVisits drives the real visits binary, which the service manager started
// after PostgreSQL, its schema task and Redis all became healthy.
func TestVisits(t *testing.T) {
	base := os.Getenv("VISITS_URL")
	if base == "" {
		t.Fatal("VISITS_URL is not set; run this test through :visits_test")
	}
	// Concurrent runs on one worker share its loopback interface; each gets
	// its own ports.
	host, _ := os.Hostname()
	t.Logf("host %s, visits service at %s", host, base)

	for want := int64(1); want <= 3; want++ {
		got := call(t, http.MethodPost, base+"/visits/home")
		if got.Stored != want || got.Cached != want {
			t.Fatalf("visit %d: got %+v, want stored=cached=%d", want, got, want)
		}
	}
	if got := call(t, http.MethodGet, base+"/visits/pricing"); got.Stored != 0 || got.Cached != 0 {
		t.Fatalf("unvisited page: got %+v, want zero counts", got)
	}
}
