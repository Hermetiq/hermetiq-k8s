/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

// Reconcile seeds its working status from worker.Status and mutates conditions
// in place via setCondition. If that seed aliased worker.Status.Conditions (a
// slice), the mutation would also change worker.Status — and patchStatus's
// client.MergeFrom(worker.DeepCopy()) base, captured after the mutation, would
// then see no condition diff and never persist the update (Ready stuck stale).
// The seed must be a deep copy so worker.Status stays pristine as the patch base.
func TestStatusSeedDoesNotAliasConditions(t *testing.T) {
	worker := &bbv1.RbeWorker{
		Status: bbv1.RbeWorkerStatus{
			Conditions: []metav1.Condition{{
				Type:   conditionReady,
				Status: metav1.ConditionFalse,
				Reason: "WaitingForReplicas",
			}},
		},
	}

	// Exercise the real seed used by Reconcile, then mutate as reconcile does.
	status := seedStatus(worker)
	setCondition(&status, conditionReady, metav1.ConditionTrue, "Ready", "ok", 1)

	// The working copy reflects the new value.
	if got := meta.FindStatusCondition(status.Conditions, conditionReady); got == nil || got.Status != metav1.ConditionTrue {
		t.Fatalf("working status should have Ready=True, got %+v", got)
	}
	// The original worker.Status must be untouched, so it remains a valid patch
	// base whose diff against the working status still includes the condition.
	if got := meta.FindStatusCondition(worker.Status.Conditions, conditionReady); got == nil || got.Status != metav1.ConditionFalse {
		t.Fatalf("worker.Status must stay Ready=False (unaliased) to serve as the MergeFrom base; got %+v", got)
	}
}
