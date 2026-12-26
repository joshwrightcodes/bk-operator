// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"sync"

	"k8s.io/apimachinery/pkg/types"
)

// claims records which resource of one kind holds an external ID, or a key during a create. All workers
// share it, so two resources cannot take one object at the same time. A resource holds one claim.
type claims struct {
	mu     sync.Mutex
	owners map[string]types.NamespacedName
	held   map[types.NamespacedName]string
}

func newClaims() *claims {
	return &claims{owners: map[string]types.NamespacedName{}, held: map[types.NamespacedName]string{}}
}

func idClaim(externalID string) string { return "id:" + externalID }

func keyClaim(key string) string { return "key:" + key }

// hold replaces the claim of the owner. If another resource holds the new claim, the owner keeps the
// claim that it had, and hold returns false.
func (c *claims) hold(owner types.NamespacedName, claim string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	if holder, taken := c.owners[claim]; taken {
		return holder == owner
	}

	delete(c.owners, c.held[owner])
	c.owners[claim] = owner
	c.held[owner] = claim

	return true
}

// release drops the claim of the owner.
func (c *claims) release(owner types.NamespacedName) {
	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.owners, c.held[owner])
	delete(c.held, owner)
}
