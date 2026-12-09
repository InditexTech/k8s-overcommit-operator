// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"os"
	"time"

	overcommitv1 "github.com/InditexTech/k8s-overcommit-operator/api/v1alphav1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("OvercommitClass Controller", func() {
	Context("When the class configures the availability of its webhook", func() {
		const (
			className = "webhook-availability"
			timeout   = 10 * time.Second
			interval  = 250 * time.Millisecond
		)
		deploymentName := className + "-overcommit-webhook"
		key := func() client.ObjectKey {
			return client.ObjectKey{Name: deploymentName, Namespace: os.Getenv("POD_NAMESPACE")}
		}

		getDeployment := func() *appsv1.Deployment {
			deployment := &appsv1.Deployment{}
			if err := k8sClient.Get(ctx, key(), deployment); err != nil {
				return nil
			}
			return deployment
		}
		replicas := func() int32 {
			if deployment := getDeployment(); deployment != nil && deployment.Spec.Replicas != nil {
				return *deployment.Spec.Replicas
			}
			return -1
		}
		budgetExists := func() bool {
			err := k8sClient.Get(ctx, key(), &policyv1.PodDisruptionBudget{})
			Expect(err == nil || apierrors.IsNotFound(err)).To(BeTrue(), "unexpected error: %v", err)
			return err == nil
		}
		updateClass := func(mutate func(*overcommitv1.OvercommitClass)) {
			Eventually(func() error {
				class := &overcommitv1.OvercommitClass{}
				if err := k8sClient.Get(ctx, client.ObjectKey{Name: className}, class); err != nil {
					return err
				}
				mutate(class)
				return k8sClient.Update(ctx, class)
			}, timeout, interval).Should(Succeed())
		}

		AfterEach(func() {
			err := k8sClient.Delete(ctx, &overcommitv1.OvercommitClass{ObjectMeta: metav1.ObjectMeta{Name: className}})
			if err != nil {
				Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}
		})

		It("Should apply, update and remove it on the existing Deployment and PodDisruptionBudget", func() {
			By("Creating the class with 2 replicas, a hostname spread and a PodDisruptionBudget")
			Expect(k8sClient.Create(ctx, &overcommitv1.OvercommitClass{
				ObjectMeta: metav1.ObjectMeta{Name: className},
				Spec: overcommitv1.OvercommitClassSpec{
					CpuOvercommit:      0.5,
					MemoryOvercommit:   0.5,
					ExcludedNamespaces: ".*(^(openshift|k8s-overcommit|kube).*).*",
					Webhook: &overcommitv1.DeploymentConfig{
						Replicas: ptr.To(int32(2)),
						TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
							{MaxSkew: 1, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway},
						},
						PodDisruptionBudget: &overcommitv1.PodDisruptionBudgetConfig{MaxUnavailable: ptr.To(intstr.FromInt32(1))},
					},
				},
			})).To(Succeed())

			Eventually(replicas, timeout, interval).Should(Equal(int32(2)))
			deployment := getDeployment()
			Expect(deployment.Spec.Template.Spec.TopologySpreadConstraints).To(HaveLen(1))
			constraint := deployment.Spec.Template.Spec.TopologySpreadConstraints[0]
			Expect(constraint.LabelSelector.MatchLabels).To(Equal(map[string]string{"app": deploymentName}))
			Expect(constraint.MatchLabelKeys).To(Equal([]string{"pod-template-hash"}))

			Eventually(budgetExists, timeout, interval).Should(BeTrue())
			budget := &policyv1.PodDisruptionBudget{}
			Expect(k8sClient.Get(ctx, key(), budget)).To(Succeed())
			Expect(budget.Spec.Selector.MatchLabels).To(Equal(map[string]string{"app": deploymentName}))
			Expect(budget.OwnerReferences).To(HaveLen(1))
			Expect(budget.OwnerReferences[0].Name).To(Equal(className))

			By("Reconciling again without changes, the Deployment is not rewritten")
			resourceVersion := getDeployment().ResourceVersion
			updateClass(func(class *overcommitv1.OvercommitClass) {
				if class.Annotations == nil {
					class.Annotations = map[string]string{}
				}
				class.Annotations["test/touch"] = "1"
			})
			Consistently(func() string { return getDeployment().ResourceVersion }, 2*time.Second, interval).Should(Equal(resourceVersion))

			By("Scaling to 3 replicas and removing the PodDisruptionBudget")
			updateClass(func(class *overcommitv1.OvercommitClass) {
				class.Spec.Webhook.Replicas = ptr.To(int32(3))
				class.Spec.Webhook.PodDisruptionBudget = nil
			})
			Eventually(replicas, timeout, interval).Should(Equal(int32(3)))
			Eventually(budgetExists, timeout, interval).Should(BeFalse())

			By("Removing the block, the Deployment goes back to the defaults")
			updateClass(func(class *overcommitv1.OvercommitClass) { class.Spec.Webhook = nil })
			Eventually(replicas, timeout, interval).Should(Equal(int32(1)))
			Expect(getDeployment().Spec.Template.Spec.TopologySpreadConstraints).To(BeEmpty())
		})
	})
})
