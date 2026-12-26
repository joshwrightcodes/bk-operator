// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package ledger_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/joshwrightcodes/bk-operator/internal/ledger"
)

const namespace = "bk-operator"

var start = time.Date(2026, 12, 26, 9, 0, 30, 0, time.UTC)

func reserve(t *testing.T, deletions *ledger.Deletions, object string, limit int) bool {
	t.Helper()

	allowed, err := deletions.Reserve(t.Context(), object, limit)
	if err != nil {
		t.Fatal(err)
	}

	return allowed
}

func TestTheLimitHoldsAcrossARestartUntilTheHourIsOver(t *testing.T) {
	cluster := fake.NewClientBuilder().Build()
	clock := testclock.NewFakePassiveClock(start)
	deletions := ledger.NewDeletions(cluster, namespace, clock)

	for i := range 3 {
		if !reserve(t, deletions, fmt.Sprint(i), 3) {
			t.Fatalf("deletion %d is held below the limit", i)
		}
	}

	if reserve(t, deletions, "3", 3) {
		t.Error("the fourth deletion passes a limit of 3")
	}

	restarted := ledger.NewDeletions(cluster, namespace, clock)

	clock.SetTime(start.Add(59*time.Minute + 59*time.Second))

	if reserve(t, restarted, "3", 3) {
		t.Error("a restart resets the count")
	}

	clock.SetTime(start.Add(61 * time.Minute))

	if !reserve(t, restarted, "3", 3) {
		t.Error("the deletion is still held after an hour")
	}
}

func TestASecondAttemptCountsOnceAndARefusedOneDoesNotCount(t *testing.T) {
	deletions := ledger.NewDeletions(fake.NewClientBuilder().Build(), namespace, testclock.NewFakePassiveClock(start))

	for range 2 {
		if !reserve(t, deletions, "a", 1) {
			t.Fatal("an attempt for the first object is held")
		}
	}

	if reserve(t, deletions, "b", 1) {
		t.Fatal("the limit has no effect")
	}

	if err := deletions.Release(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}

	if !reserve(t, deletions, "b", 1) {
		t.Error("a released reservation still counts")
	}
}

func TestALimitOfZeroStopsADeletionThatHasAReservation(t *testing.T) {
	deletions := ledger.NewDeletions(fake.NewClientBuilder().Build(), namespace, testclock.NewFakePassiveClock(start))

	if !reserve(t, deletions, "a", 1) || reserve(t, deletions, "a", 0) {
		t.Error("a limit of 0 does not stop every deletion")
	}
}

func TestACountThatNobodyCanReadStopsTheDeletions(t *testing.T) {
	for _, text := range []string{"nonsense", `{"yesterday": 3}`} {
		cluster := fake.NewClientBuilder().WithObjects(&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "bk-operator-deletions"},
			Data:       map[string]string{"minutes": text},
		}).Build()

		allowed, err := ledger.NewDeletions(cluster, namespace, testclock.NewFakePassiveClock(start)).
			Reserve(t.Context(), "a", 50)
		if allowed || err == nil {
			t.Errorf("with the count %q: allowed = %t, err = %v", text, allowed, err)
		}
	}
}

func TestTheInstallKeepsItsOrganization(t *testing.T) {
	cluster := fake.NewClientBuilder().Build()

	for range 2 {
		if err := ledger.CheckOrganization(t.Context(), cluster, namespace, "org-1"); err != nil {
			t.Fatal(err)
		}
	}

	err := ledger.CheckOrganization(t.Context(), cluster, namespace, "org-2")
	if err == nil || !strings.Contains(err.Error(), "org-1") {
		t.Errorf("err = %v, want one that names the recorded organization", err)
	}

	var record corev1.ConfigMap

	key := client.ObjectKey{Namespace: namespace, Name: "bk-operator-organization"}
	if err := cluster.Get(t.Context(), key, &record); err != nil || record.Data["id"] != "org-1" {
		t.Errorf("the record is %v, %v", record.Data, err)
	}

	if err := ledger.CheckOrganization(t.Context(), cluster, namespace, ""); err == nil {
		t.Error("an organization without an ID passes")
	}
}
