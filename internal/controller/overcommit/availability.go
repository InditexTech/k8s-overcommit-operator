// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"os"

	admissionv1 "k8s.io/api/admissionregistration/v1"

	overcommitv1 "github.com/InditexTech/k8s-overcommit-operator/api/v1alphav1"
	resources "github.com/InditexTech/k8s-overcommit-operator/internal/resources"
	"github.com/InditexTech/k8s-overcommit-operator/internal/utils"
)

// reconcilePodDisruptionBudget creates, updates or deletes the
// PodDisruptionBudget of one of the Deployments owned by the Overcommit,
// following its DeploymentConfig.
func (r *OvercommitReconciler) reconcilePodDisruptionBudget(ctx context.Context, owner *overcommitv1.Overcommit,
	name, appLabel string, cfg *overcommitv1.DeploymentConfig) error {
	desired := resources.GeneratePodDisruptionBudget(name, appLabel, cfg)
	if err := utils.ReconcilePodDisruptionBudget(ctx, r.Client, r.Scheme, owner, name, os.Getenv("POD_NAMESPACE"), desired); err != nil {
		logger.Error(err, "Failed to reconcile PodDisruptionBudget", "name", name)
		return err
	}
	return nil
}

// syncValidatingWebhookConfiguration brings an existing
// ValidatingWebhookConfiguration in line with the generated one and reports
// whether it changed. Annotations the operator does not set are kept, and so
// is the caBundle injected by cert-manager.
func syncValidatingWebhookConfiguration(current, desired *admissionv1.ValidatingWebhookConfiguration) bool {
	changed := false
	for key, value := range desired.Annotations {
		if current.Annotations[key] != value {
			if current.Annotations == nil {
				current.Annotations = map[string]string{}
			}
			current.Annotations[key] = value
			changed = true
		}
	}
	if resources.ValidatingWebhooksChanged(desired.Webhooks, current.Webhooks) {
		current.Webhooks = resources.WithCABundles(desired.Webhooks, current.Webhooks)
		changed = true
	}
	return changed
}
