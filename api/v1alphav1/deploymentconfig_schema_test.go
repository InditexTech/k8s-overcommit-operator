// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package v1alphav1

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// These specs exercise the CRD schema (OpenAPI and CEL rules), not the
// validating webhook: they are what still protects the API while no webhook is
// serving, for example on the first creation of the Overcommit.
var _ = Describe("DeploymentConfig schema", func() {
	const className = "deployment-config-schema"

	classWith := func(cfg *DeploymentConfig) *OvercommitClass {
		return &OvercommitClass{
			ObjectMeta: metav1.ObjectMeta{Name: className},
			Spec: OvercommitClassSpec{
				CpuOvercommit:      0.5,
				MemoryOvercommit:   0.5,
				ExcludedNamespaces: "kube-system",
				Webhook:            cfg,
			},
		}
	}

	deleteClass := func() {
		err := k8sClient.Delete(context.TODO(), &OvercommitClass{ObjectMeta: metav1.ObjectMeta{Name: className}})
		if err != nil {
			Expect(apierrors.IsNotFound(err)).To(BeTrue())
		}
	}
	BeforeEach(deleteClass)
	AfterEach(deleteClass)

	spread := func(key string, when corev1.UnsatisfiableConstraintAction) corev1.TopologySpreadConstraint {
		return corev1.TopologySpreadConstraint{MaxSkew: 1, TopologyKey: key, WhenUnsatisfiable: when}
	}

	It("Should accept a complete configuration and store it", func() {
		cfg := &DeploymentConfig{
			Replicas: ptr.To(int32(3)),
			TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
				spread(corev1.LabelHostname, corev1.ScheduleAnyway),
				spread(corev1.LabelTopologyZone, corev1.ScheduleAnyway),
			},
			Affinity: &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{
				PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{{
					Weight:          100,
					PodAffinityTerm: corev1.PodAffinityTerm{TopologyKey: corev1.LabelHostname},
				}},
			}},
			PodDisruptionBudget: &PodDisruptionBudgetConfig{
				MaxUnavailable:             ptr.To(intstr.FromInt32(1)),
				UnhealthyPodEvictionPolicy: ptr.To(policyv1.AlwaysAllow),
			},
		}
		Expect(k8sClient.Create(context.TODO(), classWith(cfg))).To(Succeed())

		stored := &OvercommitClass{}
		Expect(k8sClient.Get(context.TODO(), client.ObjectKey{Name: className}, stored)).To(Succeed())
		Expect(stored.Spec.Webhook).To(Equal(cfg))
	})

	It("Should default replicas to 1 when the block is present without them", func() {
		Expect(k8sClient.Create(context.TODO(), classWith(&DeploymentConfig{}))).To(Succeed())

		stored := &OvercommitClass{}
		Expect(k8sClient.Get(context.TODO(), client.ObjectKey{Name: className}, stored)).To(Succeed())
		Expect(stored.Spec.Webhook.Replicas).To(Equal(ptr.To(int32(1))))
	})

	It("Should leave the block unset when it is omitted", func() {
		Expect(k8sClient.Create(context.TODO(), classWith(nil))).To(Succeed())

		stored := &OvercommitClass{}
		Expect(k8sClient.Get(context.TODO(), client.ObjectKey{Name: className}, stored)).To(Succeed())
		Expect(stored.Spec.Webhook).To(BeNil())
	})

	It("Should accept percentages, which only the webhook can resolve against replicas", func() {
		cfg := &DeploymentConfig{
			Replicas:            ptr.To(int32(2)),
			PodDisruptionBudget: &PodDisruptionBudgetConfig{MinAvailable: ptr.To(intstr.FromString("100%"))},
		}
		Expect(k8sClient.Create(context.TODO(), classWith(cfg))).To(Succeed())
	})

	DescribeTable("Should reject invalid configurations",
		func(cfg *DeploymentConfig, message string) {
			err := k8sClient.Create(context.TODO(), classWith(cfg))
			Expect(err).To(HaveOccurred())
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an invalid error, got: %v", err)
			Expect(err.Error()).To(ContainSubstring(message))
		},
		Entry("replicas below 1", &DeploymentConfig{Replicas: ptr.To(int32(0))},
			"should be greater than or equal to 1"),
		Entry("replicas above 10", &DeploymentConfig{Replicas: ptr.To(int32(11))},
			"should be less than or equal to 10"),
		Entry("PDB with minAvailable and maxUnavailable", &DeploymentConfig{
			Replicas: ptr.To(int32(3)),
			PodDisruptionBudget: &PodDisruptionBudgetConfig{
				MinAvailable: ptr.To(intstr.FromInt32(1)), MaxUnavailable: ptr.To(intstr.FromInt32(1)),
			},
		}, "exactly one of minAvailable or maxUnavailable must be set"),
		Entry("PDB with neither minAvailable nor maxUnavailable", &DeploymentConfig{
			Replicas:            ptr.To(int32(3)),
			PodDisruptionBudget: &PodDisruptionBudgetConfig{},
		}, "exactly one of minAvailable or maxUnavailable must be set"),
		Entry("PDB with the default single replica", &DeploymentConfig{
			PodDisruptionBudget: &PodDisruptionBudgetConfig{MaxUnavailable: ptr.To(intstr.FromInt32(1))},
		}, "podDisruptionBudget requires replicas >= 2"),
		Entry("PDB minAvailable equal to replicas", &DeploymentConfig{
			Replicas:            ptr.To(int32(2)),
			PodDisruptionBudget: &PodDisruptionBudgetConfig{MinAvailable: ptr.To(intstr.FromInt32(2))},
		}, "podDisruptionBudget.minAvailable must be lower than replicas"),
		Entry("PDB negative minAvailable", &DeploymentConfig{
			Replicas:            ptr.To(int32(2)),
			PodDisruptionBudget: &PodDisruptionBudgetConfig{MinAvailable: ptr.To(intstr.FromInt32(-1))},
		}, "minAvailable must not be negative"),
		Entry("PDB maxUnavailable 0", &DeploymentConfig{
			Replicas:            ptr.To(int32(2)),
			PodDisruptionBudget: &PodDisruptionBudgetConfig{MaxUnavailable: ptr.To(intstr.FromInt32(0))},
		}, "maxUnavailable must be at least 1"),
		Entry("PDB unknown unhealthyPodEvictionPolicy", &DeploymentConfig{
			Replicas: ptr.To(int32(2)),
			PodDisruptionBudget: &PodDisruptionBudgetConfig{
				MaxUnavailable:             ptr.To(intstr.FromInt32(1)),
				UnhealthyPodEvictionPolicy: ptr.To(policyv1.UnhealthyPodEvictionPolicyType("Sometimes")),
			},
		}, "Unsupported value"),
		Entry("spread maxSkew 0", &DeploymentConfig{TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
			{MaxSkew: 0, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway},
		}}, "maxSkew must be greater than or equal to 1"),
		Entry("spread empty topologyKey", &DeploymentConfig{TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
			spread("", corev1.ScheduleAnyway),
		}}, "topologyKey must not be empty"),
		Entry("spread unknown whenUnsatisfiable", &DeploymentConfig{TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
			spread(corev1.LabelHostname, "Foo"),
		}}, "whenUnsatisfiable must be DoNotSchedule or ScheduleAnyway"),
		Entry("spread minDomains with ScheduleAnyway", &DeploymentConfig{TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
			{MaxSkew: 1, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway, MinDomains: ptr.To(int32(2))},
		}}, "minDomains must be at least 1 and can only be set with whenUnsatisfiable DoNotSchedule"),
		Entry("spread unknown nodeTaintsPolicy", &DeploymentConfig{TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
			{MaxSkew: 1, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway,
				NodeTaintsPolicy: ptr.To(corev1.NodeInclusionPolicy("Maybe"))},
		}}, "nodeAffinityPolicy and nodeTaintsPolicy must be Honor or Ignore"),
		Entry("spread duplicated topologyKey and whenUnsatisfiable", &DeploymentConfig{TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
			spread(corev1.LabelHostname, corev1.ScheduleAnyway),
			spread(corev1.LabelHostname, corev1.ScheduleAnyway),
		}}, "Duplicate value"),
		Entry("more than 8 spread constraints", &DeploymentConfig{TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
			spread("k1", corev1.ScheduleAnyway), spread("k2", corev1.ScheduleAnyway), spread("k3", corev1.ScheduleAnyway),
			spread("k4", corev1.ScheduleAnyway), spread("k5", corev1.ScheduleAnyway), spread("k6", corev1.ScheduleAnyway),
			spread("k7", corev1.ScheduleAnyway), spread("k8", corev1.ScheduleAnyway), spread("k9", corev1.ScheduleAnyway),
		}}, "must have at most 8 items"),
	)

	Context("On the Overcommit CR", func() {
		deleteOvercommit := func() {
			err := k8sClient.Delete(context.TODO(), &Overcommit{ObjectMeta: metav1.ObjectMeta{Name: "cluster"}})
			if err != nil {
				Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}
		}
		BeforeEach(deleteOvercommit)
		AfterEach(deleteOvercommit)

		overcommitWith := func(spec OvercommitSpec) *Overcommit {
			spec.OvercommitLabel = "inditex.com/overcommit-class"
			return &Overcommit{ObjectMeta: metav1.ObjectMeta{Name: "cluster"}, Spec: spec}
		}

		It("Should accept and default the three blocks", func() {
			Expect(k8sClient.Create(context.TODO(), overcommitWith(OvercommitSpec{
				PodValidatingWebhook:   &DeploymentConfig{Replicas: ptr.To(int32(2))},
				ClassValidatingWebhook: &DeploymentConfig{},
				ClassController:        &DeploymentConfig{Replicas: ptr.To(int32(2))},
			}))).To(Succeed())

			stored := &Overcommit{}
			Expect(k8sClient.Get(context.TODO(), client.ObjectKey{Name: "cluster"}, stored)).To(Succeed())
			Expect(stored.Spec.PodValidatingWebhook.Replicas).To(Equal(ptr.To(int32(2))))
			Expect(stored.Spec.ClassValidatingWebhook.Replicas).To(Equal(ptr.To(int32(1))))
			Expect(stored.Spec.ClassController.Replicas).To(Equal(ptr.To(int32(2))))
		})

		DescribeTable("Should validate every block",
			func(spec OvercommitSpec, field string) {
				err := k8sClient.Create(context.TODO(), overcommitWith(spec))
				Expect(err).To(HaveOccurred())
				Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an invalid error, got: %v", err)
				Expect(err.Error()).To(ContainSubstring(field))
			},
			Entry("podValidatingWebhook", OvercommitSpec{PodValidatingWebhook: &DeploymentConfig{Replicas: ptr.To(int32(11))}},
				"spec.podValidatingWebhook.replicas"),
			Entry("classValidatingWebhook", OvercommitSpec{ClassValidatingWebhook: &DeploymentConfig{
				PodDisruptionBudget: &PodDisruptionBudgetConfig{MaxUnavailable: ptr.To(intstr.FromInt32(1))},
			}}, "spec.classValidatingWebhook"),
			Entry("classController", OvercommitSpec{ClassController: &DeploymentConfig{Replicas: ptr.To(int32(0))}},
				"spec.classController.replicas"),
		)
	})
})
