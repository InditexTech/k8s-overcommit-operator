// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package v1alphav1

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metav1validation "k8s.io/apimachinery/pkg/apis/meta/v1/validation"
	"k8s.io/apimachinery/pkg/util/intstr"
	utilvalidation "k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// AppLabelKey is the pod label every managed Deployment selects its pods by.
// Topology spread constraints without a selector and PodDisruptionBudgets
// select on it.
const AppLabelKey = "app"

// hostnameTopologyKey is the well-known node label for per-node spreading.
const hostnameTopologyKey = corev1.LabelHostname

// validationAppLabel is the value used for the app label when constraints are
// completed only to be validated; any valid label value works.
const validationAppLabel = "validation"

// CompleteTopologySpreadConstraints returns a copy of the constraints with the
// parts the user cannot know filled in:
//
//   - a nil labelSelector selects the pods of the Deployment (app=<appLabel>);
//     without a selector a constraint counts no pods and spreads nothing.
//   - pod-template-hash is appended to matchLabelKeys, so that during a rolling
//     update the old and the new ReplicaSet are not counted together. It is not
//     added when the selector already uses that key, because the API server
//     rejects a key present in both.
//
// The input is never modified.
func CompleteTopologySpreadConstraints(constraints []corev1.TopologySpreadConstraint, appLabel string) []corev1.TopologySpreadConstraint {
	if len(constraints) == 0 {
		return nil
	}
	completed := make([]corev1.TopologySpreadConstraint, 0, len(constraints))
	for _, constraint := range constraints {
		c := *constraint.DeepCopy()
		if c.LabelSelector == nil {
			c.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{AppLabelKey: appLabel}}
		}
		hashKey := appsv1.DefaultDeploymentUniqueLabelKey
		if !slices.Contains(c.MatchLabelKeys, hashKey) && !labelSelectorKeys(c.LabelSelector).has(hashKey) {
			c.MatchLabelKeys = append(c.MatchLabelKeys, hashKey)
		}
		completed = append(completed, c)
	}
	return completed
}

// ValidateDeploymentConfig validates a DeploymentConfig the way the API server
// would validate the Deployment and the PodDisruptionBudget the operator
// renders from it, so that an invalid value is rejected when the CR is
// applied instead of failing every reconcile afterwards. It also returns
// non-blocking warnings for configurations that are valid but do not give the
// availability the user most likely expects.
func ValidateDeploymentConfig(cfg *DeploymentConfig, fldPath *field.Path) (field.ErrorList, admission.Warnings) {
	if cfg == nil {
		return nil, nil
	}
	var allErrs field.ErrorList
	if cfg.Replicas != nil && (*cfg.Replicas < DefaultReplicas || *cfg.Replicas > MaxReplicas) {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("replicas"), *cfg.Replicas,
			fmt.Sprintf("must be between %d and %d", DefaultReplicas, MaxReplicas)))
	}
	replicas := cfg.GetReplicas()
	allErrs = append(allErrs, validateTopologySpreadConstraints(
		CompleteTopologySpreadConstraints(cfg.TopologySpreadConstraints, validationAppLabel),
		fldPath.Child("topologySpreadConstraints"))...)
	allErrs = append(allErrs, validateAffinity(cfg.Affinity, fldPath.Child("affinity"))...)
	allErrs = append(allErrs, validatePodDisruptionBudget(cfg.PodDisruptionBudget, replicas, fldPath.Child("podDisruptionBudget"))...)
	return allErrs, deploymentConfigWarnings(cfg, replicas, fldPath)
}

// ---- topology spread constraints ----

func validateTopologySpreadConstraints(constraints []corev1.TopologySpreadConstraint, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	seen := map[string]bool{}
	for i, constraint := range constraints {
		idxPath := fldPath.Index(i)
		allErrs = append(allErrs, validateTopologySpreadConstraint(constraint, idxPath)...)
		pair := constraint.TopologyKey + "/" + string(constraint.WhenUnsatisfiable)
		if seen[pair] {
			allErrs = append(allErrs, field.Duplicate(idxPath, fmt.Sprintf("{%s, %s}", constraint.TopologyKey, constraint.WhenUnsatisfiable)))
		}
		seen[pair] = true
	}
	return allErrs
}

func validateTopologySpreadConstraint(c corev1.TopologySpreadConstraint, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	if c.MaxSkew < 1 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("maxSkew"), c.MaxSkew, "must be greater than or equal to 1"))
	}
	allErrs = append(allErrs, validateTopologyKey(c.TopologyKey, fldPath.Child("topologyKey"))...)
	allErrs = append(allErrs, validateWhenUnsatisfiable(c, fldPath)...)
	allErrs = append(allErrs, validateInclusionPolicy(c.NodeAffinityPolicy, fldPath.Child("nodeAffinityPolicy"))...)
	allErrs = append(allErrs, validateInclusionPolicy(c.NodeTaintsPolicy, fldPath.Child("nodeTaintsPolicy"))...)
	allErrs = append(allErrs, validateSelector(c.LabelSelector, fldPath.Child("labelSelector"))...)
	allErrs = append(allErrs, validateMatchLabelKeys(c.MatchLabelKeys, c.LabelSelector, fldPath.Child("matchLabelKeys"))...)
	return allErrs
}

func validateWhenUnsatisfiable(c corev1.TopologySpreadConstraint, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	supported := []string{string(corev1.DoNotSchedule), string(corev1.ScheduleAnyway)}
	if !slices.Contains(supported, string(c.WhenUnsatisfiable)) {
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("whenUnsatisfiable"), c.WhenUnsatisfiable, supported))
	}
	if c.MinDomains == nil {
		return allErrs
	}
	if *c.MinDomains < 1 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("minDomains"), *c.MinDomains, "must be greater than or equal to 1"))
	}
	if c.WhenUnsatisfiable != corev1.DoNotSchedule {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("minDomains"), *c.MinDomains,
			"can only be set when whenUnsatisfiable is DoNotSchedule"))
	}
	return allErrs
}

func validateInclusionPolicy(policy *corev1.NodeInclusionPolicy, fldPath *field.Path) field.ErrorList {
	supported := []string{string(corev1.NodeInclusionPolicyHonor), string(corev1.NodeInclusionPolicyIgnore)}
	if policy == nil || slices.Contains(supported, string(*policy)) {
		return nil
	}
	return field.ErrorList{field.NotSupported(fldPath, *policy, supported)}
}

// validateMatchLabelKeys checks the keys of matchLabelKeys or
// mismatchLabelKeys: valid label names, no duplicates, a selector to merge
// them into, and no key the selector already uses.
func validateMatchLabelKeys(keys []string, selector *metav1.LabelSelector, fldPath *field.Path) field.ErrorList {
	if len(keys) == 0 {
		return nil
	}
	if selector == nil {
		return field.ErrorList{field.Forbidden(fldPath, "must not be specified when labelSelector is not set")}
	}
	var allErrs field.ErrorList
	selectorKeys := labelSelectorKeys(selector)
	seen := keySet{}
	for i, key := range keys {
		idxPath := fldPath.Index(i)
		allErrs = append(allErrs, validateQualifiedName(key, idxPath)...)
		if seen.has(key) {
			allErrs = append(allErrs, field.Duplicate(idxPath, key))
		}
		if selectorKeys.has(key) {
			allErrs = append(allErrs, field.Invalid(idxPath, key, "exists in both labelSelector and the label keys"))
		}
		seen[key] = true
	}
	return allErrs
}

// ---- affinity ----

func validateAffinity(affinity *corev1.Affinity, fldPath *field.Path) field.ErrorList {
	if affinity == nil {
		return nil
	}
	var allErrs field.ErrorList
	allErrs = append(allErrs, validateNodeAffinity(affinity.NodeAffinity, fldPath.Child("nodeAffinity"))...)
	if affinity.PodAffinity != nil {
		allErrs = append(allErrs, validatePodAffinityTerms(affinity.PodAffinity.RequiredDuringSchedulingIgnoredDuringExecution,
			affinity.PodAffinity.PreferredDuringSchedulingIgnoredDuringExecution, fldPath.Child("podAffinity"))...)
	}
	if affinity.PodAntiAffinity != nil {
		allErrs = append(allErrs, validatePodAffinityTerms(affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution,
			affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution, fldPath.Child("podAntiAffinity"))...)
	}
	return allErrs
}

func validateNodeAffinity(nodeAffinity *corev1.NodeAffinity, fldPath *field.Path) field.ErrorList {
	if nodeAffinity == nil {
		return nil
	}
	var allErrs field.ErrorList
	if required := nodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution; required != nil {
		termsPath := fldPath.Child("requiredDuringSchedulingIgnoredDuringExecution", "nodeSelectorTerms")
		if len(required.NodeSelectorTerms) == 0 {
			allErrs = append(allErrs, field.Required(termsPath, "must have at least one node selector term"))
		}
		for i, term := range required.NodeSelectorTerms {
			allErrs = append(allErrs, validateNodeSelectorTerm(term, termsPath.Index(i))...)
		}
	}
	preferredPath := fldPath.Child("preferredDuringSchedulingIgnoredDuringExecution")
	for i, preferred := range nodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution {
		idxPath := preferredPath.Index(i)
		allErrs = append(allErrs, validateWeight(preferred.Weight, idxPath.Child("weight"))...)
		allErrs = append(allErrs, validateNodeSelectorTerm(preferred.Preference, idxPath.Child("preference"))...)
	}
	return allErrs
}

func validateNodeSelectorTerm(term corev1.NodeSelectorTerm, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	for i, requirement := range term.MatchExpressions {
		allErrs = append(allErrs, validateNodeSelectorRequirement(requirement, fldPath.Child("matchExpressions").Index(i))...)
	}
	for i, requirement := range term.MatchFields {
		allErrs = append(allErrs, validateNodeFieldSelectorRequirement(requirement, fldPath.Child("matchFields").Index(i))...)
	}
	return allErrs
}

func validateNodeSelectorRequirement(requirement corev1.NodeSelectorRequirement, fldPath *field.Path) field.ErrorList {
	allErrs := validateQualifiedName(requirement.Key, fldPath.Child("key"))
	valuesPath := fldPath.Child("values")
	switch requirement.Operator {
	case corev1.NodeSelectorOpIn, corev1.NodeSelectorOpNotIn:
		if len(requirement.Values) == 0 {
			allErrs = append(allErrs, field.Required(valuesPath, "must be specified when operator is In or NotIn"))
		}
	case corev1.NodeSelectorOpExists, corev1.NodeSelectorOpDoesNotExist:
		if len(requirement.Values) > 0 {
			allErrs = append(allErrs, field.Forbidden(valuesPath, "may not be specified when operator is Exists or DoesNotExist"))
		}
	case corev1.NodeSelectorOpGt, corev1.NodeSelectorOpLt:
		allErrs = append(allErrs, validateNumericNodeSelectorValues(requirement.Values, valuesPath)...)
	default:
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("operator"), requirement.Operator, []string{
			string(corev1.NodeSelectorOpIn), string(corev1.NodeSelectorOpNotIn), string(corev1.NodeSelectorOpExists),
			string(corev1.NodeSelectorOpDoesNotExist), string(corev1.NodeSelectorOpGt), string(corev1.NodeSelectorOpLt),
		}))
	}
	return allErrs
}

func validateNumericNodeSelectorValues(values []string, fldPath *field.Path) field.ErrorList {
	if len(values) != 1 {
		return field.ErrorList{field.Required(fldPath, "must be specified single value when operator is Gt or Lt")}
	}
	if _, err := strconv.ParseInt(values[0], 10, 64); err != nil {
		return field.ErrorList{field.Invalid(fldPath.Index(0), values[0], "must be an integer when operator is Gt or Lt")}
	}
	return nil
}

func validateNodeFieldSelectorRequirement(requirement corev1.NodeSelectorRequirement, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	if requirement.Key != metav1.ObjectNameField {
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("key"), requirement.Key, []string{metav1.ObjectNameField}))
	}
	if requirement.Operator != corev1.NodeSelectorOpIn && requirement.Operator != corev1.NodeSelectorOpNotIn {
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("operator"), requirement.Operator,
			[]string{string(corev1.NodeSelectorOpIn), string(corev1.NodeSelectorOpNotIn)}))
	}
	if len(requirement.Values) != 1 {
		allErrs = append(allErrs, field.Required(fldPath.Child("values"), "must have exactly one value for a field selector"))
	}
	return allErrs
}

func validatePodAffinityTerms(required []corev1.PodAffinityTerm, preferred []corev1.WeightedPodAffinityTerm, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	requiredPath := fldPath.Child("requiredDuringSchedulingIgnoredDuringExecution")
	for i, term := range required {
		allErrs = append(allErrs, validatePodAffinityTerm(term, requiredPath.Index(i))...)
	}
	preferredPath := fldPath.Child("preferredDuringSchedulingIgnoredDuringExecution")
	for i, weighted := range preferred {
		idxPath := preferredPath.Index(i)
		allErrs = append(allErrs, validateWeight(weighted.Weight, idxPath.Child("weight"))...)
		allErrs = append(allErrs, validatePodAffinityTerm(weighted.PodAffinityTerm, idxPath.Child("podAffinityTerm"))...)
	}
	return allErrs
}

func validatePodAffinityTerm(term corev1.PodAffinityTerm, fldPath *field.Path) field.ErrorList {
	allErrs := validateTopologyKey(term.TopologyKey, fldPath.Child("topologyKey"))
	allErrs = append(allErrs, validateSelector(term.LabelSelector, fldPath.Child("labelSelector"))...)
	allErrs = append(allErrs, validateSelector(term.NamespaceSelector, fldPath.Child("namespaceSelector"))...)
	for i, namespace := range term.Namespaces {
		for _, msg := range utilvalidation.IsDNS1123Label(namespace) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("namespaces").Index(i), namespace, msg))
		}
	}
	allErrs = append(allErrs, validateMatchLabelKeys(term.MatchLabelKeys, term.LabelSelector, fldPath.Child("matchLabelKeys"))...)
	allErrs = append(allErrs, validateMatchLabelKeys(term.MismatchLabelKeys, term.LabelSelector, fldPath.Child("mismatchLabelKeys"))...)
	for i, key := range term.MatchLabelKeys {
		if slices.Contains(term.MismatchLabelKeys, key) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("matchLabelKeys").Index(i), key,
				"exists in both matchLabelKeys and mismatchLabelKeys"))
		}
	}
	return allErrs
}

func validateWeight(weight int32, fldPath *field.Path) field.ErrorList {
	if weight < 1 || weight > 100 {
		return field.ErrorList{field.Invalid(fldPath, weight, "must be in the range 1-100")}
	}
	return nil
}

// ---- pod disruption budget ----

func validatePodDisruptionBudget(pdb *PodDisruptionBudgetConfig, replicas int32, fldPath *field.Path) field.ErrorList {
	if pdb == nil {
		return nil
	}
	if replicas < 2 {
		return field.ErrorList{field.Invalid(fldPath, "podDisruptionBudget",
			fmt.Sprintf("requires replicas >= 2, got %d: with a single replica the budget either blocks every eviction or protects nothing", replicas))}
	}
	var allErrs field.ErrorList
	switch {
	case pdb.MinAvailable != nil && pdb.MaxUnavailable != nil:
		allErrs = append(allErrs, field.Invalid(fldPath, "minAvailable, maxUnavailable", "minAvailable and maxUnavailable are mutually exclusive"))
	case pdb.MinAvailable != nil:
		allErrs = append(allErrs, validateMinAvailable(*pdb.MinAvailable, replicas, fldPath.Child("minAvailable"))...)
	case pdb.MaxUnavailable != nil:
		allErrs = append(allErrs, validateMaxUnavailable(*pdb.MaxUnavailable, replicas, fldPath.Child("maxUnavailable"))...)
	default:
		allErrs = append(allErrs, field.Required(fldPath, "one of minAvailable or maxUnavailable must be set"))
	}
	if policy := pdb.UnhealthyPodEvictionPolicy; policy != nil {
		supported := []string{string(policyv1.IfHealthyBudget), string(policyv1.AlwaysAllow)}
		if !slices.Contains(supported, string(*policy)) {
			allErrs = append(allErrs, field.NotSupported(fldPath.Child("unhealthyPodEvictionPolicy"), *policy, supported))
		}
	}
	return allErrs
}

// validateMinAvailable rejects values that leave no room for a voluntary
// eviction. Percentages are resolved the way the disruption controller does,
// rounding up.
func validateMinAvailable(value intstr.IntOrString, replicas int32, fldPath *field.Path) field.ErrorList {
	scaled, errs := scaleBudget(value, replicas, fldPath)
	if len(errs) > 0 {
		return errs
	}
	if scaled < 0 {
		return field.ErrorList{field.Invalid(fldPath, value.String(), "must not be negative")}
	}
	if scaled >= int(replicas) {
		return field.ErrorList{field.Invalid(fldPath, value.String(),
			fmt.Sprintf("resolves to %d with %d replicas, which allows no eviction and blocks node drains; it must be lower than replicas", scaled, replicas))}
	}
	return nil
}

// validateMaxUnavailable rejects values that resolve to zero evictions.
func validateMaxUnavailable(value intstr.IntOrString, replicas int32, fldPath *field.Path) field.ErrorList {
	scaled, errs := scaleBudget(value, replicas, fldPath)
	if len(errs) > 0 {
		return errs
	}
	if scaled < 1 {
		return field.ErrorList{field.Invalid(fldPath, value.String(),
			fmt.Sprintf("resolves to %d with %d replicas, which allows no eviction and blocks node drains; it must allow at least 1", scaled, replicas))}
	}
	return nil
}

// scaleBudget validates percentage strings and rounds up like the disruption controller.
func scaleBudget(value intstr.IntOrString, replicas int32, fldPath *field.Path) (int, field.ErrorList) {
	if value.Type == intstr.String {
		if len(utilvalidation.IsValidPercent(value.StrVal)) > 0 {
			return 0, field.ErrorList{field.Invalid(fldPath, value.StrVal, "must be an integer or a percentage such as \"50%\"")}
		}
		percent, err := strconv.Atoi(strings.TrimSuffix(value.StrVal, "%"))
		if err != nil || percent > 100 {
			return 0, field.ErrorList{field.Invalid(fldPath, value.StrVal, "must be a percentage between 0% and 100%")}
		}
	}
	scaled, err := intstr.GetScaledValueFromIntOrPercent(&value, int(replicas), true)
	if err != nil {
		return 0, field.ErrorList{field.Invalid(fldPath, value, err.Error())}
	}
	return scaled, nil
}

// ---- warnings ----

func deploymentConfigWarnings(cfg *DeploymentConfig, replicas int32, fldPath *field.Path) admission.Warnings {
	var warnings admission.Warnings
	path := fldPath.String()
	if replicas >= 2 && len(cfg.TopologySpreadConstraints) == 0 && !hasPodAntiAffinity(cfg.Affinity) {
		warnings = append(warnings, fmt.Sprintf("%s: %d replicas without topologySpreadConstraints or podAntiAffinity may be scheduled on the same node", path, replicas))
	}
	if replicas >= 2 && cfg.PodDisruptionBudget == nil {
		warnings = append(warnings, fmt.Sprintf("%s: %d replicas without podDisruptionBudget can all be evicted at once by a node drain", path, replicas))
	}
	if requiresOneReplicaPerNode(cfg) {
		warnings = append(warnings, fmt.Sprintf("%s: replicas beyond the number of eligible nodes stay Pending (DoNotSchedule or required podAntiAffinity on %s)", path, hostnameTopologyKey))
	}
	if pdb := cfg.PodDisruptionBudget; pdb != nil && (pdb.UnhealthyPodEvictionPolicy == nil || *pdb.UnhealthyPodEvictionPolicy != policyv1.AlwaysAllow) {
		warnings = append(warnings, fmt.Sprintf("%s.podDisruptionBudget: without unhealthyPodEvictionPolicy: AlwaysAllow a crash-looping replica can block node drains", path))
	}
	return warnings
}

// hasPodAntiAffinity reports whether the affinity keeps replicas apart. A term
// without labelSelector selects no pods, so it does not count: unlike the
// spread constraints, affinity terms are copied as written, because a nil
// selector may be intended for a term that targets other workloads.
func hasPodAntiAffinity(affinity *corev1.Affinity) bool {
	if affinity == nil || affinity.PodAntiAffinity == nil {
		return false
	}
	anti := affinity.PodAntiAffinity
	for _, term := range anti.RequiredDuringSchedulingIgnoredDuringExecution {
		if term.LabelSelector != nil {
			return true
		}
	}
	for _, weighted := range anti.PreferredDuringSchedulingIgnoredDuringExecution {
		if weighted.PodAffinityTerm.LabelSelector != nil {
			return true
		}
	}
	return false
}

// requiresOneReplicaPerNode reports whether the config forbids two replicas on
// the same node, so that a cluster with fewer eligible nodes than replicas
// leaves some of them Pending.
func requiresOneReplicaPerNode(cfg *DeploymentConfig) bool {
	for _, c := range cfg.TopologySpreadConstraints {
		if c.TopologyKey == hostnameTopologyKey && c.WhenUnsatisfiable == corev1.DoNotSchedule {
			return true
		}
	}
	if cfg.Affinity == nil || cfg.Affinity.PodAntiAffinity == nil {
		return false
	}
	for _, term := range cfg.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution {
		if term.TopologyKey == hostnameTopologyKey && term.LabelSelector != nil {
			return true
		}
	}
	return false
}

// ---- shared helpers ----

type keySet map[string]bool

func (s keySet) has(key string) bool { return s[key] }

func labelSelectorKeys(selector *metav1.LabelSelector) keySet {
	keys := keySet{}
	if selector == nil {
		return keys
	}
	for key := range selector.MatchLabels {
		keys[key] = true
	}
	for _, requirement := range selector.MatchExpressions {
		keys[requirement.Key] = true
	}
	return keys
}

func validateSelector(selector *metav1.LabelSelector, fldPath *field.Path) field.ErrorList {
	if selector == nil {
		return nil
	}
	return metav1validation.ValidateLabelSelector(selector, metav1validation.LabelSelectorValidationOptions{}, fldPath)
}

func validateTopologyKey(key string, fldPath *field.Path) field.ErrorList {
	if key == "" {
		return field.ErrorList{field.Required(fldPath, "can not be empty")}
	}
	return validateQualifiedName(key, fldPath)
}

func validateQualifiedName(name string, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	for _, msg := range utilvalidation.IsQualifiedName(name) {
		allErrs = append(allErrs, field.Invalid(fldPath, name, msg))
	}
	return allErrs
}
