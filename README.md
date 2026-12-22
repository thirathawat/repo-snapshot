# Repo snapshot

[![CI][ci-badge]][ci]
[![License: MIT][license-badge]](LICENSE)

`repo-snapshot` downloads the files of a Git repository at one commit, without
the history. It works with any server that supports version 2 of Git's protocol
over HTTP, such as GitHub, GitLab, and Codeberg. You don't need Git, so you can
use it in a small container image. It's written in Go and uses only the standard
library.

## Before you begin

Install [Go](https://go.dev/doc/install) 1.27.5 or later on macOS or Linux.

## Get started

1.  Install the command:

    ```sh
    go install github.com/thirathawat/repo-snapshot@latest
    ```

    Go installs it in `$(go env GOPATH)/bin` unless you set `GOBIN`. Make sure
    that the directory is in your `PATH`.

1.  Download the files of a repository to a new directory:

    ```sh
    repo-snapshot https://github.com/thirathawat/repo-snapshot my-copy
    ```

    When the download is complete, the command prints the hash of the commit.

The directory must be empty or not exist. If the download fails or you press
Control+C, the command empties the directory again, so don't put other files there
while it runs.

## Choose a version

By default, the command downloads the latest commit of the repository's default
branch. To download another version, use the `-ref` option before the URL:

```sh
repo-snapshot -ref v1.8.0 https://github.com/spf13/cobra cobra
```

The option accepts the following names:

| Name | Example |
| --- | --- |
| Branch | `main` |
| Tag | `v1.8.0` |
| Commit | `a0a6ae020bb3899ff0276067863e50523f897370` |
| Full name of a ref | `refs/heads/main` |

A commit needs its full hash of 40 digits. If a branch and a tag have the same
name, the command reports an error, and you need to use the full name of the ref.

## Differences from git clone

*   There's no `.git` directory, so you can't run Git commands in the result.
*   Submodules are empty directories. The command prints a warning for each one.
*   Files in Git LFS are the small pointer files that the repository stores.
*   The command ignores `.gitattributes`. For example, it doesn't convert line
    endings.

## Limitations

*   The command can't log in, so the repository must be public.
*   Repositories that use SHA-256 hashes aren't supported.
*   The command holds the whole download in memory. For example, a download of
    `golang/go` used about 530 MB in a test in December 2026.
*   There's no limit on the size of a download. A malicious server can fill your
    memory or disk, so use servers that you trust.
*   The command creates symbolic links with any target, as Git does. It never
    writes through them, but a link can lead other programs outside the directory.
*   If your file system ignores case, as macOS does by default, the command can't
    download a repository in which two names differ only in case.
*   As a protection against malicious repositories, the command rejects a
    repository that has file names that some file systems turn into `.git`, or
    names with the characters U+F000 to U+F02A, which macOS changes on some disks.
*   Windows isn't supported.

## Contribute

To report a bug or suggest a change, [open an issue][issues]. To work on the code,
see [Contribute to Repo snapshot](CONTRIBUTING.md). To report a vulnerability,
follow the [security policy](SECURITY.md).

## License

This project is available under the [MIT License](LICENSE).

[ci]: https://github.com/thirathawat/repo-snapshot/actions/workflows/ci.yml
[ci-badge]: https://github.com/thirathawat/repo-snapshot/actions/workflows/ci.yml/badge.svg?branch=main
[issues]: https://github.com/thirathawat/repo-snapshot/issues
[license-badge]: https://img.shields.io/badge/license-MIT-blue.svg
