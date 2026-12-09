// SPDX-FileCopyrightText: 2026 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"slices"
	"time"

	overcommitv1 "github.com/InditexTech/k8s-overcommit-operator/api/v1alphav1"
	resources "github.com/InditexTech/k8s-overcommit-operator/internal/resources"
	admissionv1 "k8s.io/api/admissionregistration/v1"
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

var _ = Describe("Overcommit Controller", func() {
	Context("When the Overcommit configures the availability of its Deployments", func() {
		const (
			overcommitName = "cluster"
			namespace      = "k8s-overcommit"
			timeout        = 10 * time.Second
			interval       = 250 * time.Millisecond
		)

		deploymentReplicas := func(name string) func() int32 {
			return func() int32 {
				deployment := &appsv1.Deployment{}
				if err := k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, deployment); err != nil || deployment.Spec.Replicas == nil {
					return -1
				}
				return *deployment.Spec.Replicas
			}
		}
		budgetExists := func(name string) func() bool {
			return func() bool {
				err := k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, &policyv1.PodDisruptionBudget{})
				Expect(err == nil || apierrors.IsNotFound(err)).To(BeTrue(), "unexpected error: %v", err)
				return err == nil
			}
		}
		webhookNames := func() []string {
			configuration := &admissionv1.ValidatingWebhookConfiguration{}
			if err := k8sClient.Get(ctx, client.ObjectKey{Name: resources.ClassValidatingWebhookName}, configuration); err != nil {
				return nil
			}
			names := []string{}
			for _, webhook := range configuration.Webhooks {
				names = append(names, webhook.Name)
			}
			return names
		}
		updateOvercommit := func(mutate func(*overcommitv1.Overcommit)) {
			Eventually(func() error {
				object := &overcommitv1.Overcommit{}
				if err := k8sClient.Get(ctx, client.ObjectKey{Name: overcommitName}, object); err != nil {
					return err
				}
				mutate(object)
				return k8sClient.Update(ctx, object)
			}, timeout, interval).Should(Succeed())
		}

		BeforeEach(func() {
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}
			if err := k8sClient.Create(ctx, ns); err != nil && !apierrors.IsAlreadyExists(err) {
				Expect(err).NotTo(HaveOccurred())
			}
			existing := &overcommitv1.Overcommit{}
			err := k8sClient.Get(ctx, client.ObjectKey{Name: overcommitName}, existing)
			if err == nil {
				Expect(k8sClient.Delete(ctx, existing)).To(Succeed())
			} else {
				Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: overcommitName}, &overcommitv1.Overcommit{}))
			}, timeout, interval).Should(BeTrue())
		})

		AfterEach(func() {
			err := k8sClient.Delete(ctx, &overcommitv1.Overcommit{ObjectMeta: metav1.ObjectMeta{Name: overcommitName}})
			if err != nil {
				Expect(apierrors.IsNotFound(err)).To(BeTrue())
			}
		})

		It("Should apply each block to its own Deployment and keep the webhook configuration up to date", func() {
			By("Creating an Overcommit with blocks for the pod validating webhook and the class controller")
			Expect(k8sClient.Create(ctx, &overcommitv1.Overcommit{
				ObjectMeta: metav1.ObjectMeta{Name: overcommitName},
				Spec: overcommitv1.OvercommitSpec{
					OvercommitLabel: "test-overcommit",
					PodValidatingWebhook: &overcommitv1.DeploymentConfig{
						Replicas:            ptr.To(int32(2)),
						PodDisruptionBudget: &overcommitv1.PodDisruptionBudgetConfig{MinAvailable: ptr.To(intstr.FromInt32(1))},
					},
					ClassController: &overcommitv1.DeploymentConfig{Replicas: ptr.To(int32(2))},
				},
			})).To(Succeed())

			Eventually(deploymentReplicas(resources.PodValidatingWebhookName), timeout, interval).Should(Equal(int32(2)))
			Eventually(deploymentReplicas(resources.ClassControllerName), timeout, interval).Should(Equal(int32(2)))
			Eventually(deploymentReplicas(resources.ClassValidatingWebhookName), timeout, interval).Should(Equal(int32(1)))
			Eventually(budgetExists(resources.PodValidatingWebhookName), timeout, interval).Should(BeTrue())
			Expect(budgetExists(resources.ClassValidatingWebhookName)()).To(BeFalse())
			Expect(budgetExists(resources.ClassControllerName)()).To(BeFalse())

			controller := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: resources.ClassControllerName, Namespace: namespace}, controller)).To(Succeed())
			Expect(controller.Spec.Template.Spec.Containers[0].Args).To(ContainElement("--leader-elect=true"))

			Eventually(webhookNames, timeout, interval).Should(Equal([]string{
				"overcommitclass.overcommit.inditex.dev", "overcommit.overcommit.inditex.dev",
			}))

			By("Simulating a configuration written before the Overcommit webhook existed, with an injected CA")
			Eventually(func() error {
				configuration := &admissionv1.ValidatingWebhookConfiguration{}
				if err := k8sClient.Get(ctx, client.ObjectKey{Name: resources.ClassValidatingWebhookName}, configuration); err != nil {
					return err
				}
				configuration.Webhooks = configuration.Webhooks[:1]
				configuration.Webhooks[0].ClientConfig.CABundle = []byte("injected-ca")
				return k8sClient.Update(ctx, configuration)
			}, timeout, interval).Should(Succeed())

			By("Removing the PodDisruptionBudget, which also triggers a reconcile")
			updateOvercommit(func(object *overcommitv1.Overcommit) {
				object.Spec.PodValidatingWebhook.PodDisruptionBudget = nil
			})
			Eventually(budgetExists(resources.PodValidatingWebhookName), timeout, interval).Should(BeFalse())
			Eventually(func() bool {
				return slices.Contains(webhookNames(), "overcommit.overcommit.inditex.dev")
			}, timeout, interval).Should(BeTrue())

			configuration := &admissionv1.ValidatingWebhookConfiguration{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: resources.ClassValidatingWebhookName}, configuration)).To(Succeed())
			Expect(string(configuration.Webhooks[0].ClientConfig.CABundle)).To(Equal("injected-ca"))
			Expect(*configuration.Webhooks[1].FailurePolicy).To(Equal(admissionv1.Ignore))
		})
	})
})
