// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package v1alphav1

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation/field"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

var overcommitlog = logf.Log.WithName("overcommit-resource")

// OvercommitValidator validates the Overcommit singleton.
//
// The webhook is served by the k8s-overcommit-class-validating-webhook
// Deployment, which is itself created from the Overcommit CR, so its
// configuration uses failurePolicy Ignore: with Fail, a broken class
// validating webhook would reject the very edit that fixes it. The CRD
// schema keeps enforcing the rules it can express while the webhook is down,
// and on the first creation of the Overcommit, when the webhook does not
// exist yet.
//
// +kubebuilder:object:generate=false
type OvercommitValidator struct{}

// SetupWebhookWithManager registers the Overcommit validating webhook.
func (r *Overcommit) SetupWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, r).
		WithValidator(&OvercommitValidator{}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-overcommit-inditex-dev-v1alphav1-overcommit,mutating=false,failurePolicy=ignore,sideEffects=None,groups=overcommit.inditex.dev,resources=overcommits,verbs=create;update,versions=v1alphav1,name=overcommit.inditex.dev,admissionReviewVersions=v1

// ValidateCreate validates a new Overcommit.
func (v *OvercommitValidator) ValidateCreate(ctx context.Context, overcommitObject *Overcommit) (admission.Warnings, error) {
	overcommitlog.Info("validate create", "name", overcommitObject.Name)
	return ValidateOvercommit(overcommitObject)
}

// ValidateUpdate validates an updated Overcommit.
func (v *OvercommitValidator) ValidateUpdate(ctx context.Context, oldOvercommit *Overcommit, newOvercommit *Overcommit) (admission.Warnings, error) {
	overcommitlog.Info("validate update", "name", newOvercommit.Name)
	return ValidateOvercommit(newOvercommit)
}

// ValidateDelete allows every deletion.
func (v *OvercommitValidator) ValidateDelete(ctx context.Context, overcommitObject *Overcommit) (admission.Warnings, error) {
	return nil, nil
}

// ValidateOvercommit validates the Deployment configurations of an Overcommit.
func ValidateOvercommit(overcommitObject *Overcommit) (admission.Warnings, error) {
	specPath := field.NewPath("spec")
	configs := []struct {
		name string
		cfg  *DeploymentConfig
	}{
		{"podValidatingWebhook", overcommitObject.Spec.PodValidatingWebhook},
		{"classValidatingWebhook", overcommitObject.Spec.ClassValidatingWebhook},
		{"classController", overcommitObject.Spec.ClassController},
	}
	var allErrs field.ErrorList
	var warnings admission.Warnings
	for _, c := range configs {
		errs, warns := ValidateDeploymentConfig(c.cfg, specPath.Child(c.name))
		allErrs = append(allErrs, errs...)
		warnings = append(warnings, warns...)
	}
	if len(allErrs) > 0 {
		return warnings, apierrors.NewInvalid(GroupVersion.WithKind("Overcommit").GroupKind(), overcommitObject.Name, allErrs)
	}
	return warnings, nil
}
