// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
)

// saveTimeout is how long the operator tries to save the ID of a new object, also while it stops.
const saveTimeout = 15 * time.Second

// create makes the object in Buildkite. Buildkite has no idempotency key, so the status first records
// that a create starts. Whatever happens next, a later pass finds the record and looks for the object.
func (p *pass[R, O]) create(ctx context.Context) error {
	key := p.adapter.Key(p.resource)

	if !p.claims.hold(p.owner, keyClaim(key)) {
		return p.conflict()
	}

	ctx = buildkite.WithClass(ctx, buildkite.ClassChange)
	search, date := p.captureDate(ctx)

	matches, err := p.adapter.Find(search, p.declared(), key)
	if err != nil {
		return remote(err)
	}

	if len(matches) > 0 {
		// The message gives no ID and no value, because the object can belong to another team.
		return stop(0, v1alpha1.ReasonAlreadyExists,
			"Buildkite has an object with the key %q already. Choose another one, or set spec.externalID to adopt it.", key)
	}

	if date().IsZero() {
		return errors.New("the response of Buildkite has no date, and an interrupted create needs it")
	}

	status := p.resource.Managed()
	status.PendingCreate = &v1alpha1.PendingCreate{
		AttemptID: string(uuid.NewUUID()),
		Key:       key,
		Time:      metav1.NewTime(date()),
	}

	if err := p.save(ctx); err != nil {
		return err
	}

	object, err := p.adapter.Create(ctx, p.declared())

	switch buildkite.OutcomeOf(err) {
	case buildkite.OutcomeDone:
	case buildkite.OutcomeNothing:
		p.resource.Managed().PendingCreate = nil

		return remote(err)
	default:
		log.FromContext(ctx).Error(err, "the result of the create is not known")

		return p.searching()
	}

	return p.created(ctx, object)
}

// created saves the new object, and then finishes it.
func (p *pass[R, O]) created(ctx context.Context, object O) error {
	externalID := p.adapter.Identify(object).ExternalID
	if externalID == "" {
		return p.searching()
	}

	at := p.Clock.Now()
	p.wrote(externalID)

	if err := p.saveCreated(ctx, object); err != nil {
		return err
	}

	// No other resource can hold the ID, because Buildkite made it a moment ago.
	if !p.claims.hold(p.owner, idClaim(externalID)) {
		return p.conflict()
	}

	p.event(corev1.EventTypeNormal, "Created", "Create", "Created the Buildkite object %s.", externalID)

	// A create cannot set every field of some kinds.
	return p.sync(ctx, object, at)
}

// saveCreated writes the ID of a new object into the status. A lost ID needs a search, and for some
// kinds a person, so this tries again after a conflict, and also when the operator is told to stop.
func (p *pass[R, O]) saveCreated(ctx context.Context, object O) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()

	attempt := p.resource.Managed().PendingCreate.AttemptID

	p.connect(object, v1alpha1.OwnershipCreated)

	var last error

	err := wait.PollUntilContextCancel(ctx, 200*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		if last = p.save(ctx); last == nil {
			return true, nil
		}

		fresh := p.New()
		if err := p.Uncached.Get(ctx, client.ObjectKeyFromObject(p.resource), fresh); err != nil {
			last = err

			return false, client.IgnoreNotFound(err)
		}

		pending := fresh.Managed().PendingCreate
		if fresh.GetUID() != p.resource.GetUID() || pending == nil || pending.AttemptID != attempt {
			return false, fmt.Errorf("another process handled the create %s", attempt)
		}

		p.resource = fresh
		p.connect(object, v1alpha1.OwnershipCreated)

		return false, nil
	})
	if err != nil {
		return fmt.Errorf("save the ID %s of the new object: %w", p.adapter.Identify(object).ExternalID, errors.Join(err, last))
	}

	return nil
}

func (p *pass[R, O]) searching() error {
	return stop(recoveryRetry, v1alpha1.ReasonCreateUncertain,
		"The operator does not know yet if Buildkite created the object, and it searches for it.")
}

// recover finds out what happened to a create whose result was not saved. It returns nil when the
// status has the object, or when nothing was created. The argument is the problem of a reference without
// which the search is not possible.
func (p *pass[R, O]) recover(ctx context.Context, missing error) error {
	pending := p.resource.Managed().PendingCreate

	if !p.claims.hold(p.owner, keyClaim(pending.Key)) {
		return p.conflict()
	}

	p.settled = false

	if p.resource.GetAnnotations()[v1alpha1.RetryCreateAnnotation] == pending.AttemptID {
		return p.forget(ctx)
	}

	if missing != nil {
		return missing
	}

	search, date := p.captureDate(buildkite.WithClass(ctx, buildkite.ClassRecovery))

	matches, err := p.adapter.Find(search, p.declared(), pending.Key)
	if err != nil {
		return remote(err)
	}

	var (
		created []O
		names   []string
		unknown bool
	)

	for _, match := range matches {
		identity := p.adapter.Identify(match)
		unknown = unknown || identity.CreatedAt.IsZero()

		// The record has whole seconds, rounded down, so an object of the same second counts as new.
		if identity.CreatedAt.IsZero() || !identity.CreatedAt.Before(pending.Time.Time) {
			created = append(created, match)
			names = append(names, identity.ExternalID)
		}
	}

	switch {
	case len(created) == 1 && !unknown:
		return p.recovered(ctx, created[0])
	case len(created) == 0 && date().Sub(pending.Time.Time) >= recoveryDelay:
		return p.forget(ctx)
	case len(created) == 0:
		return p.searching()
	default:
		return stop(refusedRetry, v1alpha1.ReasonCreateUncertain,
			"The result of the create %s is not known, and these objects have its key: %s. Check them in Buildkite, "+
				"and then set the annotation %s to %s.",
			pending.AttemptID, strings.Join(names, ", "), v1alpha1.RetryCreateAnnotation, pending.AttemptID)
	}
}

func (p *pass[R, O]) recovered(ctx context.Context, object O) error {
	externalID := p.adapter.Identify(object).ExternalID

	if !p.claims.hold(p.owner, idClaim(externalID)) {
		return p.conflict()
	}

	p.connect(object, v1alpha1.OwnershipCreated)

	if err := p.save(ctx); err != nil {
		return err
	}

	p.event(corev1.EventTypeNormal, "Created", "Create", "Found the Buildkite object %s of an interrupted create.", externalID)

	return nil
}

// forget removes the record of a create that made nothing.
func (p *pass[R, O]) forget(ctx context.Context) error {
	p.resource.Managed().PendingCreate = nil

	return p.save(ctx)
}
