# AI-assisted contributions

You can use AI tools to contribute to this project. A person stays responsible for the result. This
policy applies to pull requests, issues, comments, and vulnerability reports, and to the maintainers
as well.

## What you do

* **Disclose the tool.** If a tool produced more than a line completion, a spelling fix, or
  formatting, say which tool you used and what it did in the AI section of the pull request. In an
  issue, a comment, or a report, add one line.
* **Add the commit trailer.** Each commit that a tool helped to write names it in a
  `Co-authored-by` trailer.
* **Understand the change.** Read all of it before you ask for a review, and answer the questions of
  a reviewer yourself.
* **Verify the change.** A claim in a pull request or an issue needs evidence that you checked.
* **Sign off yourself.** The sign-off is your certification under the Developer Certificate of
  Origin. A tool never adds its own.
* **Respect the licences.** A tool that regenerates copyrighted material does not remove the
  copyright.

The `pull request title` check fails if the description has no AI section, if the section is empty,
or if it says "none" while a commit has a known AI tool as its author or co-author.
Write "none" if you have nothing to disclose. The check exempts Renovate, Dependabot, and the
release bot of the project.

## What the project does not accept

* An issue or a comment that an agent posts before a person reads it.
* A pull request that leaves draft before a person reads the whole change.
* A contribution that its author cannot explain.
* A vulnerability report that nobody reproduced.

## Sources

This policy follows the [LLVM AI tool policy](https://llvm.org/docs/AIToolPolicy.html) and the
[Model Context Protocol AI policy](https://github.com/modelcontextprotocol/modelcontextprotocol/blob/main/AI_POLICY.md).
