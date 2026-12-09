load("@rules_go//go:def.bzl", "go_test")
load("@rules_itest//:itest.bzl", "itest_service", "port", "service_test")

# Redis over TCP on a port the service manager picks. $${TMPDIR} is the test's
# TEST_TMPDIR, which on a FUSE worker is inside the virtual build directory.
itest_service(
    name = "redis",
    args = [
        "--port",
        "$${PORT}",
        "--bind",
        "127.0.0.1",
        "--dir",
        "$${TMPDIR}",
        "--save",
        "",
        "--appendonly",
        "no",
    ],
    autoassign_port = True,
    exe = "@redis//:redis-server",
    health_check = "@redis//:redis-cli",
    health_check_args = [
        "-h",
        "127.0.0.1",
        "-p",
        "$${PORT}",
        "PING",
    ],
    visibility = ["//visibility:public"],
)

# A second Redis that listens only on a UNIX domain socket and keeps an
# append-only file in TEST_TMPDIR (writes, fsync and renames on the FUSE
# mount). The socket goes in $${SOCKET_DIR}, a short directory the service
# manager creates under /tmp: TEST_TMPDIR paths are often longer than the
# 107-byte limit for a socket path (166 bytes in the macOS sandbox).
itest_service(
    name = "redis_unix",
    args = [
        "--port",
        "0",
        "--unixsocket",
        "$${SOCKET_DIR}/redis.sock",
        "--unixsocketperm",
        "700",
        "--dir",
        "$${TMPDIR}",
        "--appendonly",
        "yes",
    ],
    exe = "@redis//:redis-server",
    health_check = "@redis//:redis-cli",
    health_check_args = [
        "-s",
        "$${SOCKET_DIR}/redis.sock",
        "PING",
    ],
)

go_test(
    name = "redis_go_test",
    srcs = ["redis_test.go"],
    # Only meaningful with the services running; run :redis_test instead.
    tags = ["manual"],
    deps = [
        "//internal/fsprobe",
        "@com_github_redis_go_redis_v9//:go-redis",
    ],
)

service_test(
    name = "redis_test",
    # Keep the filesystem report in the test log even when the test passes.
    args = ["-test.v"],
    env = {
        "REDIS_ADDR": "127.0.0.1:" + port(":redis"),
        "REDIS_SOCKET": "$${SOCKET_DIR}/redis.sock",
    },
    services = [
        ":redis",
        ":redis_unix",
    ],
    test = ":redis_go_test",
)
