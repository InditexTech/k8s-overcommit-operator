// SPDX-FileCopyrightText: 2025 2025 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
//
// SPDX-License-Identifier: Apache-2.0

package overcommit

import (
	"context"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
)

var _ = Describe("Event identification for generateName-based pods", func() {
	Describe("podDisplayName", func() {
		It("returns metadata.name when it is already set", func() {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "virt-launcher-vmi-abcde"}}

			Expect(podDisplayName(pod)).To(Equal("virt-launcher-vmi-abcde"))
		})

		It("falls back to generateName for pods whose name is not assigned yet", func() {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{GenerateName: "virt-launcher-vmi-"}}

			Expect(podDisplayName(pod)).To(Equal("virt-launcher-vmi-*"))
		})

		It("never returns an empty string", func() {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{}}

			Expect(podDisplayName(pod)).To(Equal("<pending>"))
		})
	})

	Describe("ownerSuffix", func() {
		It("strips the apiVersion from the owner kind", func() {
			Expect(ownerSuffix("VirtualMachineInstance/kubevirt.io/v1", "my-vmi")).
				To(Equal(" (owner VirtualMachineInstance/my-vmi)"))
		})

		It("renders a plain kind as-is", func() {
			Expect(ownerSuffix("Deployment", "web")).To(Equal(" (owner Deployment/web)"))
		})

		It("is empty when the owner could not be resolved", func() {
			Expect(ownerSuffix("", "")).To(BeEmpty())
			Expect(ownerSuffix("Deployment", "")).To(BeEmpty())
		})
	})

	Describe("Overcommit event message", func() {
		var (
			rec     *record.FakeRecorder
			genPod  *corev1.Pod
			oldName string
		)

		BeforeEach(func() {
			// The suite already points the webhook class env at a real class.
			oldName = os.Getenv("OVERCOMMIT_CLASS_NAME")
			os.Setenv("OVERCOMMIT_CLASS_NAME", "test-class")

			rec = record.NewFakeRecorder(10)
			// A virt-controller-created launcher pod: generateName, no name yet.
			genPod = &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: "virt-launcher-my-vmi-",
					Namespace:    "test-namespace",
					Labels: map[string]string{
						"inditex.com/overcommit-class": "test-class",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "compute",
						Image: "nginx",
						Resources: corev1.ResourceRequirements{
							Limits: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("1Gi"),
							},
						},
					}},
				},
			}
		})

		AfterEach(func() {
			os.Setenv("OVERCOMMIT_CLASS_NAME", oldName)
		})

		It("does not emit an empty pod name", func() {
			Overcommit(context.TODO(), genPod, rec, k8sClient)

			var msg string
			Eventually(rec.Events).Should(Receive(&msg))
			Expect(msg).To(ContainSubstring("Pod 'virt-launcher-my-vmi-*'"))
			Expect(msg).NotTo(ContainSubstring("Pod ''"))
		})

		It("still uses the real name once it is assigned", func() {
			genPod.Name = "virt-launcher-my-vmi-abcde"

			Overcommit(context.TODO(), genPod, rec, k8sClient)

			var msg string
			Eventually(rec.Events).Should(Receive(&msg))
			Expect(msg).To(ContainSubstring("Pod 'virt-launcher-my-vmi-abcde'"))
		})

		It("does not emit an empty pod name on resize either", func() {
			OvercommitOnResize(context.TODO(), genPod, rec, k8sClient)

			var msg string
			Eventually(rec.Events).Should(Receive(&msg))
			Expect(msg).To(ContainSubstring("on resize to Pod 'virt-launcher-my-vmi-*'"))
			Expect(msg).NotTo(ContainSubstring("Pod ''"))
		})
	})
})
