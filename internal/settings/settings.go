// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package settings reads the install settings: what the platform team decides for the whole install.
// The Helm chart writes them to a ConfigMap, and the kubelet mounts it as a file.
package settings

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// Settings is the content of the settings file.
type Settings struct {
	// Organization is the slug of the Buildkite organization.
	Organization string `json:"organization"`
	// API replaces the addresses of the Buildkite API, for example with a proxy.
	API API `json:"api"`
	// Observe says who can observe an object that exists.
	Observe Namespaces `json:"observe"`
	// Adoption says who can adopt which object.
	Adoption Adoption `json:"adoption"`
	// RawIDs says who can use a Buildkite ID in place of a reference.
	RawIDs Namespaces `json:"rawIDs"`
	// Drift configures the comparison with Buildkite.
	Drift Drift `json:"drift"`
	// Deletion limits the deletions in Buildkite.
	Deletion Deletion `json:"deletion"`
}

// API holds the addresses of the Buildkite API. An empty one means the public address.
type API struct {
	RESTURL    string `json:"restURL"`
	GraphQLURL string `json:"graphqlURL"`
}

// Namespaces is a list of namespaces that have a permission.
type Namespaces struct {
	AllowedNamespaces []string `json:"allowedNamespaces"`
}

// Allows says if the namespace has the permission. A cluster-scoped resource has no namespace, and only
// the platform team can write one, so it has every permission.
func (n Namespaces) Allows(namespace string) bool {
	return namespace == "" || slices.Contains(n.AllowedNamespaces, namespace)
}

// Adoption lists the objects that each namespace can adopt.
type Adoption struct {
	Allowed []AdoptionEntry `json:"allowed"`
}

// AdoptionEntry lets one namespace adopt the objects with these IDs.
type AdoptionEntry struct {
	Namespace   string   `json:"namespace"`
	ExternalIDs []string `json:"externalIDs"`
}

// Allows says if the namespace can adopt the object. A cluster-scoped resource always can.
func (a Adoption) Allows(namespace, externalID string) bool {
	return namespace == "" || slices.ContainsFunc(a.Allowed, func(entry AdoptionEntry) bool {
		return entry.Namespace == namespace && slices.Contains(entry.ExternalIDs, externalID)
	})
}

// Drift configures the drift checks.
type Drift struct {
	// Interval is the time between two checks of an object.
	Interval metav1.Duration `json:"interval"`
	// MaxShare is the largest part of the API allowance for drift checks, such as "50%".
	MaxShare Share `json:"maxShare"`
}

// Deletion limits the deletions.
type Deletion struct {
	// MaxPerHour is the most objects that the operator deletes or archives in an hour. 0 stops all.
	MaxPerHour int `json:"maxPerHour"`
	// OrphanAll leaves the object of every deleted resource in place.
	OrphanAll bool `json:"orphanAll"`
}

// Share is a part of a whole, from 0 to 1. The file has it as a percentage, such as "50%".
type Share float64

// UnmarshalJSON reads a percentage.
func (s *Share) UnmarshalJSON(data []byte) error {
	text, err := strconv.Unquote(string(data))
	if err != nil {
		return fmt.Errorf("%s is not a percentage in quotes", data)
	}

	number, found := strings.CutSuffix(text, "%")

	percent, err := strconv.Atoi(number)
	if err != nil || !found || percent < 1 || percent > 100 {
		return fmt.Errorf("%q is not a percentage from 1%% to 100%%", text)
	}

	*s = Share(float64(percent) / 100)

	return nil
}

// Parse reads the settings, puts in the defaults, and checks them.
func Parse(data []byte) (Settings, error) {
	settings := Settings{
		Drift:    Drift{Interval: metav1.Duration{Duration: time.Hour}, MaxShare: 0.5},
		Deletion: Deletion{MaxPerHour: 50},
	}

	if err := yaml.UnmarshalStrict(data, &settings); err != nil {
		return Settings{}, err
	}

	switch {
	case settings.Organization == "":
		return Settings{}, errors.New("organization is not set")
	case settings.Drift.Interval.Duration < time.Minute:
		return Settings{}, errors.New("drift.interval is shorter than a minute")
	case settings.Deletion.MaxPerHour < 0:
		return Settings{}, errors.New("deletion.maxPerHour is negative")
	}

	return settings, nil
}

// File is a settings file that can change while the operator runs.
type File struct {
	path string

	mu   sync.Mutex
	last Settings
}

// Open reads the file for the first time. A file that is not valid is an error only here.
func Open(path string) (*File, error) {
	file := &File{path: path}

	settings, err := file.read()
	if err != nil {
		return nil, err
	}

	file.last = settings

	return file, nil
}

// Current returns the settings that the file has now. If the file is not valid, it returns the last
// valid settings together with the error.
func (f *File) Current() (Settings, error) {
	// The file is small and local, and the kubelet replaces it as a whole, so a read on each call is
	// cheaper than a watch.
	settings, err := f.read()

	f.mu.Lock()
	defer f.mu.Unlock()

	if err != nil {
		return f.last, err
	}

	f.last = settings

	return settings, nil
}

func (f *File) read() (Settings, error) {
	data, err := os.ReadFile(f.path)
	if err != nil {
		return Settings{}, fmt.Errorf("read the settings: %w", err)
	}

	settings, err := Parse(data)
	if err != nil {
		return Settings{}, fmt.Errorf("read the settings in %s: %w", f.path, err)
	}

	return settings, nil
}
