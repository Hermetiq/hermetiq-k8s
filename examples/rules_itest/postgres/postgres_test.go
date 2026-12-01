package postgres_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hermetiq/rules-itest-example/internal/fsprobe"
	"github.com/jackc/pgx/v5"
)

func TestSchemaAndQueries(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Fatal("DATABASE_URL is not set; run this test through :postgres_test")
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)

	// The itest_task applied schema.sql to a cluster created for this test,
	// so the table exists and is empty.
	var rows int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM visits").Scan(&rows); err != nil {
		t.Fatalf("count visits: %v", err)
	}
	if rows != 0 {
		t.Fatalf("visits has %d rows, want 0: the cluster is not private to this test", rows)
	}

	for _, page := range []string{"home", "home", "pricing"} {
		if _, err := conn.Exec(ctx, "INSERT INTO visits (page) VALUES ($1)", page); err != nil {
			t.Fatalf("insert %q: %v", page, err)
		}
	}
	var home int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM visits WHERE page = $1", "home").Scan(&home); err != nil {
		t.Fatalf("count home: %v", err)
	}
	if home != 2 {
		t.Fatalf("home visits = %d, want 2", home)
	}

	var version, dataDir string
	if err := conn.QueryRow(ctx, "SELECT version(), current_setting('data_directory')").Scan(&version, &dataDir); err != nil {
		t.Fatalf("server settings: %v", err)
	}
	t.Logf("server: %s", version)

	// Show where the cluster lives compared with TEST_TMPDIR. pg.sh puts the
	// data directory in a private directory outside the FUSE mount.
	for _, d := range []struct{ name, dir string }{
		{"data directory parent", filepath.Dir(dataDir)},
		{"TEST_TMPDIR", os.Getenv("TEST_TMPDIR")},
	} {
		r, err := fsprobe.Probe(d.dir)
		if err != nil {
			t.Fatalf("probe %s: %v", d.name, err)
		}
		t.Logf("%s %s; usable as a PostgreSQL data directory: %t", d.name, r, r.OwnedByMe() && r.Private())
	}
}
