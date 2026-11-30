// Command pgtool is the health check and schema task for the PostgreSQL
// itest_service. The embedded PostgreSQL distribution ships no client tools,
// so this replaces pg_isready and psql.
//
//	pgtool ready   -port=N              exit 0 once the server accepts queries
//	pgtool migrate -port=N -sql=PATH    run a SQL file; PATH is a runfiles path
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("pgtool: ")
	if len(os.Args) < 2 {
		log.Fatal("usage: pgtool ready|migrate -port=N [-sql=PATH]")
	}
	cmd := os.Args[1]
	flags := flag.NewFlagSet(cmd, flag.ExitOnError)
	port := flags.Int("port", 0, "server port on 127.0.0.1")
	sqlPath := flags.String("sql", "", "runfiles path of the SQL file to run (migrate)")
	flags.Parse(os.Args[2:])

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	url := fmt.Sprintf("postgres://postgres@127.0.0.1:%d/postgres?sslmode=disable&connect_timeout=2", *port)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close(ctx)

	switch cmd {
	case "ready":
		err = conn.Ping(ctx)
	case "migrate":
		err = migrate(ctx, conn, *sqlPath)
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func migrate(ctx context.Context, conn *pgx.Conn, rlocation string) error {
	runfiles := os.Getenv("RUNFILES_DIR")
	if runfiles == "" {
		runfiles = os.Getenv("TEST_SRCDIR")
	}
	sql, err := os.ReadFile(filepath.Join(runfiles, rlocation))
	if err != nil {
		return err
	}
	// Without arguments, pgx uses the simple query protocol, which accepts a
	// file of several statements.
	_, err = conn.Exec(ctx, string(sql))
	return err
}
