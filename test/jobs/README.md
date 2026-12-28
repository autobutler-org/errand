# Example jobs

This directory is a small repository of its own. Its manifests in `.errand/` use every key of
[a manifest](../../docs/manifest.md), and `expected.json` says how each job ends and which files it keeps.

`make jobs` runs them with `errand run`. Any other way to run a manifest has to give the same results, such as
the pods of [#47](https://github.com/autobutler-org/errand/issues/47). `errand run` writes its results in the
same form, to `result.json`.
