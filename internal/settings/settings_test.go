// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package settings_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joshwrightcodes/bk-operator/internal/settings"
)

func TestAFileWithOnlyTheOrganizationGetsTheDefaults(t *testing.T) {
	got, err := settings.Parse([]byte("organization: example\n"))
	if err != nil {
		t.Fatal(err)
	}

	if got.Drift.Interval.Duration != time.Hour || got.Drift.MaxShare != 0.5 ||
		got.Deletion.MaxPerHour != 50 || got.Deletion.OrphanAll {
		t.Errorf("the defaults are %+v", got)
	}
}

func TestAZeroLimitIsNotTheDefault(t *testing.T) {
	got, err := settings.Parse([]byte("organization: example\ndeletion: {maxPerHour: 0}\n"))
	if err != nil {
		t.Fatal(err)
	}

	if got.Deletion.MaxPerHour != 0 {
		t.Errorf("maxPerHour = %d, want 0", got.Deletion.MaxPerHour)
	}
}

func TestSettingsThatAreNotValidAreRefused(t *testing.T) {
	for name, test := range map[string]struct{ file, problem string }{
		"no organization":   {"deletion: {maxPerHour: 1}", "organization is not set"},
		"unknown key":       {"organization: a\ndeletions: {}", "deletions"},
		"negative limit":    {"organization: a\ndeletion: {maxPerHour: -1}", "negative"},
		"short interval":    {"organization: a\ndrift: {interval: 1s}", "shorter than a minute"},
		"share as a number": {"organization: a\ndrift: {maxShare: 50}", "not a percentage"},
		"share above 100%":  {"organization: a\ndrift: {maxShare: 101%}", "not a percentage"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := settings.Parse([]byte(test.file)); err == nil || !strings.Contains(err.Error(), test.problem) {
				t.Errorf("err = %v, want one about %q", err, test.problem)
			}
		})
	}
}

func TestPermissions(t *testing.T) {
	got, err := settings.Parse([]byte(`
organization: example
observe: {allowedNamespaces: [payments]}
adoption:
  allowed:
    - {namespace: payments, externalIDs: [one, two]}
    - {namespace: search, externalIDs: [three]}
`))
	if err != nil {
		t.Fatal(err)
	}

	for name, test := range map[string]struct{ got, want bool }{
		"observe with the permission":     {got.Observe.Allows("payments"), true},
		"observe without it":              {got.Observe.Allows("search"), false},
		"observe from the platform team":  {got.Observe.Allows(""), true},
		"adopt an object of the list":     {got.Adoption.Allows("payments", "two"), true},
		"adopt the object of another":     {got.Adoption.Allows("payments", "three"), false},
		"adopt without an entry":          {got.Adoption.Allows("web", "one"), false},
		"adopt as the platform team":      {got.Adoption.Allows("", "four"), true},
		"raw IDs, which nobody can use":   {got.RawIDs.Allows("payments"), false},
		"raw IDs from the platform team":  {got.RawIDs.Allows(""), true},
		"observe does not allow adoption": {got.Adoption.Allows("payments", "three"), false},
	} {
		if test.got != test.want {
			t.Errorf("%s: %t, want %t", name, test.got, test.want)
		}
	}
}

func TestTheFileIsReadAgainAndAnInvalidChangeIsIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yaml")
	write := func(text string) {
		t.Helper()

		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := settings.Open(path); err == nil {
		t.Error("a missing file opens")
	}

	write("organization: example\ndeletion: {maxPerHour: 5}\n")

	file, err := settings.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	write("organization: example\ndeletion: {maxPerHour: 0}\n")

	if got, err := file.Current(); err != nil || got.Deletion.MaxPerHour != 0 {
		t.Errorf("after the change: %d, %v; want 0", got.Deletion.MaxPerHour, err)
	}

	write("nonsense")

	if got, err := file.Current(); err == nil || got.Deletion.MaxPerHour != 0 || got.Organization != "example" {
		t.Errorf("after a broken change: %+v, %v; want the last valid settings and an error", got, err)
	}
}
