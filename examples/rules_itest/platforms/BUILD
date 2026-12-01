# Execution and target platform for remote execution on Buildbarn.
#
# Buildbarn matches a worker when its advertised platform properties equal
# exec_properties exactly. pool=sizeclass selects the size-class RbeWorker
# pools, which use a FUSE virtual build directory: action inputs, runfiles and
# TEST_TMPDIR all live on the FUSE mount. Change the value to the pool you want
# to test, for example a native-build-directory pool for comparison.
platform(
    name = "rbe_linux_amd64",
    constraint_values = [
        "@platforms//cpu:x86_64",
        "@platforms//os:linux",
    ],
    exec_properties = {
        "pool": "sizeclass",
    },
    visibility = ["//visibility:public"],
)
