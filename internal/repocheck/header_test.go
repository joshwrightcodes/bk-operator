// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package repocheck tests rules of the repository that no linter covers.
package repocheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEachSourceFileStartsWithItsLicence(t *testing.T) {
	const root = "../.."

	command := exec.CommandContext(t.Context(), "git", "ls-files", "-z", "--cached", "--others",
		"--exclude-standard", "--", "*.go", "*.sh", "*.py")
	command.Dir = root

	listed, err := command.Output()
	if err != nil {
		t.Fatalf("list the files: %v", err)
	}

	names := strings.Split(strings.TrimSuffix(string(listed), "\x00"), "\x00")
	if len(names) < 2 {
		t.Fatalf("git listed %q, so the test proves nothing", names)
	}

	for _, name := range names {
		text, err := os.ReadFile(filepath.Join(root, name)) //nolint:gosec // git lists the files
		if os.IsNotExist(err) {
			continue // deleted, and not yet staged
		}

		if err != nil {
			t.Fatal(err)
		}

		// A shebang, a build tag, or the mark of a generated file can come first.
		lines := strings.Split(string(text), "\n")
		head := lines[:min(len(lines), 6)]

		for _, want := range []string{
			"SPDX-License-Identifier: MIT",
			"SPDX-FileCopyrightText: 2026 The bk-operator Authors",
		} {
			if !slices.ContainsFunc(head, func(line string) bool { return strings.HasSuffix(line, want) }) {
				t.Errorf("%s does not start with %q", name, want)
			}
		}
	}
}
