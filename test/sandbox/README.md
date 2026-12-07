# Sandbox conformance tests

Start with what a client can observe. The families below share the package setup in `sandbox_test.go`; they are not separate Go packages.

| Family | Covers |
| --- | --- |
| Configuration | Reported status, settings and default mode |
| Filesystem | What a client observes when accessing files |
| Lifecycle | Process start, stop and lifetime |
| Integrations | Behavior involving an external tool adapter |
| Cross-feature | Outcomes that need more than one of these families |

Tests of the CLI's argument handling stay in `test/cli/`. Keep package-private engine tests with the implementation. A family can move later when it can run with its required setup and fixtures; a child directory does not inherit this package's `TestMain`.
