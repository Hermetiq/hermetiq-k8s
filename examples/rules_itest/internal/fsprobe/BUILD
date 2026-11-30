load("@rules_go//go:def.bzl", "go_library")

go_library(
    name = "fsprobe",
    srcs = [
        "fsprobe.go",
        "fstype_darwin.go",
        "fstype_linux.go",
    ],
    importpath = "github.com/hermetiq/rules-itest-example/internal/fsprobe",
    visibility = ["//:__subpackages__"],
)
