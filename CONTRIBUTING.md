# Contributing

Thank you for your interest in bk-operator. The [maintainers](MAINTAINERS.md) decide what the
project accepts, and they work on it in their own time, so there is no promise of a response time.

## Make a change

1. **Agree the change first.** For more than a small correction, open an issue and wait until a
   maintainer agrees. A change of behaviour starts in [the documents](docs/README.md), and a change
   of approach needs a [decision record](docs/adrs/README.md).
2. **Work on a branch.** Nothing goes to `main` directly.
3. **Change the documents, then the tests, then the code.** Each change of behaviour starts with a
   failing test.
4. **Run `mise run check`.** The [development guide](docs/development.md) gives the set-up.
5. **Open a pull request**, and complete the template. The project squashes each pull request, and
   the squash keeps only its description.

A pull request with no activity for 30 days gets the `stale` label, and closes 14 days later unless
somebody comments, pushes a commit, or removes the label.

## Code

* **Go** follows [Effective Go](https://go.dev/doc/effective_go) and
  [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments). golangci-lint checks it.
* **Shell** passes shellcheck and shfmt, and **Python** passes ruff.
* **Workflows** pin each action by its commit, and give each job the least permissions.
* **Each Go, shell, and Python file** starts with its SPDX licence and copyright lines.
* **Production code** says what it does and why. It does not cite requirement or test identifiers,
  because a reader of the code cannot resolve one.
* **A new dependency** needs a licence that an MIT binary can carry. `mise run licenses` checks it.

## Commits and pull requests

Every commit message and pull request title follows
[Conventional Commits 1.0.0](https://www.conventionalcommits.org/en/v1.0.0/), and
`scripts/check-commits.py` checks them.

* The types are `feat`, `fix`, `docs`, `test`, `refactor`, `perf`, `build`, `ci`, `chore`, and
  `revert`. A change of a workflow uses `ci:`, never `fix(ci):`.
* The subject is imperative, lower case, without a full stop, and 72 characters or fewer. A title
  has 65 or fewer, because GitHub adds the number of the pull request.
* The body says why the change is necessary, and it wraps at 72 characters.
* A breaking change has `!` before the colon, and a `BREAKING CHANGE:` footer that tells a user what
  to do.

## Developer Certificate of Origin

Each commit carries a sign-off under the
[Developer Certificate of Origin 1.1](https://developercertificate.org/). The sign-off says that you
wrote the contribution, or that you have the right to give it under the [MIT licence](LICENSE).

* Add it with `git commit -s`. Its email is the email of the commit author.
* An AI tool cannot sign off. When a tool is the author of a commit, the person who answers for the
  commit adds their own sign-off after they read it.
* To sign off the commits of a branch, run `git rebase --signoff origin/main`.
* Dependabot, Renovate, GitHub Actions, and the release bot of the project are exempt. The bot of an
  AI tool is not.

The `commit messages` check fails until each commit of the pull request has its sign-off.

## AI tools

You can use AI tools. [AI_POLICY.md](AI_POLICY.md) states what you disclose. Agents read
[AGENTS.md](AGENTS.md).
