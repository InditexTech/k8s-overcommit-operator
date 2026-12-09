// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"maps"
	"os"
	"slices"

	overcommit "github.com/InditexTech/k8s-overcommit-operator/api/v1alphav1"
	appsv1 "k8s.io/api/apps/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

// Names of the Deployments created from the Overcommit CR. Their
// PodDisruptionBudgets share the name.
const (
	PodValidatingWebhookName   = "k8s-overcommit-pod-validating-webhook"
	ClassValidatingWebhookName = "k8s-overcommit-class-validating-webhook"
	ClassControllerName        = "k8s-overcommit-overcommitclass-controller"
	// ClassControllerAppLabel is the app label of the class controller pods,
	// which differs from its Deployment name.
	ClassControllerAppLabel = "overcommit-controller"
	// ManagedByLabelKey and ManagedByLabelValue mark the PodDisruptionBudgets
	// the operator creates, so that it only ever deletes its own.
	ManagedByLabelKey   = "app.kubernetes.io/managed-by"
	ManagedByLabelValue = "k8s-overcommit-operator"
)

// podTemplateLabels returns a copy of the user labels with the app label set.
// The copy matters: the Overcommit generators used to write the app label
// into the map of the CR itself, which is shared by the three Deployments it
// owns.
func podTemplateLabels(userLabels map[string]string, appLabel string) map[string]string {
	labels := maps.Clone(userLabels)
	if labels == nil {
		labels = map[string]string{}
	}
	labels[overcommit.AppLabelKey] = appLabel
	return labels
}

// applyDeploymentConfig sets the replicas, topology spread constraints and
// affinity of a generated Deployment from the DeploymentConfig of its owner.
// A nil config keeps the historical behaviour: one replica, no spread, no
// affinity.
func applyDeploymentConfig(deployment *appsv1.Deployment, cfg *overcommit.DeploymentConfig, appLabel string) {
	deployment.Spec.Replicas = ptr.To(cfg.GetReplicas())
	if cfg == nil {
		return
	}
	deployment.Spec.Template.Spec.TopologySpreadConstraints = overcommit.CompleteTopologySpreadConstraints(cfg.TopologySpreadConstraints, appLabel)
	deployment.Spec.Template.Spec.Affinity = cfg.Affinity.DeepCopy()
}

// GeneratePodDisruptionBudget returns the PodDisruptionBudget of a managed
// Deployment, or nil when the config does not ask for one. The selector is
// always the app label of the Deployment, so a budget can never cover the
// pods of another Deployment.
func GeneratePodDisruptionBudget(name, appLabel string, cfg *overcommit.DeploymentConfig) *policyv1.PodDisruptionBudget {
	if cfg == nil || cfg.PodDisruptionBudget == nil {
		return nil
	}
	budget := cfg.PodDisruptionBudget
	return &policyv1.PodDisruptionBudget{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: os.Getenv("POD_NAMESPACE"),
			Labels: map[string]string{
				overcommit.AppLabelKey: appLabel,
				ManagedByLabelKey:      ManagedByLabelValue,
			},
		},
		Spec: policyv1.PodDisruptionBudgetSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{overcommit.AppLabelKey: appLabel},
			},
			MinAvailable:               copyPtr(budget.MinAvailable),
			MaxUnavailable:             copyPtr(budget.MaxUnavailable),
			UnhealthyPodEvictionPolicy: copyPtr(budget.UnhealthyPodEvictionPolicy),
		},
	}
}

// copyPtr returns a pointer to a copy of the value, or nil.
func copyPtr[T any](value *T) *T {
	if value == nil {
		return nil
	}
	return ptr.To(*value)
}

// SyncDeploymentAvailability copies into current the fields of desired that
// the DeploymentConfig controls (replicas, topology spread constraints,
// affinity) and the arguments of the first container, and reports whether
// anything changed. The reconcilers only update a few fields of an existing
// Deployment; without this, a change in the CR would only reach Deployments
// created afterwards.
//
// Values are compared semantically, with a nil replica count equal to one,
// so that an unchanged spec never produces an update.
func SyncDeploymentAvailability(current, desired *appsv1.Deployment) bool {
	changed := false
	if ptr.Deref(current.Spec.Replicas, overcommit.DefaultReplicas) != ptr.Deref(desired.Spec.Replicas, overcommit.DefaultReplicas) {
		current.Spec.Replicas = desired.Spec.Replicas
		changed = true
	}
	currentPod, desiredPod := &current.Spec.Template.Spec, &desired.Spec.Template.Spec
	if !equality.Semantic.DeepEqual(currentPod.TopologySpreadConstraints, desiredPod.TopologySpreadConstraints) {
		currentPod.TopologySpreadConstraints = desiredPod.TopologySpreadConstraints
		changed = true
	}
	if !equality.Semantic.DeepEqual(currentPod.Affinity, desiredPod.Affinity) {
		currentPod.Affinity = desiredPod.Affinity
		changed = true
	}
	if len(currentPod.Containers) > 0 && len(desiredPod.Containers) > 0 &&
		!slices.Equal(currentPod.Containers[0].Args, desiredPod.Containers[0].Args) {
		currentPod.Containers[0].Args = desiredPod.Containers[0].Args
		changed = true
	}
	return changed
}
