// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package spegel_test

import (
	"context"
	"encoding/json"

	extensionswebhook "github.com/gardener/gardener/extensions/pkg/webhook"
	gardencore "github.com/gardener/gardener/pkg/apis/core"
	gardencoreinstall "github.com/gardener/gardener/pkg/apis/core/install"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	admissioncmd "github.com/gardener/gardener-extension-registry-cache/pkg/admission/cmd"
	cachevalidator "github.com/gardener/gardener-extension-registry-cache/pkg/admission/validator/cache"
	mirrorvalidator "github.com/gardener/gardener-extension-registry-cache/pkg/admission/validator/mirror"
	spegelvalidator "github.com/gardener/gardener-extension-registry-cache/pkg/admission/validator/spegel"
	spegelinstall "github.com/gardener/gardener-extension-registry-cache/pkg/apis/spegel/install"
	spegelv1alpha1 "github.com/gardener/gardener-extension-registry-cache/pkg/apis/spegel/v1alpha1"
	"github.com/gardener/gardener-extension-registry-cache/pkg/constants"
)

var _ = Describe("Webhook registration", func() {
	var webhook *extensionswebhook.Webhook

	BeforeEach(func() {
		scheme := runtime.NewScheme()
		gardencoreinstall.Install(scheme)
		spegelinstall.Install(scheme)

		opts := admissioncmd.GardenWebhookSwitchOptions()
		opts.Disabled = []string{cachevalidator.Name, mirrorvalidator.Name}
		Expect(opts.Complete()).To(Succeed())
		webhooks, err := opts.Completed().WebhooksFactory(&test.FakeManager{Scheme: scheme})
		Expect(err).NotTo(HaveOccurred())
		Expect(webhooks).To(HaveLen(1))
		webhook = webhooks[0]
	})

	It("should register a validating Shoot webhook with the Spegel selector", func() {
		Expect(webhook.Name).To(Equal(spegelvalidator.Name))
		Expect(webhook.Action).To(Equal(extensionswebhook.ActionValidating))
		Expect(webhook.Path).To(Equal("/webhooks/" + constants.RegistrySpegelExtensionType))
		Expect(webhook.Target).To(Equal(extensionswebhook.TargetSeed))
		Expect(webhook.Types).To(ConsistOf(extensionswebhook.Type{Obj: &gardencore.Shoot{}}))
		Expect(webhook.ObjectSelector).To(Equal(&metav1.LabelSelector{
			MatchLabels: map[string]string{"extensions.extensions.gardener.cloud/" + constants.RegistrySpegelExtensionType: "true"},
		}))
	})

	It("should validate versioned Shoot creation and updates", func() {
		config := &spegelv1alpha1.SpegelConfig{
			TypeMeta:     metav1.TypeMeta{APIVersion: spegelv1alpha1.SchemeGroupVersion.String(), Kind: "SpegelConfig"},
			RegistryPort: new(int32(0)),
		}
		shoot := &gardencorev1beta1.Shoot{
			TypeMeta: metav1.TypeMeta{APIVersion: gardencorev1beta1.SchemeGroupVersion.String(), Kind: "Shoot"},
			Spec: gardencorev1beta1.ShootSpec{
				Extensions: []gardencorev1beta1.Extension{{
					Type:           constants.RegistrySpegelExtensionType,
					ProviderConfig: &runtime.RawExtension{Raw: encode(config)},
				}},
				Provider: gardencorev1beta1.Provider{
					Workers: []gardencorev1beta1.Worker{{CRI: &gardencorev1beta1.CRI{Name: "containerd"}}},
				},
			},
		}
		raw, err := json.Marshal(shoot)
		Expect(err).NotTo(HaveOccurred())
		request := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
			Kind:      metav1.GroupVersionKind{Group: gardencorev1beta1.GroupName, Version: "v1beta1", Kind: "Shoot"},
			Operation: admissionv1.Create,
			Object:    runtime.RawExtension{Raw: raw},
		}}
		response := webhook.Webhook.Handle(context.Background(), request)
		Expect(response.Allowed).To(BeFalse())
		Expect(response.Result.Message).To(ContainSubstring("providerConfig.registryPort"))

		request.Operation = admissionv1.Update
		request.OldObject = request.Object
		response = webhook.Webhook.Handle(context.Background(), request)
		Expect(response.Allowed).To(BeFalse())
		Expect(response.Result.Message).To(ContainSubstring("providerConfig.registryPort"))

		config.RegistryPort = nil
		shoot.Spec.Extensions[0].ProviderConfig = &runtime.RawExtension{Raw: encode(config)}
		raw, err = json.Marshal(shoot)
		Expect(err).NotTo(HaveOccurred())
		request.Object.Raw = raw
		response = webhook.Webhook.Handle(context.Background(), request)
		Expect(response.Allowed).To(BeTrue())

		request.OldObject = request.Object
		shoot.Spec.Extensions[0].Disabled = new(true)
		shoot.Spec.Extensions[0].ProviderConfig = nil
		raw, err = json.Marshal(shoot)
		Expect(err).NotTo(HaveOccurred())
		request.Object.Raw = raw
		response = webhook.Webhook.Handle(context.Background(), request)
		Expect(response.Allowed).To(BeTrue())
	})

	It("should allow disabling the Spegel webhook by name", func() {
		opts := admissioncmd.GardenWebhookSwitchOptions()
		opts.Disabled = []string{cachevalidator.Name, mirrorvalidator.Name, spegelvalidator.Name}
		Expect(opts.Complete()).To(Succeed())
		Expect(opts.Completed().Disabled).To(BeTrue())
	})
})
