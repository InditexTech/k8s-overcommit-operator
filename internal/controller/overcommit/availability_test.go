// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"testing"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	resources "github.com/InditexTech/k8s-overcommit-operator/internal/resources"
)

// A plain Go test: it runs without envtest, which is how the CI coverage job
// executes the package.
func TestSyncValidatingWebhookConfiguration(t *testing.T) {
	service := corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "svc", Namespace: "k8s-overcommit"}}
	certificate := resources.GenerateCertificateValidatingOvercommitClass(*resources.GenerateIssuer(), service)
	desired := resources.GenerateOvercommitClassValidatingWebhookConfiguration(appsv1.Deployment{}, service, *certificate)

	// A configuration written by a version without the Overcommit webhook,
	// with the CA injected by cert-manager and an annotation added by someone else.
	current := desired.DeepCopy()
	current.Webhooks = current.Webhooks[:1]
	current.Webhooks[0].ClientConfig.CABundle = []byte("ca")
	current.Annotations = map[string]string{"example.com/keep": "true"}

	if !syncValidatingWebhookConfiguration(current, desired) {
		t.Fatal("missing webhook and annotation not detected")
	}
	if len(current.Webhooks) != 2 || current.Webhooks[1].Name != "overcommit.overcommit.inditex.dev" {
		t.Errorf("webhooks = %v", current.Webhooks)
	}
	if string(current.Webhooks[0].ClientConfig.CABundle) != "ca" {
		t.Errorf("caBundle lost: %q", current.Webhooks[0].ClientConfig.CABundle)
	}
	if current.Annotations["example.com/keep"] != "true" ||
		current.Annotations["cert-manager.io/inject-ca-from"] != desired.Annotations["cert-manager.io/inject-ca-from"] {
		t.Errorf("annotations = %v", current.Annotations)
	}
	if syncValidatingWebhookConfiguration(current, desired) {
		t.Error("not converged after one sync")
	}

	noAnnotations := &admissionv1.ValidatingWebhookConfiguration{Webhooks: desired.Webhooks}
	if !syncValidatingWebhookConfiguration(noAnnotations, desired) || noAnnotations.Annotations == nil {
		t.Error("annotations not added to a configuration without any")
	}
}
