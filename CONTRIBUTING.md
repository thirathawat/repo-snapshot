# Contribute to Repo snapshot

Bug reports, suggestions, and pull requests are welcome. Before you start a large
change, [open an issue][issues] to discuss it.

## Set up the project

1.  Install [Go](https://go.dev/doc/install), at the version in [`go.mod`](go.mod)
    or later, and [golangci-lint][golangci-lint], at the version in
    [`ci.yml`](.github/workflows/ci.yml).
1.  Install [Git](https://git-scm.com/downloads). The tests use it to build
    repositories and to serve them.
1.  Clone the repository:

    ```sh
    git clone https://github.com/thirathawat/repo-snapshot.git
    cd repo-snapshot
    ```

## Code layout

The code has the following packages:

| Package | Responsibility |
| --- | --- |
| `main` | Reads options, connects the parts, and handles Control+C |
| `internal/remote` | Finds and downloads a commit with [version 2 of Git's protocol][protocol] |
| `internal/packfile` | Reads the objects in a [packfile][packfile] |
| `internal/object` | Represents commits, trees, files, and tags |
| `internal/checkout` | Writes the files of a commit safely |
| `internal/gittest` | Builds and serves test repositories |

## Make a change

1.  Add a test that fails without your change.
1.  Make the change. Use only the standard library.
1.  If the behavior or an option changes, update the [README](README.md).
1.  Run the same checks as CI:

    ```sh
    make test
    make lint
    make vuln
    ```

1.  Open a pull request that explains what changes and why.

[golangci-lint]: https://golangci-lint.run/docs/welcome/install/
[issues]: https://github.com/thirathawat/repo-snapshot/issues
[packfile]: https://git-scm.com/docs/gitformat-pack
[protocol]: https://git-scm.com/docs/protocol-v2
