"""Repository rule for the zonky embedded-postgres-binaries distributions.

Each Maven artifact is a jar holding one .txz of a relocatable PostgreSQL
install (bin/initdb, bin/postgres, bin/pg_ctl, lib/, share/). The Linux builds
link against glibc 2.25 or newer and bundle every library except libstdc++ and
libgcc_s, so they run on most runner images.
"""

def _zonky_postgres_impl(rctx):
    rctx.download_and_extract(
        url = rctx.attr.url,
        sha256 = rctx.attr.sha256,
        type = "zip",
        output = "jar",
    )
    archives = [f for f in rctx.path("jar").readdir() if f.basename.endswith(".txz")]
    if len(archives) != 1:
        fail("expected one .txz in {}, found {}".format(rctx.attr.url, archives))
    rctx.extract(archives[0])
    rctx.delete("jar")
    rctx.symlink(rctx.attr.build_file, "BUILD.bazel")

zonky_postgres = repository_rule(
    implementation = _zonky_postgres_impl,
    attrs = {
        "build_file": attr.label(mandatory = True, allow_single_file = True),
        "sha256": attr.string(mandatory = True),
        "url": attr.string(mandatory = True),
    },
)
