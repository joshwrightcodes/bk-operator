// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package ledger keeps two facts of an install in ConfigMaps, so that a restart does not lose them: how
// many objects the operator deleted in the last hour, and which organization it manages.
package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	deletionsName    = "bk-operator-deletions"
	deletionsKey     = "minutes"
	organizationName = "bk-operator-organization"
	organizationKey  = "id"

	window = time.Hour
)

// Deletions counts the deletions of the install. Leader election keeps one process active, so a mutex
// is enough for the order, and the resource version of the ConfigMap finds a second writer.
type Deletions struct {
	client    client.Client
	namespace string
	clock     clock.PassiveClock

	mu sync.Mutex
	// reserved holds the objects that already count, so that a second attempt does not count again.
	reserved map[string]time.Time
}

// NewDeletions returns the count in the namespace. The client must read from the API server and not
// from a cache.
func NewDeletions(uncached client.Client, namespace string, clock clock.PassiveClock) *Deletions {
	return &Deletions{client: uncached, namespace: namespace, clock: clock, reserved: map[string]time.Time{}}
}

// Reserve counts the deletion of the object, before it happens. If the limit is reached, it counts
// nothing and returns false.
func (d *Deletions) Reserve(ctx context.Context, object string, limit int) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if limit <= 0 {
		return false, nil
	}

	now := d.clock.Now()
	for other, at := range d.reserved {
		if now.Sub(at) >= window {
			delete(d.reserved, other)
		}
	}

	if _, ok := d.reserved[object]; ok {
		return true, nil
	}

	allowed := false

	err := d.change(ctx, now, func(minutes map[string]int) bool {
		total := 0
		for _, count := range minutes {
			total += count
		}

		allowed = total < limit
		if allowed {
			minutes[minute(now)]++
		}

		return allowed
	})
	if err != nil || !allowed {
		return false, err
	}

	d.reserved[object] = now

	return true, nil
}

// Release takes the reservation of an object back, when Buildkite refused its deletion.
func (d *Deletions) Release(ctx context.Context, object string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	at, ok := d.reserved[object]
	if !ok {
		return nil
	}

	err := d.change(ctx, d.clock.Now(), func(minutes map[string]int) bool {
		if minutes[minute(at)] == 0 {
			return false
		}

		minutes[minute(at)]--

		return true
	})
	if err != nil {
		return err
	}

	delete(d.reserved, object)

	return nil
}

// change reads the count of each minute, drops the minutes that are older than the window, and writes
// the count when the function asks for it.
func (d *Deletions) change(ctx context.Context, now time.Time, edit func(map[string]int) bool) error {
	record := corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: d.namespace, Name: deletionsName}}

	err := d.client.Get(ctx, client.ObjectKeyFromObject(&record), &record)
	missing := apierrors.IsNotFound(err)

	if err != nil && !missing {
		return fmt.Errorf("read the count of the deletions: %w", err)
	}

	stored := map[string]int{}
	if text := record.Data[deletionsKey]; text != "" {
		if err := json.Unmarshal([]byte(text), &stored); err != nil {
			// A guess here could allow a mass deletion, so a person has to look.
			return fmt.Errorf("the count of the deletions in ConfigMap %s is not valid: %w", deletionsName, err)
		}
	}

	minutes := map[string]int{}

	for text, count := range stored {
		start, err := time.Parse(time.RFC3339, text)
		if err != nil {
			return fmt.Errorf("the count of the deletions in ConfigMap %s is not valid: %w", deletionsName, err)
		}

		// A deletion can be at the end of its minute, so the minute counts until its end leaves the window.
		if count > 0 && now.Sub(start.Add(time.Minute)) < window {
			minutes[text] = count
		}
	}

	if !edit(minutes) {
		return nil
	}

	text, err := json.Marshal(minutes)
	if err != nil {
		return err
	}

	record.Data = map[string]string{deletionsKey: string(text)}

	if missing {
		err = d.client.Create(ctx, &record)
	} else {
		err = d.client.Update(ctx, &record)
	}

	if err != nil {
		return fmt.Errorf("write the count of the deletions: %w", err)
	}

	return nil
}

func minute(at time.Time) string {
	return at.UTC().Truncate(time.Minute).Format(time.RFC3339)
}

// CheckOrganization records the ID of the organization at the first start. At a later start, it fails
// if the ID is another one, because each resource would then look for its object in the wrong place.
func CheckOrganization(ctx context.Context, uncached client.Client, namespace, id string) error {
	if id == "" {
		return fmt.Errorf("buildkite returned no ID for the organization")
	}

	record := corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: organizationName},
		Data:       map[string]string{organizationKey: id},
	}

	err := uncached.Create(ctx, &record)
	if err == nil {
		return nil
	}

	if !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("record the organization: %w", err)
	}

	if err := uncached.Get(ctx, client.ObjectKeyFromObject(&record), &record); err != nil {
		return fmt.Errorf("read the recorded organization: %w", err)
	}

	if recorded := record.Data[organizationKey]; recorded != id {
		return fmt.Errorf("the settings name the organization with the ID %s, but this install manages the one "+
			"with the ID %q (ConfigMap %s)", id, recorded, organizationName)
	}

	return nil
}
