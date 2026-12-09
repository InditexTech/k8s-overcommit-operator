// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package v1alphav1

import (
	"context"
	"strconv"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/ptr"
)

// These are plain Go tests, not Ginkgo specs: they run without envtest, which
// is how the CI coverage job executes the package.

func hostnameSpread(when corev1.UnsatisfiableConstraintAction) corev1.TopologySpreadConstraint {
	return corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: when}
}

func pdbMax(value intstr.IntOrString) *PodDisruptionBudgetConfig {
	return &PodDisruptionBudgetConfig{MaxUnavailable: &value, UnhealthyPodEvictionPolicy: ptr.To(policyv1.AlwaysAllow)}
}

func pdbMin(value intstr.IntOrString) *PodDisruptionBudgetConfig {
	return &PodDisruptionBudgetConfig{MinAvailable: &value, UnhealthyPodEvictionPolicy: ptr.To(policyv1.AlwaysAllow)}
}

// haConfig is a valid configuration that produces no warning; each test case
// changes one thing.
func haConfig() *DeploymentConfig {
	return &DeploymentConfig{
		Replicas:                  ptr.To(int32(3)),
		TopologySpreadConstraints: []corev1.TopologySpreadConstraint{hostnameSpread(corev1.ScheduleAnyway)},
		PodDisruptionBudget:       pdbMax(intstr.FromInt32(1)),
	}
}

func nodeAffinity(requirements ...corev1.NodeSelectorRequirement) *corev1.Affinity {
	return &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
			NodeSelectorTerms: []corev1.NodeSelectorTerm{{MatchExpressions: requirements}},
		},
	}}
}

func TestGetReplicas(t *testing.T) {
	cases := map[string]struct {
		cfg  *DeploymentConfig
		want int32
	}{
		"nil config":     {nil, 1},
		"nil replicas":   {&DeploymentConfig{}, 1},
		"zero replicas":  {&DeploymentConfig{Replicas: ptr.To(int32(0))}, 1},
		"three replicas": {&DeploymentConfig{Replicas: ptr.To(int32(3))}, 3},
	}
	for name, tc := range cases {
		if got := tc.cfg.GetReplicas(); got != tc.want {
			t.Errorf("%s: GetReplicas() = %d, want %d", name, got, tc.want)
		}
	}
}

func TestCompleteTopologySpreadConstraints(t *testing.T) {
	if got := CompleteTopologySpreadConstraints(nil, "web"); got != nil {
		t.Fatalf("nil constraints: got %v, want nil", got)
	}

	userSelector := &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "webhook"}}
	input := []corev1.TopologySpreadConstraint{
		hostnameSpread(corev1.ScheduleAnyway),
		{MaxSkew: 1, TopologyKey: corev1.LabelTopologyZone, WhenUnsatisfiable: corev1.ScheduleAnyway,
			LabelSelector: userSelector, MatchLabelKeys: []string{"pod-template-hash"}},
		{MaxSkew: 1, TopologyKey: "rack", WhenUnsatisfiable: corev1.ScheduleAnyway,
			LabelSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "pod-template-hash", Operator: metav1.LabelSelectorOpExists},
			}}},
	}
	got := CompleteTopologySpreadConstraints(input, "web")

	if got[0].LabelSelector.MatchLabels[AppLabelKey] != "web" {
		t.Errorf("nil selector not completed with the app label: %v", got[0].LabelSelector)
	}
	if !equalStrings(got[0].MatchLabelKeys, []string{"pod-template-hash"}) {
		t.Errorf("pod-template-hash not added: %v", got[0].MatchLabelKeys)
	}
	if got[1].LabelSelector.MatchLabels["tier"] != "webhook" || got[1].LabelSelector.MatchLabels[AppLabelKey] != "" {
		t.Errorf("user selector not respected: %v", got[1].LabelSelector)
	}
	if !equalStrings(got[1].MatchLabelKeys, []string{"pod-template-hash"}) {
		t.Errorf("pod-template-hash duplicated: %v", got[1].MatchLabelKeys)
	}
	if len(got[2].MatchLabelKeys) != 0 {
		t.Errorf("pod-template-hash added although the selector uses it: %v", got[2].MatchLabelKeys)
	}
	if input[0].LabelSelector != nil || len(input[0].MatchLabelKeys) != 0 {
		t.Errorf("input modified: %v", input[0])
	}
	if keys := labelSelectorKeys(nil); len(keys) != 0 {
		t.Errorf("a nil selector has no keys, got %v", keys)
	}
}

// TestScaleBudgetMatchesDisruptionController checks the percentage rounding
// against the helper the disruption controller uses.
func TestScaleBudgetMatchesDisruptionController(t *testing.T) {
	for replicas := int32(1); replicas <= MaxReplicas; replicas++ {
		for percent := 0; percent <= 100; percent++ {
			value := intstr.FromString(strconv.Itoa(percent) + "%")
			want, err := intstr.GetScaledValueFromIntOrPercent(&value, int(replicas), true)
			if err != nil {
				t.Fatal(err)
			}
			got, errs := scaleBudget(value, replicas, field.NewPath("x"))
			if len(errs) > 0 || got != want {
				t.Fatalf("%d%% of %d: got %d (%v), want %d", percent, replicas, got, errs, want)
			}
		}
	}
}

func equalStrings(a, b []string) bool {
	return strings.Join(a, ",") == strings.Join(b, ",")
}

func TestValidateDeploymentConfigAccepts(t *testing.T) {
	cases := map[string]*DeploymentConfig{
		"nil config":           nil,
		"empty config":         {},
		"complete config":      haConfig(),
		"minAvailable integer": {Replicas: ptr.To(int32(3)), PodDisruptionBudget: pdbMin(intstr.FromInt32(2))},
		"minAvailable percent": {Replicas: ptr.To(int32(4)), PodDisruptionBudget: pdbMin(intstr.FromString("50%"))},
		"maxUnavailable percent rounds up": {Replicas: ptr.To(int32(2)),
			PodDisruptionBudget: pdbMax(intstr.FromString("1%"))},
		"minDomains with DoNotSchedule": {TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
			{MaxSkew: 1, TopologyKey: corev1.LabelTopologyZone, WhenUnsatisfiable: corev1.DoNotSchedule, MinDomains: ptr.To(int32(2)),
				NodeAffinityPolicy: ptr.To(corev1.NodeInclusionPolicyHonor), NodeTaintsPolicy: ptr.To(corev1.NodeInclusionPolicyIgnore)},
		}},
		"node affinity operators": {Affinity: nodeAffinity(
			corev1.NodeSelectorRequirement{Key: "zone", Operator: corev1.NodeSelectorOpIn, Values: []string{"a"}},
			corev1.NodeSelectorRequirement{Key: "infra", Operator: corev1.NodeSelectorOpExists},
			corev1.NodeSelectorRequirement{Key: "cpus", Operator: corev1.NodeSelectorOpGt, Values: []string{"4"}},
		)},
		"pod affinity terms": {Affinity: &corev1.Affinity{
			PodAffinity: &corev1.PodAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{
				TopologyKey: corev1.LabelTopologyZone, Namespaces: []string{"k8s-overcommit"},
				LabelSelector:  &metav1.LabelSelector{MatchLabels: map[string]string{"app": "cache"}},
				MatchLabelKeys: []string{"version"},
			}}},
			PodAntiAffinity: &corev1.PodAntiAffinity{PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{
				Weight: 100, PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: corev1.LabelHostname},
			}}},
		}},
	}
	for name, cfg := range cases {
		errs, _ := ValidateDeploymentConfig(cfg, field.NewPath("spec", "webhook"))
		if len(errs) > 0 {
			t.Errorf("%s: unexpected errors: %v", name, errs)
		}
	}
}

func TestValidateDeploymentConfigRejects(t *testing.T) {
	withReplicas := func(replicas int32, pdb *PodDisruptionBudgetConfig) *DeploymentConfig {
		return &DeploymentConfig{Replicas: ptr.To(replicas), PodDisruptionBudget: pdb}
	}
	withSpread := func(constraints ...corev1.TopologySpreadConstraint) *DeploymentConfig {
		return &DeploymentConfig{TopologySpreadConstraints: constraints}
	}
	withAffinity := func(affinity *corev1.Affinity) *DeploymentConfig {
		return &DeploymentConfig{Affinity: affinity}
	}
	podAffinity := func(term corev1.PodAffinityTerm) *corev1.Affinity {
		return &corev1.Affinity{PodAffinity: &corev1.PodAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{term}}}
	}

	cases := []struct {
		name    string
		cfg     *DeploymentConfig
		path    string
		message string
	}{
		// V1
		{"replicas 0", &DeploymentConfig{Replicas: ptr.To(int32(0))}, "spec.webhook.replicas", "must be between 1 and 10"},
		{"replicas 11", &DeploymentConfig{Replicas: ptr.To(int32(11))}, "spec.webhook.replicas", "must be between 1 and 10"},
		// V2
		{"min and max", withReplicas(3, &PodDisruptionBudgetConfig{
			MinAvailable: ptr.To(intstr.FromInt32(1)), MaxUnavailable: ptr.To(intstr.FromInt32(1)),
		}), "spec.webhook.podDisruptionBudget", "mutually exclusive"},
		{"neither min nor max", withReplicas(3, &PodDisruptionBudgetConfig{}), "spec.webhook.podDisruptionBudget", "one of minAvailable or maxUnavailable"},
		// V3
		{"PDB with one replica", &DeploymentConfig{PodDisruptionBudget: pdbMax(intstr.FromInt32(1))},
			"spec.webhook.podDisruptionBudget", "requires replicas >= 2"},
		// V4
		{"minAvailable equal to replicas", withReplicas(2, pdbMin(intstr.FromInt32(2))), "minAvailable", "allows no eviction"},
		{"minAvailable negative", withReplicas(2, pdbMin(intstr.FromInt32(-1))), "minAvailable", "must not be negative"},
		{"maxUnavailable 0", withReplicas(2, pdbMax(intstr.FromInt32(0))), "maxUnavailable", "allows no eviction"},
		// V5
		{"minAvailable 100%", withReplicas(2, pdbMin(intstr.FromString("100%"))), "minAvailable", "resolves to 2 with 2 replicas"},
		{"minAvailable 80% of 2 rounds up", withReplicas(2, pdbMin(intstr.FromString("80%"))), "minAvailable", "resolves to 2"},
		{"maxUnavailable 0%", withReplicas(3, pdbMax(intstr.FromString("0%"))), "maxUnavailable", "resolves to 0"},
		{"percentage above 100", withReplicas(3, pdbMax(intstr.FromString("150%"))), "maxUnavailable", "between 0% and 100%"},
		{"not a percentage", withReplicas(3, pdbMax(intstr.FromString("half"))), "maxUnavailable", "integer or a percentage"},
		{"minAvailable not a number", withReplicas(3, pdbMin(intstr.FromString("x%"))), "minAvailable", "between 0% and 100%"},
		{"unknown eviction policy", withReplicas(3, &PodDisruptionBudgetConfig{
			MaxUnavailable: ptr.To(intstr.FromInt32(1)), UnhealthyPodEvictionPolicy: ptr.To(policyv1.UnhealthyPodEvictionPolicyType("Never")),
		}), "unhealthyPodEvictionPolicy", "Unsupported value"},
		// V6
		{"maxSkew 0", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 0, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway}),
			"maxSkew", "greater than or equal to 1"},
		{"empty topologyKey", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 1, WhenUnsatisfiable: corev1.ScheduleAnyway}),
			"topologyKey", "Required value"},
		{"invalid topologyKey", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: "not a key", WhenUnsatisfiable: corev1.ScheduleAnyway}),
			"topologyKey", "Invalid value"},
		{"unknown whenUnsatisfiable", withSpread(hostnameSpread("Foo")), "whenUnsatisfiable", "Unsupported value"},
		{"minDomains 0", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: corev1.LabelHostname,
			WhenUnsatisfiable: corev1.DoNotSchedule, MinDomains: ptr.To(int32(0))}), "minDomains", "greater than or equal to 1"},
		{"minDomains with ScheduleAnyway", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: corev1.LabelHostname,
			WhenUnsatisfiable: corev1.ScheduleAnyway, MinDomains: ptr.To(int32(2))}), "minDomains", "only be set when whenUnsatisfiable is DoNotSchedule"},
		{"unknown nodeAffinityPolicy", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: corev1.LabelHostname,
			WhenUnsatisfiable: corev1.ScheduleAnyway, NodeAffinityPolicy: ptr.To(corev1.NodeInclusionPolicy("Maybe"))}), "nodeAffinityPolicy", "Unsupported value"},
		// V7
		{"duplicated pair", withSpread(hostnameSpread(corev1.ScheduleAnyway), hostnameSpread(corev1.ScheduleAnyway)),
			"topologySpreadConstraints[1]", "Duplicate value"},
		{"invalid labelSelector", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: corev1.LabelHostname,
			WhenUnsatisfiable: corev1.ScheduleAnyway, LabelSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "app", Operator: metav1.LabelSelectorOpIn},
			}}}), "labelSelector", "must be specified when `operator` is 'In' or 'NotIn'"},
		{"matchLabelKeys overlapping the injected selector", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: corev1.LabelHostname,
			WhenUnsatisfiable: corev1.ScheduleAnyway, MatchLabelKeys: []string{"app"}}), "matchLabelKeys", "exists in both labelSelector"},
		{"duplicated matchLabelKeys", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: corev1.LabelHostname,
			WhenUnsatisfiable: corev1.ScheduleAnyway, MatchLabelKeys: []string{"version", "version"}}), "matchLabelKeys", "Duplicate value"},
		{"invalid matchLabelKeys", withSpread(corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: corev1.LabelHostname,
			WhenUnsatisfiable: corev1.ScheduleAnyway, MatchLabelKeys: []string{"not valid"}}), "matchLabelKeys", "Invalid value"},
		// V8
		{"In without values", withAffinity(nodeAffinity(corev1.NodeSelectorRequirement{Key: "zone", Operator: corev1.NodeSelectorOpIn})),
			"matchExpressions[0].values", "must be specified when operator is In or NotIn"},
		{"Exists with values", withAffinity(nodeAffinity(corev1.NodeSelectorRequirement{Key: "zone", Operator: corev1.NodeSelectorOpExists, Values: []string{"a"}})),
			"matchExpressions[0].values", "may not be specified"},
		{"Gt with two values", withAffinity(nodeAffinity(corev1.NodeSelectorRequirement{Key: "cpus", Operator: corev1.NodeSelectorOpGt, Values: []string{"1", "2"}})),
			"matchExpressions[0].values", "single value"},
		{"Lt with a non-integer", withAffinity(nodeAffinity(corev1.NodeSelectorRequirement{Key: "cpus", Operator: corev1.NodeSelectorOpLt, Values: []string{"many"}})),
			"matchExpressions[0].values[0]", "must be an integer"},
		{"unknown node operator", withAffinity(nodeAffinity(corev1.NodeSelectorRequirement{Key: "zone", Operator: "Near"})),
			"matchExpressions[0].operator", "Unsupported value"},
		{"invalid node key", withAffinity(nodeAffinity(corev1.NodeSelectorRequirement{Key: "bad key", Operator: corev1.NodeSelectorOpExists})),
			"matchExpressions[0].key", "Invalid value"},
		{"required node affinity without terms", withAffinity(&corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{},
		}}), "nodeSelectorTerms", "at least one node selector term"},
		{"matchFields on another field", withAffinity(&corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
				MatchFields: []corev1.NodeSelectorRequirement{{Key: "spec.unschedulable", Operator: corev1.NodeSelectorOpExists}},
			}}},
		}}), "matchFields[0]", "Unsupported value"},
		{"preferred node weight 0", withAffinity(&corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
			PreferredDuringSchedulingIgnoredDuringExecution: []corev1.PreferredSchedulingTerm{{Weight: 0}},
		}}), "preferredDuringSchedulingIgnoredDuringExecution[0].weight", "must be in the range 1-100"},
		{"pod affinity without topologyKey", withAffinity(podAffinity(corev1.PodAffinityTerm{})),
			"podAffinity.requiredDuringSchedulingIgnoredDuringExecution[0].topologyKey", "Required value"},
		{"pod affinity invalid namespace", withAffinity(podAffinity(corev1.PodAffinityTerm{TopologyKey: corev1.LabelHostname, Namespaces: []string{"Bad_NS"}})),
			"namespaces[0]", "Invalid value"},
		{"pod affinity matchLabelKeys without selector", withAffinity(podAffinity(corev1.PodAffinityTerm{
			TopologyKey: corev1.LabelHostname, MatchLabelKeys: []string{"version"},
		})), "matchLabelKeys", "must not be specified when labelSelector is not set"},
		{"pod affinity key in match and mismatch", withAffinity(podAffinity(corev1.PodAffinityTerm{
			TopologyKey: corev1.LabelHostname, LabelSelector: &metav1.LabelSelector{},
			MatchLabelKeys: []string{"version"}, MismatchLabelKeys: []string{"version"},
		})), "matchLabelKeys[0]", "exists in both matchLabelKeys and mismatchLabelKeys"},
		{"pod anti-affinity weight 101", withAffinity(&corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{
			PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{
				Weight: 101, PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: corev1.LabelHostname},
			}},
		}}), "podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[0].weight", "must be in the range 1-100"},
	}
	for _, tc := range cases {
		errs, _ := ValidateDeploymentConfig(tc.cfg, field.NewPath("spec", "webhook"))
		assertFieldError(t, tc.name, errs, tc.path, tc.message)
	}
}

func assertFieldError(t *testing.T, name string, errs field.ErrorList, path, message string) {
	t.Helper()
	joined := errs.ToAggregate()
	if joined == nil {
		t.Errorf("%s: expected an error on %q, got none", name, path)
		return
	}
	if !strings.Contains(joined.Error(), path) || !strings.Contains(joined.Error(), message) {
		t.Errorf("%s: expected %q on %q, got: %v", name, message, path, joined)
	}
}

func TestValidateDeploymentConfigWarnings(t *testing.T) {
	appSelector := &metav1.LabelSelector{MatchLabels: map[string]string{AppLabelKey: "high-overcommit-webhook"}}
	cases := []struct {
		name string
		cfg  *DeploymentConfig
		want []string
	}{
		{"no warning for a complete config", haConfig(), nil},
		{"no warning for a single replica", &DeploymentConfig{}, nil},
		{"W1 and W2 for bare replicas", &DeploymentConfig{Replicas: ptr.To(int32(2))},
			[]string{"may be scheduled on the same node", "can all be evicted at once"}},
		{"anti-affinity silences W1", &DeploymentConfig{Replicas: ptr.To(int32(2)), PodDisruptionBudget: pdbMax(intstr.FromInt32(1)),
			Affinity: &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{
				PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{
					Weight: 1, PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: corev1.LabelHostname, LabelSelector: appSelector},
				}},
			}}}, nil},
		{"anti-affinity without selector does not silence W1", &DeploymentConfig{Replicas: ptr.To(int32(2)), PodDisruptionBudget: pdbMax(intstr.FromInt32(1)),
			Affinity: &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{
				PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{
					Weight: 1, PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: corev1.LabelHostname},
				}},
				RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: corev1.LabelTopologyZone}},
			}}}, []string{"may be scheduled on the same node"}},
		{"required anti-affinity with selector silences W1", &DeploymentConfig{Replicas: ptr.To(int32(2)), PodDisruptionBudget: pdbMax(intstr.FromInt32(1)),
			Affinity: &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: corev1.LabelTopologyZone, LabelSelector: appSelector}},
			}}}, nil},
		{"W3 for DoNotSchedule on hostname", &DeploymentConfig{Replicas: ptr.To(int32(2)), PodDisruptionBudget: pdbMax(intstr.FromInt32(1)),
			TopologySpreadConstraints: []corev1.TopologySpreadConstraint{hostnameSpread(corev1.DoNotSchedule)}},
			[]string{"stay Pending"}},
		{"W3 for required anti-affinity on hostname", &DeploymentConfig{Replicas: ptr.To(int32(2)), PodDisruptionBudget: pdbMax(intstr.FromInt32(1)),
			Affinity: &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{{TopologyKey: corev1.LabelHostname, LabelSelector: appSelector}},
			}}}, []string{"stay Pending"}},
		{"W4 without AlwaysAllow", &DeploymentConfig{Replicas: ptr.To(int32(2)),
			TopologySpreadConstraints: []corev1.TopologySpreadConstraint{hostnameSpread(corev1.ScheduleAnyway)},
			PodDisruptionBudget:       &PodDisruptionBudgetConfig{MaxUnavailable: ptr.To(intstr.FromInt32(1))}},
			[]string{"unhealthyPodEvictionPolicy: AlwaysAllow"}},
	}
	for _, tc := range cases {
		errs, warnings := ValidateDeploymentConfig(tc.cfg, field.NewPath("spec", "webhook"))
		if len(errs) > 0 {
			t.Errorf("%s: unexpected errors: %v", tc.name, errs)
		}
		if len(warnings) != len(tc.want) {
			t.Errorf("%s: got warnings %q, want %d matching %q", tc.name, warnings, len(tc.want), tc.want)
			continue
		}
		for i, want := range tc.want {
			if !strings.Contains(warnings[i], want) || !strings.HasPrefix(warnings[i], "spec.webhook") {
				t.Errorf("%s: warning %q does not contain %q", tc.name, warnings[i], want)
			}
		}
	}
}

func TestValidateClassWebhookConfig(t *testing.T) {
	class := &OvercommitClass{ObjectMeta: metav1.ObjectMeta{Name: "high"}}
	class.Spec.Webhook = &DeploymentConfig{Replicas: ptr.To(int32(2))}
	warnings, err := validateClassWebhookConfig(class)
	if err != nil || len(warnings) != 2 {
		t.Fatalf("valid config: got err %v and warnings %q", err, warnings)
	}

	class.Spec.Webhook.PodDisruptionBudget = pdbMin(intstr.FromString("100%"))
	_, err = validateClassWebhookConfig(class)
	if !apierrors.IsInvalid(err) || !strings.Contains(err.Error(), `OvercommitClass.overcommit.inditex.dev "high" is invalid`) {
		t.Fatalf("invalid config: got %v", err)
	}
}

func TestValidateOvercommit(t *testing.T) {
	overcommit := &Overcommit{ObjectMeta: metav1.ObjectMeta{Name: "cluster"}}
	if warnings, err := ValidateOvercommit(overcommit); err != nil || len(warnings) != 0 {
		t.Fatalf("no blocks: got err %v and warnings %q", err, warnings)
	}

	overcommit.Spec.PodValidatingWebhook = haConfig()
	overcommit.Spec.ClassValidatingWebhook = &DeploymentConfig{Replicas: ptr.To(int32(2))}
	overcommit.Spec.ClassController = &DeploymentConfig{Replicas: ptr.To(int32(0))}
	warnings, err := ValidateOvercommit(overcommit)
	if !apierrors.IsInvalid(err) || !strings.Contains(err.Error(), "spec.classController.replicas") {
		t.Fatalf("invalid classController: got %v", err)
	}
	if len(warnings) != 2 || !strings.HasPrefix(warnings[0], "spec.classValidatingWebhook") {
		t.Fatalf("warnings should name their block: %q", warnings)
	}

	validator := &OvercommitValidator{}
	if _, err := validator.ValidateCreate(context.TODO(), overcommit); err == nil {
		t.Errorf("ValidateCreate accepted an invalid Overcommit")
	}
	if _, err := validator.ValidateUpdate(context.TODO(), overcommit, overcommit); err == nil {
		t.Errorf("ValidateUpdate accepted an invalid Overcommit")
	}
	if _, err := validator.ValidateDelete(context.TODO(), overcommit); err != nil {
		t.Errorf("ValidateDelete rejected a deletion: %v", err)
	}
}
