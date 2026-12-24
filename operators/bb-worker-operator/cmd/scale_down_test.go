package main

import "testing"

func TestSchedulerConnection(t *testing.T) {
	const metricsBind = ":8443"
	const address = "scheduler.buildbarn.svc:8984"
	for _, tc := range []struct {
		name, address, tlsDir, metrics string
		wantErr                        bool
	}{
		{"disabled", "", "", "0", false},
		{"plaintext", address, "", metricsBind, false},
		{"no metrics", address, "", "0", true},
		{"bad port", "scheduler:70000", "", metricsBind, true},
		{"no host", ":8984", "", metricsBind, true},
		{"missing client credentials", address, t.TempDir(), metricsBind, true},
		{"missing address", "", t.TempDir(), metricsBind, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := schedulerConnection(tc.address, tc.tlsDir, tc.metrics)
			if conn != nil {
				defer func() { _ = conn.Close() }()
			}
			if (err != nil) != tc.wantErr || (conn != nil) != (!tc.wantErr && tc.address != "") {
				t.Fatalf("connection = %v, error = %v", conn, err)
			}
		})
	}
}
