// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"context"

	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/InditexTech/k8s-overcommit-operator/internal/resources"
)

// ReconcilePodDisruptionBudget makes the PodDisruptionBudget called name in
// namespace match desired. A nil desired budget means the owner no longer asks
// for one: the budget is deleted if the operator created it, and left alone
// otherwise.
func ReconcilePodDisruptionBudget(ctx context.Context, c client.Client, scheme *runtime.Scheme, owner client.Object,
	name, namespace string, desired *policyv1.PodDisruptionBudget) error {
	if desired == nil {
		return deleteManagedPodDisruptionBudget(ctx, c, name, namespace)
	}
	budget := &policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, c, budget, func() error {
		if budget.Labels == nil {
			budget.Labels = map[string]string{}
		}
		for key, value := range desired.Labels {
			budget.Labels[key] = value
		}
		budget.Spec.Selector = desired.Spec.Selector
		budget.Spec.MinAvailable = desired.Spec.MinAvailable
		budget.Spec.MaxUnavailable = desired.Spec.MaxUnavailable
		budget.Spec.UnhealthyPodEvictionPolicy = desired.Spec.UnhealthyPodEvictionPolicy
		return controllerutil.SetControllerReference(owner, budget, scheme)
	})
	return err
}

func deleteManagedPodDisruptionBudget(ctx context.Context, c client.Client, name, namespace string) error {
	budget := &policyv1.PodDisruptionBudget{}
	if err := c.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, budget); err != nil {
		return client.IgnoreNotFound(err)
	}
	if budget.Labels[resources.ManagedByLabelKey] != resources.ManagedByLabelValue {
		return nil
	}
	return client.IgnoreNotFound(c.Delete(ctx, budget))
}
