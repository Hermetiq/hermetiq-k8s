// Command visits is a small HTTP service that records page visits in
// PostgreSQL and keeps a running counter per page in Redis. It is the
// first-party binary under test in //visits:visits_test.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type server struct {
	pg  *pgxpool.Pool
	rdb *redis.Client
}

// counts is the response body for every /visits request.
type counts struct {
	Page string `json:"page"`
	// Stored is the number of rows for the page in PostgreSQL.
	Stored int64 `json:"stored"`
	// Cached is the page's counter in Redis.
	Cached int64 `json:"cached"`
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "address to serve HTTP on")
	postgresURL := flag.String("postgres", "", "PostgreSQL connection URL")
	redisAddr := flag.String("redis", "", "Redis address, host:port")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, *postgresURL)
	if err != nil {
		log.Fatalf("postgres: %v", err)
	}
	defer pool.Close()
	rdb := redis.NewClient(&redis.Options{Addr: *redisAddr})
	defer rdb.Close()

	s := &server{pg: pool, rdb: rdb}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /visits/{page}", s.get)
	mux.HandleFunc("POST /visits/{page}", s.record)

	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()
	log.Printf("visits: serving on %s", *listen)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// healthz reports healthy once both backing stores answer.
func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	if err := s.pg.Ping(r.Context()); err != nil {
		http.Error(w, "postgres: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	if err := s.rdb.Ping(r.Context()).Err(); err != nil {
		http.Error(w, "redis: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Write([]byte("ok\n"))
}

func (s *server) record(w http.ResponseWriter, r *http.Request) {
	page := r.PathValue("page")
	if _, err := s.pg.Exec(r.Context(), "INSERT INTO visits (page) VALUES ($1)", page); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.rdb.Incr(r.Context(), "visits:"+page).Err(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.get(w, r)
}

func (s *server) get(w http.ResponseWriter, r *http.Request) {
	c := counts{Page: r.PathValue("page")}
	if err := s.pg.QueryRow(r.Context(), "SELECT count(*) FROM visits WHERE page = $1", c.Page).Scan(&c.Stored); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	cached, err := s.rdb.Get(r.Context(), "visits:"+c.Page).Int64()
	if err != nil && !errors.Is(err, redis.Nil) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	c.Cached = cached
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(c)
}
