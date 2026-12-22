package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUseProxyReportsTheUpstream(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"listen":"127.0.0.1:8981","upstream":"grpcs://bb.example.com:443","credential_helper":"/bin/true"}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	r := remoteConfig{engine: "127.0.0.1:8981", cache: "127.0.0.1:8981", cas: "127.0.0.1:8981", tls: true}
	r.useProxy(filepath.Join(dir, "client.pem"))
	if r.proxy != "127.0.0.1:8981" || r.engine != "bb.example.com:443" || r.cache != r.engine || r.cas != r.engine {
		t.Fatalf("got %+v", r)
	}

	// A Buildbarn on localhost with a client certificate, but no proxy.
	r = remoteConfig{engine: "localhost:8980", cas: "localhost:8980"}
	r.useProxy(filepath.Join(t.TempDir(), "client.pem"))
	if r.proxy != "" || r.engine != "localhost:8980" {
		t.Fatalf("got %+v", r)
	}

	// A remote Buildbarn is never replaced.
	r = remoteConfig{engine: "bb.example.com:443"}
	r.useProxy(filepath.Join(dir, "client.pem"))
	if r.proxy != "" || r.engine != "bb.example.com:443" {
		t.Fatalf("got %+v", r)
	}
}
