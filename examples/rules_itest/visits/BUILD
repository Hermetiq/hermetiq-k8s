load("@rules_go//go:def.bzl", "go_binary", "go_library", "go_test")
load("@rules_itest//:itest.bzl", "itest_service", "port", "service_test")

go_library(
    name = "visits_lib",
    srcs = ["main.go"],
    importpath = "github.com/hermetiq/rules-itest-example/visits",
    visibility = ["//visibility:private"],
    deps = [
        "@com_github_jackc_pgx_v5//pgxpool",
        "@com_github_redis_go_redis_v9//:go-redis",
    ],
)

go_binary(
    name = "visits",
    embed = [":visits_lib"],
)

# The binary under test. The service manager starts it only after Redis and
# the PostgreSQL schema task have finished, and passes it their ports.
itest_service(
    name = "server",
    args = [
        "-listen=127.0.0.1:$${PORT}",
        "-postgres=postgres://postgres@127.0.0.1:" + port("//postgres:postgres") + "/postgres?sslmode=disable",
        "-redis=127.0.0.1:" + port("//redis:redis"),
    ],
    autoassign_port = True,
    exe = ":visits",
    http_health_check_address = "http://127.0.0.1:$${PORT}/healthz",
    deps = [
        "//postgres:schema",
        "//redis",
    ],
)

go_test(
    name = "visits_go_test",
    srcs = ["visits_test.go"],
    embed = [":visits_lib"],
    # Only meaningful with the services running; run :visits_test instead.
    tags = ["manual"],
)

service_test(
    name = "visits_test",
    args = ["-test.v"],
    env = {
        "VISITS_URL": "http://127.0.0.1:" + port(":server"),
    },
    services = [":server"],
    test = ":visits_go_test",
)
