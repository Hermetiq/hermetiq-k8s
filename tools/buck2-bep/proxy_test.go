package main

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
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

func TestServiceFilesStartTheProxyOnDemand(t *testing.T) {
	t.Parallel()
	data := serviceData{Exe: "/opt/buck2-bep", Dir: "/home/u/.config/buck2-bep/proxy", Name: "buck2-bep-proxy", Log: "/home/u/.config/buck2-bep/proxy/proxy.log", Listen: "127.0.0.1:8981", Host: "127.0.0.1", Port: "8981"}
	render := func(goos string) map[string]string {
		home := t.TempDir()
		files, _, err := serviceFiles(goos, home, data)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for path, tmpl := range files {
			if err := writeService(path, tmpl, data); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out[filepath.Base(path)] = string(b)
		}
		return out
	}

	linux := render("linux")
	socket, service := linux["buck2-bep-proxy.socket"], linux["buck2-bep-proxy.service"]
	for _, want := range []string{"ListenStream=127.0.0.1:8981", "WantedBy=sockets.target"} {
		if !strings.Contains(socket, want) {
			t.Errorf("socket unit lacks %q:\n%s", want, socket)
		}
	}
	if !strings.Contains(service, "Requires=buck2-bep-proxy.socket") || strings.Contains(service, "[Install]") {
		t.Errorf("the service should start only through its socket:\n%s", service)
	}

	plist := render("darwin")["dev.hermetiq.buck2-bep-proxy.plist"]
	for _, want := range []string{"<string>dev.hermetiq.buck2-bep-proxy</string>", "<key>SockServiceName</key><string>8981</string>", "<key>Wait</key><true/>", "<string>--log=/home/u/.config/buck2-bep/proxy/proxy.log</string>"} {
		if !strings.Contains(plist, want) {
			t.Errorf("launchd agent lacks %q:\n%s", want, plist)
		}
	}
	if strings.Contains(plist, "RunAtLoad") || strings.Contains(plist, "KeepAlive") {
		t.Errorf("launchd agent starts the proxy at login:\n%s", plist)
	}
	if err := xml.Unmarshal([]byte(plist), new(struct{})); err != nil {
		t.Errorf("launchd agent isn't well-formed XML: %v", err)
	}
}
