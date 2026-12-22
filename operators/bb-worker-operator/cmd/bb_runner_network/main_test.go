package main

import (
	"slices"
	"strings"
	"testing"
)

func TestParseArgs(t *testing.T) {
	const (
		uidFlag    = "--uid"
		runnerPath = "/bb/bb_runner"
	)
	t.Run("explicit identity and opaque daemon arguments", func(t *testing.T) {
		args := []string{uidFlag, "65534", "--", runnerPath, "--example", "/config/runner.jsonnet"}
		got, err := parseArgs(args)
		if err != nil {
			t.Fatal(err)
		}
		if got.UID != 65534 || !slices.Equal(got.Command, args[3:]) {
			t.Fatalf("parseArgs() = %+v", got)
		}
	})
	for _, args := range [][]string{
		{}, {uidFlag, "0", "--", runnerPath}, {uidFlag, "-1", "--", runnerPath},
		{uidFlag, "4294967295", "--", runnerPath}, {uidFlag, "4294967296", "--", runnerPath},
		{uidFlag, "65534"}, {uidFlag, "65534", "--", "bb_runner"},
	} {
		t.Run("reject "+strings.Join(args, " "), func(t *testing.T) {
			if _, err := parseArgs(args); err == nil {
				t.Fatal("unsafe or incomplete launch was accepted")
			}
		})
	}
}
