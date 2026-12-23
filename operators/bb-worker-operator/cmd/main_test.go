/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCacheOptionsForWatchNamespace(t *testing.T) {
	t.Run("empty namespace watches the cluster", func(t *testing.T) {
		options, err := cacheOptionsForWatchNamespace("")
		if err != nil {
			t.Fatalf("cacheOptionsForWatchNamespace() error = %v", err)
		}
		if options.DefaultNamespaces != nil {
			t.Fatalf("DefaultNamespaces = %#v, want nil", options.DefaultNamespaces)
		}
	})

	t.Run("namespace restricts the cache", func(t *testing.T) {
		const namespace = "bb-worker-operator-system"
		options, err := cacheOptionsForWatchNamespace(namespace)
		if err != nil {
			t.Fatalf("cacheOptionsForWatchNamespace() error = %v", err)
		}
		if len(options.DefaultNamespaces) != 1 {
			t.Fatalf("len(DefaultNamespaces) = %d, want 1", len(options.DefaultNamespaces))
		}
		if _, ok := options.DefaultNamespaces[namespace]; !ok {
			t.Fatalf("DefaultNamespaces = %#v, want key %q", options.DefaultNamespaces, namespace)
		}
	})

	t.Run("invalid namespace is rejected", func(t *testing.T) {
		if _, err := cacheOptionsForWatchNamespace("Not A Namespace"); err == nil {
			t.Fatal("cacheOptionsForWatchNamespace() error = nil, want validation error")
		}
	})
}

func TestEnvDefault(t *testing.T) {
	const key = "BB_WORKER_TEST_ENV_DEFAULT"
	t.Setenv(key, "")
	if got := envDefault(key, "fallback"); got != "fallback" {
		t.Fatalf("envDefault() = %q, want %q", got, "fallback")
	}

	t.Setenv(key, "custom")
	if got := envDefault(key, "fallback"); got != "custom" {
		t.Fatalf("envDefault() = %q, want %q", got, "custom")
	}
}

func TestEnvBool(t *testing.T) {
	const key = "BB_WORKER_TEST_ENV_BOOL"
	t.Setenv(key, "")
	if got := envBool(key, true); !got {
		t.Fatalf("envBool(empty, true) = %v, want true", got)
	}
	if got := envBool(key, false); got {
		t.Fatalf("envBool(empty, false) = %v, want false", got)
	}

	t.Setenv(key, "true")
	if got := envBool(key, false); !got {
		t.Fatalf("envBool(true, false) = %v, want true", got)
	}

	t.Setenv(key, "0")
	if got := envBool(key, true); got {
		t.Fatalf("envBool(0, true) = %v, want false", got)
	}

	t.Setenv(key, "not-a-bool")
	if got := envBool(key, true); !got {
		t.Fatalf("envBool(invalid, true) = %v, want fallback true", got)
	}
}

func TestSplitList(t *testing.T) {
	if got := splitList(""); got != nil {
		t.Fatalf("splitList(\"\") = %#v, want nil", got)
	}
	if got, want := splitList(" a, ,b ,,* "), []string{"a", "b", "*"}; !slices.Equal(got, want) {
		t.Fatalf("splitList() = %#v, want %#v", got, want)
	}
}

const (
	testOperatorNamespace = "hermetiq"
	testOperatorSA        = "bb-worker-operator"
)

func TestServiceAccountFromToken(t *testing.T) {
	writeToken := func(t *testing.T, payload string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "token")
		token := "e30." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig\n"
		if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	path := writeToken(t, `{"sub":"system:serviceaccount:hermetiq:bb-worker-operator"}`)
	namespace, name, ok := serviceAccountFromToken(path)
	if !ok || namespace != testOperatorNamespace || name != testOperatorSA {
		t.Fatalf("serviceAccountFromToken() = %q, %q, %v", namespace, name, ok)
	}

	for _, payload := range []string{`{"sub":"user@example.com"}`, `{}`, `not json`} {
		if _, _, ok := serviceAccountFromToken(writeToken(t, payload)); ok {
			t.Errorf("serviceAccountFromToken(%s) ok = true, want false", payload)
		}
	}
	if _, _, ok := serviceAccountFromToken(filepath.Join(t.TempDir(), "missing")); ok {
		t.Error("serviceAccountFromToken(missing) ok = true, want false")
	}
}

func TestNewSpecPolicy(t *testing.T) {
	writeToken := func(t *testing.T, payload string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "token")
		token := "e30." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig\n"
		if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	policy, err := newSpecPolicy(testOperatorSA, testOperatorNamespace, "builder, *", true,
		"/mnt/stateful_partition/kube-ephemeral-ssd/", "shared-prom")
	if err != nil {
		t.Fatalf("newSpecPolicy() error = %v", err)
	}
	if policy.OperatorServiceAccount != testOperatorSA || policy.OperatorNamespace != testOperatorNamespace ||
		!slices.Equal(policy.AllowedServiceAccounts, []string{"builder", "*"}) || !policy.AllowPrivilegedExtraContainers ||
		!slices.Equal(policy.AllowedHostPathPrefixes, []string{"/mnt/stateful_partition/kube-ephemeral-ssd/"}) ||
		!slices.Equal(policy.AllowedClusterTriggerAuthentications, []string{"shared-prom"}) {
		t.Fatalf("newSpecPolicy() = %#v", policy)
	}

	tokenPath := writeToken(t, `{"sub":"system:serviceaccount:hermetiq:bb-worker-operator"}`)

	t.Run("falls back to mounted token when operator identity is unset", func(t *testing.T) {
		got, err := newSpecPolicyFromToken("", "", "", false, "", "", tokenPath)
		if err != nil {
			t.Fatalf("newSpecPolicyFromToken() error = %v", err)
		}
		if got.OperatorServiceAccount != testOperatorSA || got.OperatorNamespace != testOperatorNamespace {
			t.Fatalf("got (%q, %q), want (%q, %q)",
				got.OperatorServiceAccount, got.OperatorNamespace, testOperatorSA, testOperatorNamespace)
		}
	})

	t.Run("fills missing operator namespace from matching mounted token", func(t *testing.T) {
		got, err := newSpecPolicyFromToken(" "+testOperatorSA+" ", " ", "", false, "", "", tokenPath)
		if err != nil {
			t.Fatalf("newSpecPolicyFromToken() error = %v", err)
		}
		if got.OperatorServiceAccount != testOperatorSA || got.OperatorNamespace != testOperatorNamespace {
			t.Fatalf("got (%q, %q), want (%q, %q)",
				got.OperatorServiceAccount, got.OperatorNamespace, testOperatorSA, testOperatorNamespace)
		}
	})

	t.Run("keeps empty namespace when explicit operator ServiceAccount differs from token", func(t *testing.T) {
		got, err := newSpecPolicyFromToken("custom-operator", "", "", false, "", "", tokenPath)
		if err != nil {
			t.Fatalf("newSpecPolicyFromToken() error = %v", err)
		}
		if got.OperatorServiceAccount != "custom-operator" || got.OperatorNamespace != "" {
			t.Fatalf("got (%q, %q), want (\"custom-operator\", \"\")",
				got.OperatorServiceAccount, got.OperatorNamespace)
		}
	})

	if _, err := newSpecPolicy("op", "ns", "", false, "mnt/ssd", ""); err == nil {
		t.Fatal("newSpecPolicy() accepted a relative hostPath prefix")
	}
	if _, err := newSpecPolicy("op", "ns", "", false, "/mnt/ssd/../etc", ""); err == nil {
		t.Fatal("newSpecPolicy() accepted a hostPath prefix containing '..'")
	}
}
