// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"context"
	"testing"

	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	overcommit "github.com/InditexTech/k8s-overcommit-operator/api/v1alphav1"
	"github.com/InditexTech/k8s-overcommit-operator/internal/resources"
)

// A plain Go test with the fake client: it runs without envtest, which is how
// the CI coverage job executes the package.
func TestReconcilePodDisruptionBudget(t *testing.T) {
	t.Setenv("POD_NAMESPACE", "k8s-overcommit")
	testScheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(testScheme); err != nil {
		t.Fatal(err)
	}
	if err := overcommit.AddToScheme(testScheme); err != nil {
		t.Fatal(err)
	}
	owner := &overcommit.OvercommitClass{ObjectMeta: metav1.ObjectMeta{Name: "high", UID: "uid-high"}}
	foreign := &policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Name: "foreign", Namespace: "k8s-overcommit"}}
	c := fake.NewClientBuilder().WithScheme(testScheme).WithObjects(foreign).Build()
	background := context.Background()
	name := "high-overcommit-webhook"
	key := client.ObjectKey{Name: name, Namespace: "k8s-overcommit"}

	cfg := &overcommit.DeploymentConfig{
		Replicas:            ptr.To(int32(3)),
		PodDisruptionBudget: &overcommit.PodDisruptionBudgetConfig{MaxUnavailable: ptr.To(intstr.FromInt32(1))},
	}
	reconcile := func(cfg *overcommit.DeploymentConfig) {
		t.Helper()
		desired := resources.GeneratePodDisruptionBudget(name, name, cfg)
		if err := ReconcilePodDisruptionBudget(background, c, testScheme, owner, name, "k8s-overcommit", desired); err != nil {
			t.Fatal(err)
		}
	}

	reconcile(cfg)
	budget := &policyv1.PodDisruptionBudget{}
	if err := c.Get(background, key, budget); err != nil {
		t.Fatalf("budget not created: %v", err)
	}
	if budget.Spec.MaxUnavailable.IntValue() != 1 || budget.Spec.Selector.MatchLabels["app"] != name {
		t.Errorf("unexpected spec: %+v", budget.Spec)
	}
	if len(budget.OwnerReferences) != 1 || budget.OwnerReferences[0].UID != "uid-high" {
		t.Errorf("owner references = %v", budget.OwnerReferences)
	}

	cfg.PodDisruptionBudget = &overcommit.PodDisruptionBudgetConfig{MinAvailable: ptr.To(intstr.FromString("50%"))}
	reconcile(cfg)
	if err := c.Get(background, key, budget); err != nil {
		t.Fatal(err)
	}
	if budget.Spec.MaxUnavailable != nil || budget.Spec.MinAvailable.String() != "50%" {
		t.Errorf("budget not updated: %+v", budget.Spec)
	}

	reconcile(&overcommit.DeploymentConfig{Replicas: ptr.To(int32(3))})
	if err := c.Get(background, key, budget); !apierrors.IsNotFound(err) {
		t.Errorf("budget not deleted after removing the block: %v", err)
	}
	// Deleting again is a no-op.
	reconcile(nil)

	// A budget the operator did not create is never deleted.
	if err := ReconcilePodDisruptionBudget(background, c, testScheme, owner, "foreign", "k8s-overcommit", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(background, client.ObjectKeyFromObject(foreign), &policyv1.PodDisruptionBudget{}); err != nil {
		t.Errorf("foreign budget deleted: %v", err)
	}
}
