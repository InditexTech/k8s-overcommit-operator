// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"slices"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

// ValidatingWebhooksChanged reports whether the webhooks stored in the API
// server differ from the generated ones in a field the operator sets.
//
// Fields the operator leaves to the API server defaults (matchPolicy,
// timeoutSeconds, rule scope, service port) are ignored, and so is
// clientConfig.caBundle, which the cert-manager cainjector writes: comparing
// it would make the operator and the cainjector overwrite each other on every
// reconcile.
func ValidatingWebhooksChanged(desired, current []admissionv1.ValidatingWebhook) bool {
	if len(desired) != len(current) {
		return true
	}
	for i := range desired {
		if validatingWebhookChanged(desired[i], current[i]) {
			return true
		}
	}
	return false
}

func validatingWebhookChanged(desired, current admissionv1.ValidatingWebhook) bool {
	return desired.Name != current.Name ||
		webhookServiceChanged(desired.ClientConfig, current.ClientConfig) ||
		webhookRulesChanged(desired.Rules, current.Rules) ||
		ptr.Deref(desired.FailurePolicy, admissionv1.Fail) != ptr.Deref(current.FailurePolicy, admissionv1.Fail) ||
		ptr.Deref(desired.SideEffects, "") != ptr.Deref(current.SideEffects, "") ||
		!slices.Equal(desired.AdmissionReviewVersions, current.AdmissionReviewVersions) ||
		selectorChanged(desired.ObjectSelector, current.ObjectSelector) ||
		selectorChanged(desired.NamespaceSelector, current.NamespaceSelector) ||
		!equality.Semantic.DeepEqual(desired.MatchConditions, current.MatchConditions)
}

func webhookServiceChanged(desired, current admissionv1.WebhookClientConfig) bool {
	if ptr.Deref(desired.URL, "") != ptr.Deref(current.URL, "") {
		return true
	}
	if desired.Service == nil || current.Service == nil {
		return (desired.Service == nil) != (current.Service == nil)
	}
	return desired.Service.Name != current.Service.Name ||
		desired.Service.Namespace != current.Service.Namespace ||
		ptr.Deref(desired.Service.Path, "") != ptr.Deref(current.Service.Path, "")
}

func webhookRulesChanged(desired, current []admissionv1.RuleWithOperations) bool {
	if len(desired) != len(current) {
		return true
	}
	for i := range desired {
		if !slices.Equal(desired[i].Operations, current[i].Operations) ||
			!slices.Equal(desired[i].APIGroups, current[i].APIGroups) ||
			!slices.Equal(desired[i].APIVersions, current[i].APIVersions) ||
			!slices.Equal(desired[i].Resources, current[i].Resources) {
			return true
		}
	}
	return false
}

// selectorChanged compares two selectors treating nil as the empty selector,
// which is what the API server stores for an unset one.
func selectorChanged(desired, current *metav1.LabelSelector) bool {
	if desired == nil {
		desired = &metav1.LabelSelector{}
	}
	if current == nil {
		current = &metav1.LabelSelector{}
	}
	return !equality.Semantic.DeepEqual(desired, current)
}

// WithCABundles returns the desired webhooks carrying the caBundle that the
// current webhook with the same name already has, so that replacing the
// webhooks does not drop the CA injected by cert-manager.
func WithCABundles(desired, current []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
	bundles := make(map[string][]byte, len(current))
	for _, webhook := range current {
		bundles[webhook.Name] = webhook.ClientConfig.CABundle
	}
	merged := make([]admissionv1.ValidatingWebhook, len(desired))
	for i, webhook := range desired {
		merged[i] = *webhook.DeepCopy()
		if bundle, ok := bundles[webhook.Name]; ok && len(merged[i].ClientConfig.CABundle) == 0 {
			merged[i].ClientConfig.CABundle = bundle
		}
	}
	return merged
}
