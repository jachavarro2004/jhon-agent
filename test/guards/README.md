# Guard conformance tests

Find a test by the public outcome it checks. These are families within **one Go package**, not subdirectories to create now.

| Family | Covers |
| --- | --- |
| Grants | Permission lifetime, scope and listing |
| Inspection | The public read-only inspection contract |
| Routing | Hook routing and merge-workflow outcomes |
| Cross-feature | Behavior that depends on more than one family and its shared setup |

`helpers_test.go` sets up the package's test binary and environment. `corpus/` holds the comparison data; `testdata/` holds golden fixtures. Keep their paths stable for both the tests and their outside readers. Tests of private engine functions belong beside those functions.
