// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package fakebuildkite

import "net/http"

// Organization is the organization of the fake.
type Organization struct {
	ID        string `json:"id"`
	GraphQLID string `json:"graphql_id"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
}

func (f *Fake) registerOrganization(slug string) {
	id, graphQLID := newIDs("Organization")
	f.organization = Organization{ID: id, GraphQLID: graphQLID, Slug: slug, Name: slug}

	f.handle("GET /v2/organizations/{organization}", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, f.organization)
	})
}

// Organization returns the organization.
func (f *Fake) Organization() Organization {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	return f.organization
}

// RenameOrganization changes the slug and keeps the ID.
func (f *Fake) RenameOrganization(slug string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	f.organization.Slug = slug
}

// handle adds a REST route below the organization. Another slug gets a 404, as at Buildkite.
func (f *Fake) handle(pattern string, handler http.HandlerFunc) {
	f.rest.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("organization") != f.organization.Slug {
			refuse(w, http.StatusNotFound, "No organization found")

			return
		}

		handler(w, r)
	})
}
