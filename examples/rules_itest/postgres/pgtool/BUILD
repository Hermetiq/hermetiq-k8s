load("@rules_go//go:def.bzl", "go_binary", "go_library")

go_library(
    name = "pgtool_lib",
    srcs = ["main.go"],
    importpath = "github.com/hermetiq/rules-itest-example/postgres/pgtool",
    visibility = ["//visibility:private"],
    deps = ["@com_github_jackc_pgx_v5//:pgx"],
)

go_binary(
    name = "pgtool",
    embed = [":pgtool_lib"],
    visibility = ["//postgres:__pkg__"],
)
