# Security

## Report a vulnerability

Report a vulnerability through a
[GitHub private security advisory](https://github.com/joshwrightcodes/bk-operator/security/advisories/new).
Do not open a public issue, and do not include a working exploit in the first message.

The maintainers work on the project in their own time. Expect a first answer within one week. The
maintainers agree a disclosure date with the reporter after the cause is clear.

## Supported versions

There is no release yet. Until 1.0.0, only the latest minor release will receive security fixes.

## Safe harbour

Research in good faith is welcome, if it follows this policy and the researcher runs it on their own
deployment. This policy does not authorise a test of a system that the researcher does not own or
operate. That includes Buildkite, GitHub, and the deployments of other people.

## Dependencies

`go.sum` pins each module by its checksum. `mise.lock` pins each tool that mise downloads by its
checksum. It pins the tools that Go builds by their version, and Go verifies them against its
checksum database. The workflows pin each action by its commit. govulncheck runs on each pull
request, and fails it when the code reaches a known vulnerability.
