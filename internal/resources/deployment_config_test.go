// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"slices"
	"testing"

	overcommit "github.com/InditexTech/k8s-overcommit-operator/api/v1alphav1"
	admissionv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

func haDeploymentConfig() *overcommit.DeploymentConfig {
	return &overcommit.DeploymentConfig{
		Replicas: ptr.To(int32(3)),
		TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
			{MaxSkew: 1, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway},
		},
		Affinity: &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
			PreferredDuringSchedulingIgnoredDuringExecution: []corev1.PreferredSchedulingTerm{{
				Weight:     50,
				Preference: corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "infra", Operator: corev1.NodeSelectorOpExists}}},
			}},
		}},
		PodDisruptionBudget: &overcommit.PodDisruptionBudgetConfig{
			MaxUnavailable:             ptr.To(intstr.FromInt32(1)),
			UnhealthyPodEvictionPolicy: ptr.To(policyv1.AlwaysAllow),
		},
	}
}

// assertAvailability checks the fields applyDeploymentConfig is responsible for.
func assertAvailability(t *testing.T, deployment *appsv1.Deployment, replicas int32, appLabel string, withConfig bool) {
	t.Helper()
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != replicas {
		t.Errorf("%s: replicas = %v, want %d", deployment.Name, deployment.Spec.Replicas, replicas)
	}
	pod := deployment.Spec.Template.Spec
	if !withConfig {
		if pod.TopologySpreadConstraints != nil || pod.Affinity != nil {
			t.Errorf("%s: spread or affinity set without config: %v %v", deployment.Name, pod.TopologySpreadConstraints, pod.Affinity)
		}
		return
	}
	if len(pod.TopologySpreadConstraints) != 1 {
		t.Fatalf("%s: got %d spread constraints, want 1", deployment.Name, len(pod.TopologySpreadConstraints))
	}
	constraint := pod.TopologySpreadConstraints[0]
	if constraint.LabelSelector == nil || constraint.LabelSelector.MatchLabels["app"] != appLabel {
		t.Errorf("%s: spread selector = %v, want app=%s", deployment.Name, constraint.LabelSelector, appLabel)
	}
	if deployment.Spec.Template.Labels["app"] != appLabel {
		t.Errorf("%s: the spread selects app=%s but the pods are labelled %v", deployment.Name, appLabel, deployment.Spec.Template.Labels)
	}
	if !slices.Equal(constraint.MatchLabelKeys, []string{appsv1.DefaultDeploymentUniqueLabelKey}) {
		t.Errorf("%s: matchLabelKeys = %v", deployment.Name, constraint.MatchLabelKeys)
	}
	if pod.Affinity == nil || pod.Affinity.NodeAffinity == nil {
		t.Errorf("%s: affinity not copied", deployment.Name)
	}
}

func TestCreateDeploymentAppliesWebhookConfig(t *testing.T) {
	class := overcommit.OvercommitClass{ObjectMeta: metav1.ObjectMeta{Name: "high"}}
	assertAvailability(t, CreateDeployment(class), 1, "high-overcommit-webhook", false)

	class.Spec.Webhook = haDeploymentConfig()
	deployment := CreateDeployment(class)
	assertAvailability(t, deployment, 3, "high-overcommit-webhook", true)
	if deployment.Spec.Template.Spec.Affinity == class.Spec.Webhook.Affinity {
		t.Errorf("affinity shares memory with the class")
	}
}

func TestOvercommitGeneratorsApplyTheirOwnBlock(t *testing.T) {
	base := overcommit.Overcommit{ObjectMeta: metav1.ObjectMeta{Name: "cluster"}}
	assertAvailability(t, GeneratePodValidatingDeployment(base), 1, PodValidatingWebhookName, false)
	assertAvailability(t, GenerateOvercommitClassValidatingDeployment(base), 1, ClassValidatingWebhookName, false)
	assertAvailability(t, GenerateOvercommitClassControllerDeployment(base), 1, ClassControllerAppLabel, false)

	configured := *base.DeepCopy()
	configured.Spec.PodValidatingWebhook = haDeploymentConfig()
	configured.Spec.ClassValidatingWebhook = haDeploymentConfig()
	configured.Spec.ClassValidatingWebhook.Replicas = ptr.To(int32(2))
	configured.Spec.ClassController = haDeploymentConfig()
	configured.Spec.ClassController.Replicas = ptr.To(int32(4))
	assertAvailability(t, GeneratePodValidatingDeployment(configured), 3, PodValidatingWebhookName, true)
	assertAvailability(t, GenerateOvercommitClassValidatingDeployment(configured), 2, ClassValidatingWebhookName, true)
	assertAvailability(t, GenerateOvercommitClassControllerDeployment(configured), 4, ClassControllerAppLabel, true)
}

func TestClassControllerRunsWithLeaderElection(t *testing.T) {
	deployment := GenerateOvercommitClassControllerDeployment(overcommit.Overcommit{})
	if !slices.Contains(deployment.Spec.Template.Spec.Containers[0].Args, "--leader-elect=true") {
		t.Errorf("args = %v, want --leader-elect=true", deployment.Spec.Template.Spec.Containers[0].Args)
	}
}

func TestClassValidatingWebhookServesOvercommit(t *testing.T) {
	deployment := GenerateOvercommitClassValidatingDeployment(overcommit.Overcommit{})
	if !slices.Contains(deployment.Spec.Template.Spec.Containers[0].Env,
		corev1.EnvVar{Name: "ENABLE_OVERCOMMIT_VALIDATING_WEBHOOK", Value: "true"}) {
		t.Errorf("env = %v, want ENABLE_OVERCOMMIT_VALIDATING_WEBHOOK=true", deployment.Spec.Template.Spec.Containers[0].Env)
	}

	configuration := GenerateOvercommitClassValidatingWebhookConfiguration(*deployment, corev1.Service{}, *GenerateCertificateValidatingOvercommitClass(*GenerateIssuer(), corev1.Service{}))
	if len(configuration.Webhooks) != 2 {
		t.Fatalf("got %d webhooks, want 2", len(configuration.Webhooks))
	}
	webhook := configuration.Webhooks[1]
	if webhook.Name != "overcommit.overcommit.inditex.dev" ||
		*webhook.FailurePolicy != admissionv1.Ignore ||
		*webhook.ClientConfig.Service.Path != "/validate-overcommit-inditex-dev-v1alphav1-overcommit" ||
		!slices.Equal(webhook.Rules[0].Resources, []string{"overcommits"}) {
		t.Errorf("unexpected Overcommit webhook: %+v", webhook)
	}
	if *configuration.Webhooks[0].FailurePolicy != admissionv1.Fail {
		t.Errorf("the OvercommitClass webhook must keep failurePolicy Fail")
	}
}

// The Overcommit generators used to write the app label into the label map of
// the CR, which is shared by the three Deployments it owns.
func TestGeneratorsDoNotShareLabelMaps(t *testing.T) {
	object := overcommit.Overcommit{Spec: overcommit.OvercommitSpec{Labels: map[string]string{"team": "platform"}}}
	pod := GeneratePodValidatingDeployment(object)
	class := GenerateOvercommitClassValidatingDeployment(object)
	controller := GenerateOvercommitClassControllerDeployment(object)

	if _, ok := object.Spec.Labels["app"]; ok {
		t.Errorf("the generators modified the labels of the CR: %v", object.Spec.Labels)
	}
	for _, deployment := range []*appsv1.Deployment{pod, class, controller} {
		labels := deployment.Spec.Template.Labels
		if labels["team"] != "platform" || labels["app"] != deployment.Spec.Selector.MatchLabels["app"] {
			t.Errorf("%s: template labels %v do not match selector %v", deployment.Name, labels, deployment.Spec.Selector.MatchLabels)
		}
	}

	classObject := overcommit.OvercommitClass{ObjectMeta: metav1.ObjectMeta{Name: "low"}, Spec: overcommit.OvercommitClassSpec{Labels: map[string]string{"team": "platform"}}}
	CreateDeployment(classObject)
	if _, ok := classObject.Spec.Labels["app"]; ok {
		t.Errorf("CreateDeployment modified the labels of the class: %v", classObject.Spec.Labels)
	}
}

func TestGeneratePodDisruptionBudget(t *testing.T) {
	t.Setenv("POD_NAMESPACE", "k8s-overcommit")
	if GeneratePodDisruptionBudget("x", "x", nil) != nil || GeneratePodDisruptionBudget("x", "x", &overcommit.DeploymentConfig{}) != nil {
		t.Fatal("a budget was generated without being asked for")
	}

	cfg := haDeploymentConfig()
	budget := GeneratePodDisruptionBudget(ClassControllerName, ClassControllerAppLabel, cfg)
	if budget.Name != ClassControllerName || budget.Namespace != "k8s-overcommit" {
		t.Errorf("budget %s/%s", budget.Namespace, budget.Name)
	}
	if budget.Spec.Selector.MatchLabels["app"] != ClassControllerAppLabel || len(budget.Spec.Selector.MatchLabels) != 1 {
		t.Errorf("selector = %v", budget.Spec.Selector)
	}
	if budget.Labels[ManagedByLabelKey] != ManagedByLabelValue {
		t.Errorf("labels = %v", budget.Labels)
	}
	if budget.Spec.MinAvailable != nil || budget.Spec.MaxUnavailable.IntValue() != 1 ||
		*budget.Spec.UnhealthyPodEvictionPolicy != policyv1.AlwaysAllow {
		t.Errorf("spec = %+v", budget.Spec)
	}
	if budget.Spec.MaxUnavailable == cfg.PodDisruptionBudget.MaxUnavailable {
		t.Errorf("the budget shares memory with the CR")
	}
}

func TestSyncDeploymentAvailability(t *testing.T) {
	class := overcommit.OvercommitClass{ObjectMeta: metav1.ObjectMeta{Name: "sync"}}
	class.Spec.Webhook = haDeploymentConfig()
	desired := CreateDeployment(class)

	current := desired.DeepCopy()
	if SyncDeploymentAvailability(current, desired) {
		t.Error("an identical Deployment was reported as changed")
	}

	// The API server never returns nil replicas, but a nil must not cause an
	// update when the desired count is the default.
	nilReplicas := CreateDeployment(overcommit.OvercommitClass{ObjectMeta: metav1.ObjectMeta{Name: "sync"}})
	defaults := nilReplicas.DeepCopy()
	nilReplicas.Spec.Replicas = nil
	if SyncDeploymentAvailability(nilReplicas, defaults) {
		t.Error("nil replicas against 1 was reported as changed")
	}

	mutations := map[string]func(*appsv1.Deployment){
		"replicas": func(d *appsv1.Deployment) { d.Spec.Replicas = ptr.To(int32(1)) },
		"spread":   func(d *appsv1.Deployment) { d.Spec.Template.Spec.TopologySpreadConstraints = nil },
		"affinity": func(d *appsv1.Deployment) { d.Spec.Template.Spec.Affinity = nil },
		"args":     func(d *appsv1.Deployment) { d.Spec.Template.Spec.Containers[0].Args = []string{"--old"} },
	}
	for name, mutate := range mutations {
		current := desired.DeepCopy()
		mutate(current)
		if !SyncDeploymentAvailability(current, desired) {
			t.Errorf("%s: change not detected", name)
		}
		if SyncDeploymentAvailability(current, desired) {
			t.Errorf("%s: not converged after one sync", name)
		}
	}

	noContainers := desired.DeepCopy()
	noContainers.Spec.Template.Spec.Containers = nil
	if SyncDeploymentAvailability(noContainers, desired) {
		t.Error("a Deployment without containers was reported as changed")
	}
}

// serverDefaulted returns the webhooks as the API server stores them: with the
// fields the operator does not set defaulted and the caBundle injected.
func serverDefaulted(webhooks []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
	stored := make([]admissionv1.ValidatingWebhook, len(webhooks))
	for i, webhook := range webhooks {
		w := *webhook.DeepCopy()
		w.MatchPolicy = ptr.To(admissionv1.Equivalent)
		w.TimeoutSeconds = ptr.To(int32(10))
		w.NamespaceSelector = &metav1.LabelSelector{}
		if w.ObjectSelector == nil {
			w.ObjectSelector = &metav1.LabelSelector{}
		}
		w.ClientConfig.Service.Port = ptr.To(int32(443))
		w.ClientConfig.CABundle = []byte("ca-" + w.Name)
		for j := range w.Rules {
			w.Rules[j].Scope = ptr.To(admissionv1.AllScopes)
		}
		stored[i] = w
	}
	return stored
}

func TestValidatingWebhooksChanged(t *testing.T) {
	service := corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "svc", Namespace: "k8s-overcommit"}}
	desired := GenerateOvercommitClassValidatingWebhookConfiguration(appsv1.Deployment{}, service, *GenerateCertificateValidatingOvercommitClass(*GenerateIssuer(), service)).Webhooks
	podWebhooks := GeneratePodValidatingWebhookConfiguration(appsv1.Deployment{}, service, *GenerateCertificateValidatingPods(*GenerateIssuer(), service), "class").Webhooks

	if ValidatingWebhooksChanged(desired, serverDefaulted(desired)) || ValidatingWebhooksChanged(podWebhooks, serverDefaulted(podWebhooks)) {
		t.Fatal("server defaults and the injected caBundle were reported as a change")
	}

	mutations := map[string]func([]admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook{
		"missing webhook": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook { return w[:1] },
		"name":            func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook { w[0].Name = "x"; return w },
		"failure policy": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[1].FailurePolicy = ptr.To(admissionv1.Fail)
			return w
		},
		"side effects": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[1].SideEffects = ptr.To(admissionv1.SideEffectClassSome)
			return w
		},
		"path": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[0].ClientConfig.Service.Path = ptr.To("/old")
			return w
		},
		"service": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[0].ClientConfig.Service = nil
			return w
		},
		"url": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[0].ClientConfig.URL = ptr.To("https://example.com")
			return w
		},
		"rule count": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[0].Rules = nil
			return w
		},
		"rule resources": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[0].Rules[0].Resources = []string{"pods"}
			return w
		},
		"review versions": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[0].AdmissionReviewVersions = []string{"v1beta1"}
			return w
		},
		"object selector": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[0].ObjectSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"a": "b"}}
			return w
		},
		"match conditions": func(w []admissionv1.ValidatingWebhook) []admissionv1.ValidatingWebhook {
			w[0].MatchConditions = []admissionv1.MatchCondition{{Name: "x", Expression: "true"}}
			return w
		},
	}
	for name, mutate := range mutations {
		if !ValidatingWebhooksChanged(desired, mutate(serverDefaulted(desired))) {
			t.Errorf("%s: change not detected", name)
		}
	}
	if selectorChanged(nil, nil) || !selectorChanged(&metav1.LabelSelector{MatchLabels: map[string]string{"a": "b"}}, nil) {
		t.Error("nil selectors must compare as the empty selector")
	}
}

func TestWithCABundles(t *testing.T) {
	service := corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "svc", Namespace: "k8s-overcommit"}}
	desired := GenerateOvercommitClassValidatingWebhookConfiguration(appsv1.Deployment{}, service, *GenerateCertificateValidatingOvercommitClass(*GenerateIssuer(), service)).Webhooks
	// A cluster installed before the Overcommit webhook existed has only the
	// OvercommitClass one, with its injected CA.
	current := serverDefaulted(desired)[:1]

	merged := WithCABundles(desired, current)
	if string(merged[0].ClientConfig.CABundle) != "ca-overcommitclass.overcommit.inditex.dev" {
		t.Errorf("caBundle of the existing webhook lost: %q", merged[0].ClientConfig.CABundle)
	}
	if len(merged[1].ClientConfig.CABundle) != 0 {
		t.Errorf("new webhook got a caBundle: %q", merged[1].ClientConfig.CABundle)
	}
	if len(desired[0].ClientConfig.CABundle) != 0 {
		t.Error("the desired webhooks were modified")
	}
}
