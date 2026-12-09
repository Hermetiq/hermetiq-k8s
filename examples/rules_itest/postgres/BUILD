load("@rules_go//go:def.bzl", "go_test")
load("@rules_itest//:itest.bzl", "itest_service", "itest_task", "port", "service_test")
load("@rules_shell//shell:sh_binary.bzl", "sh_binary")

config_setting(
    name = "darwin_arm64",
    constraint_values = [
        "@platforms//os:macos",
        "@platforms//cpu:aarch64",
    ],
)

config_setting(
    name = "linux_amd64",
    constraint_values = [
        "@platforms//os:linux",
        "@platforms//cpu:x86_64",
    ],
)

config_setting(
    name = "linux_arm64",
    constraint_values = [
        "@platforms//os:linux",
        "@platforms//cpu:aarch64",
    ],
)

# The PostgreSQL distribution for the target platform. With --config=rbe that
# is Linux x86_64, whatever the client runs on.
filegroup(
    name = "dist",
    srcs = select({
        ":darwin_arm64": ["@postgresql_darwin_arm64//:dist"],
        ":linux_amd64": ["@postgresql_linux_amd64//:dist"],
        ":linux_arm64": ["@postgresql_linux_arm64//:dist"],
    }),
)

# bin/postgres alone, so that $(rlocationpath :postgres_bin) tells
# run_postgres.sh where the distribution's bin/ directory is.
filegroup(
    name = "postgres_bin",
    srcs = select({
        ":darwin_arm64": ["@postgresql_darwin_arm64//:bin/postgres"],
        ":linux_amd64": ["@postgresql_linux_amd64//:bin/postgres"],
        ":linux_arm64": ["@postgresql_linux_arm64//:bin/postgres"],
    }),
)

sh_binary(
    name = "run_postgres",
    srcs = ["run_postgres.sh"],
    data = [":dist"],
)

itest_service(
    name = "postgres",
    args = [
        "$(rlocationpath :postgres_bin)",
        "$${PORT}",
    ],
    autoassign_port = True,
    data = [":postgres_bin"],
    exe = ":run_postgres",
    expected_start_duration = "2s",
    health_check = "//postgres/pgtool",
    health_check_args = [
        "ready",
        "-port=$${PORT}",
    ],
    visibility = ["//visibility:public"],
)

# Applies schema.sql once the server passes its health check. Anything that
# needs the tables depends on this task rather than on :postgres directly.
itest_task(
    name = "schema",
    args = [
        "migrate",
        "-port=" + port(":postgres"),
        "-sql=$(rlocationpath :schema.sql)",
    ],
    data = [":schema.sql"],
    exe = "//postgres/pgtool",
    visibility = ["//visibility:public"],
    deps = [":postgres"],
)

go_test(
    name = "postgres_go_test",
    srcs = ["postgres_test.go"],
    # Only meaningful with the services running; run :postgres_test instead.
    tags = ["manual"],
    deps = [
        "//internal/fsprobe",
        "@com_github_jackc_pgx_v5//:pgx",
    ],
)

service_test(
    name = "postgres_test",
    # Keep the filesystem report in the test log even when the test passes.
    args = ["-test.v"],
    env = {
        "DATABASE_URL": "postgres://postgres@127.0.0.1:" + port(":postgres") + "/postgres?sslmode=disable",
    },
    services = [":schema"],
    test = ":postgres_go_test",
)
