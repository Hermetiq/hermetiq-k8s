package redis_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hermetiq/rules-itest-example/internal/fsprobe"
	"github.com/redis/go-redis/v9"
)

func mustEnv(t *testing.T, key string) string {
	t.Helper()
	v := os.Getenv(key)
	if v == "" {
		t.Fatalf("%s is not set; run this test through :redis_test", key)
	}
	return v
}

// roundTrip checks that the server is a fresh instance owned by this test,
// then writes and reads back a few values.
func roundTrip(ctx context.Context, t *testing.T, rdb *redis.Client) {
	t.Helper()
	if n, err := rdb.DBSize(ctx).Result(); err != nil {
		t.Fatalf("DBSIZE: %v", err)
	} else if n != 0 {
		t.Fatalf("DBSIZE = %d, want 0: the server is not private to this test", n)
	}
	if err := rdb.Set(ctx, "greeting", "hello", 0).Err(); err != nil {
		t.Fatalf("SET: %v", err)
	}
	if got, err := rdb.Get(ctx, "greeting").Result(); err != nil || got != "hello" {
		t.Fatalf("GET = %q, %v; want %q", got, err, "hello")
	}
	for want := int64(1); want <= 3; want++ {
		if got, err := rdb.Incr(ctx, "counter").Result(); err != nil || got != want {
			t.Fatalf("INCR = %d, %v; want %d", got, err, want)
		}
	}
}

func TestRedisOverTCP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rdb := redis.NewClient(&redis.Options{Addr: mustEnv(t, "REDIS_ADDR")})
	defer rdb.Close()
	roundTrip(ctx, t, rdb)
}

func TestRedisOverUnixSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tmpdir := mustEnv(t, "TEST_TMPDIR")
	report, err := fsprobe.Probe(tmpdir)
	if err != nil {
		t.Fatalf("probe TEST_TMPDIR: %v", err)
	}
	t.Logf("TEST_TMPDIR %s", report)

	socket := mustEnv(t, "REDIS_SOCKET")
	fi, err := os.Stat(socket)
	if err != nil {
		t.Fatalf("stat %s: %v", socket, err)
	}
	if fi.Mode()&os.ModeSocket == 0 {
		t.Fatalf("%s has mode %v, want a socket", socket, fi.Mode())
	}

	rdb := redis.NewClient(&redis.Options{Network: "unix", Addr: socket})
	defer rdb.Close()
	roundTrip(ctx, t, rdb)

	// The append-only file lives next to the socket. Rewriting it creates a
	// new file, fsyncs it and renames it over the manifest.
	if err := rdb.BgRewriteAOF(ctx).Err(); err != nil {
		t.Fatalf("BGREWRITEAOF: %v", err)
	}
	for {
		info, err := rdb.InfoMap(ctx, "persistence").Result()
		if err != nil {
			t.Fatalf("INFO persistence: %v", err)
		}
		p := info["Persistence"]
		if p["aof_rewrite_in_progress"] == "0" && p["aof_rewrite_scheduled"] == "0" {
			if p["aof_last_bgrewrite_status"] != "ok" {
				t.Fatalf("AOF rewrite status %q, want ok", p["aof_last_bgrewrite_status"])
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("AOF rewrite did not finish: %v", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	manifests, err := filepath.Glob(filepath.Join(tmpdir, "appendonlydir", "*.manifest"))
	if err != nil || len(manifests) != 1 {
		t.Fatalf("AOF manifests in TEST_TMPDIR = %v, %v; want one", manifests, err)
	}
	t.Logf("AOF manifest %s", manifests[0])
}
