package main

import "testing"

func TestSchedulerConnection(t *testing.T) {
	const address = "scheduler.buildbarn.svc:8984"
	for _, tc := range []struct {
		name, address, tlsDir string
		wantErr               bool
	}{
		{"disabled", "", "", false},
		{"plaintext", address, "", false},
		{"bad port", "scheduler:70000", "", true},
		{"no host", ":8984", "", true},
		{"missing client credentials", address, t.TempDir(), true},
		{"missing address", "", t.TempDir(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := schedulerConnection(tc.address, tc.tlsDir)
			if conn != nil {
				defer func() { _ = conn.Close() }()
			}
			if (err != nil) != tc.wantErr || (conn != nil) != (!tc.wantErr && tc.address != "") {
				t.Fatalf("connection = %v, error = %v", conn, err)
			}
		})
	}
}
