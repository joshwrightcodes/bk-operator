// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package fakebuildkite

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Cluster is a cluster of the fake. A nil field is null in the API.
type Cluster struct {
	ID             string    `json:"id"`
	GraphQLID      string    `json:"graphql_id"`
	Name           string    `json:"name"`
	Description    *string   `json:"description"`
	Emoji          *string   `json:"emoji"`
	Color          *string   `json:"color"`
	DefaultQueueID *string   `json:"default_queue_id"`
	CreatedAt      time.Time `json:"created_at"`
}

// clusterFields are the fields that a request can set. A missing field stays as it is.
type clusterFields struct {
	Name           optional `json:"name"`
	Description    optional `json:"description"`
	Emoji          optional `json:"emoji"`
	Color          optional `json:"color"`
	DefaultQueueID optional `json:"default_queue_id"`
}

func (c *Cluster) set(fields clusterFields) {
	if fields.Name.present {
		c.Name = fields.Name.text()
	}

	if fields.Description.present {
		c.Description = fields.Description.value
	}

	if fields.Emoji.present {
		c.Emoji = blankIsNull(fields.Emoji.text())
	}

	if fields.Color.present {
		c.Color = blankIsNull(fields.Color.text())
	}

	if fields.DefaultQueueID.present {
		c.DefaultQueueID = fields.DefaultQueueID.value
	}
}

// blankIsNull does what Buildkite does with an emoji or a color: it stores a blank one as null.
func blankIsNull(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}

	return &value
}

func (f *Fake) registerClusters() {
	const collection = "/v2/organizations/{organization}/clusters"

	f.handle("GET "+collection, func(w http.ResponseWriter, r *http.Request) {
		replyPage(w, r, f.clusters)
	})
	f.handle("POST "+collection, f.createCluster)
	f.handle("GET "+collection+"/{id}", f.withCluster(func(w http.ResponseWriter, _ *http.Request, cluster *Cluster) {
		reply(w, http.StatusOK, cluster)
	}))
	f.handle("PATCH "+collection+"/{id}", f.withCluster(updateCluster))
	f.handle("PUT "+collection+"/{id}", f.withCluster(updateCluster))
	f.handle("DELETE "+collection+"/{id}", f.withCluster(func(w http.ResponseWriter, _ *http.Request, cluster *Cluster) {
		f.removeCluster(cluster.ID)
		w.WriteHeader(http.StatusNoContent)
	}))
}

func (f *Fake) createCluster(w http.ResponseWriter, r *http.Request) {
	var fields clusterFields
	if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
		refuse(w, http.StatusBadRequest, "Request body is not valid JSON")

		return
	}

	if strings.TrimSpace(fields.Name.text()) == "" {
		refuse(w, http.StatusUnprocessableEntity, "Validation failed: Name can't be blank")

		return
	}

	cluster := f.newCluster(Cluster{})
	cluster.set(fields)
	reply(w, http.StatusCreated, cluster)
}

func updateCluster(w http.ResponseWriter, r *http.Request, cluster *Cluster) {
	var fields clusterFields
	if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
		refuse(w, http.StatusBadRequest, "Request body is not valid JSON")

		return
	}

	if fields.Name.present && strings.TrimSpace(fields.Name.text()) == "" {
		refuse(w, http.StatusUnprocessableEntity, "Validation failed: Name can't be blank")

		return
	}

	cluster.set(fields)
	reply(w, http.StatusOK, cluster)
}

func (f *Fake) withCluster(
	handler func(http.ResponseWriter, *http.Request, *Cluster),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cluster := f.findCluster(r.PathValue("id"))
		if cluster == nil {
			refuse(w, http.StatusNotFound, "No cluster found")

			return
		}

		handler(w, r, cluster)
	}
}

func (f *Fake) findCluster(id string) *Cluster {
	at := slices.IndexFunc(f.clusters, func(cluster *Cluster) bool { return cluster.ID == id })
	if at < 0 {
		return nil
	}

	return f.clusters[at]
}

func (f *Fake) removeCluster(id string) {
	f.clusters = slices.DeleteFunc(f.clusters, func(cluster *Cluster) bool { return cluster.ID == id })
}

func (f *Fake) newCluster(cluster Cluster) *Cluster {
	cluster.ID, cluster.GraphQLID = newIDs("Cluster")
	cluster.CreatedAt = f.clock.Now().UTC()
	f.clusters = append(f.clusters, &cluster)

	return &cluster
}

// AddCluster adds a cluster as if a person made it, and returns it with its IDs.
func (f *Fake) AddCluster(cluster Cluster) Cluster {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	return *f.newCluster(cluster)
}

// Clusters returns the clusters, in the order of their creation.
func (f *Fake) Clusters() []Cluster {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	clusters := make([]Cluster, 0, len(f.clusters))
	for _, cluster := range f.clusters {
		clusters = append(clusters, *cluster)
	}

	return clusters
}

// EditCluster changes a cluster as if a person did it, and reports if the cluster exists.
func (f *Fake) EditCluster(id string, edit func(*Cluster)) bool {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	cluster := f.findCluster(id)
	if cluster == nil {
		return false
	}

	edit(cluster)

	return true
}

// RemoveCluster deletes a cluster as if a person did it.
func (f *Fake) RemoveCluster(id string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	f.removeCluster(id)
}
