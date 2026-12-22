# Security policy

## Supported versions

Security fixes apply to the latest version only.

## Report a vulnerability

Don't open a public issue for a security vulnerability. Instead,
[report it privately on GitHub][report]. In the report, include the following
information:

*   The version that you use.
*   The steps to reproduce the problem.
*   What an attacker can do.

The contents of a repository must never make the command write outside the
directory that you choose, replace a file, or create a `.git` directory. Please
report any way to do that.

The command doesn't limit the size of a download, as described in
[Limitations](README.md#limitations). Reports about the lack of a limit aren't
treated as vulnerabilities.

[report]: https://github.com/thirathawat/repo-snapshot/security/advisories/new
