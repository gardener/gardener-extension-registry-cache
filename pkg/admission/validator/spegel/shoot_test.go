// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package spegel_test

import (
	"context"
	"encoding/json"
	"testing"

	extensionswebhook "github.com/gardener/gardener/extensions/pkg/webhook"
	gardencore "github.com/gardener/gardener/pkg/apis/core"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/validation/field"

	spegelvalidator "github.com/gardener/gardener-extension-registry-cache/pkg/admission/validator/spegel"
	spegelinstall "github.com/gardener/gardener-extension-registry-cache/pkg/apis/spegel/install"
	spegelv1alpha1 "github.com/gardener/gardener-extension-registry-cache/pkg/apis/spegel/v1alpha1"
	"github.com/gardener/gardener-extension-registry-cache/pkg/constants"
)

func TestRegistrySpegelValidator(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Registry Spegel Validator Suite")
}

var _ = Describe("Shoot validator", func() {

	var (
		ctx = context.Background()

		decoder        runtime.Decoder
		shootValidator extensionswebhook.Validator

		shoot *gardencore.Shoot
	)

	Describe("#Validate", func() {
		BeforeEach(func() {
			scheme := runtime.NewScheme()
			spegelinstall.Install(scheme)

			decoder = serializer.NewCodecFactory(scheme, serializer.EnableStrict).UniversalDecoder()

			shootValidator = spegelvalidator.NewShootValidator(decoder)

			shoot = &gardencore.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "crazy-botany",
					Namespace: "garden-dev",
				},
				Spec: gardencore.ShootSpec{
					Extensions: []gardencore.Extension{
						{
							Type: constants.RegistrySpegelExtensionType,
							ProviderConfig: &runtime.RawExtension{
								Raw: encode(&spegelv1alpha1.SpegelConfig{
									TypeMeta: metav1.TypeMeta{
										APIVersion: spegelv1alpha1.SchemeGroupVersion.String(),
										Kind:       "SpegelConfig",
									},
									RegistryPort: new(int32(15500)),
									RouterPort:   new(int32(15501)),
									MetricsPort:  new(int32(19090)),
									ResolveTags:  new(bool(true)),
								}),
							},
						},
					},
					Provider: gardencore.Provider{
						Workers: []gardencore.Worker{
							{
								CRI: &gardencore.CRI{Name: "containerd"},
							},
						},
					},
				},
			}
		})

		It("should return err when new is not a Shoot", func() {
			err := shootValidator.Validate(ctx, &corev1.Pod{}, nil)
			Expect(err).To(MatchError("wrong object type *v1.Pod"))
		})

		It("should do nothing when the Shoot does not specify a registry-spegel extension", func() {
			shoot.Spec.Extensions[0].Type = "foo"

			Expect(shootValidator.Validate(ctx, shoot, nil)).To(Succeed())
		})

		DescribeTable("should succeed when disabling registry-spegel and removing providerConfig", func(cri *gardencore.CRI) {
			oldShoot := shoot.DeepCopy()
			shoot.Spec.Extensions[0].Disabled = new(true)
			shoot.Spec.Extensions[0].ProviderConfig = nil
			shoot.Spec.Provider.Workers[0].CRI = cri

			Expect(shootValidator.Validate(ctx, shoot, oldShoot)).To(Succeed())
		},
			Entry("with containerd", &gardencore.CRI{Name: "containerd"}),
			Entry("with another container runtime", &gardencore.CRI{Name: "docker"}),
			Entry("without a container runtime", nil),
		)

		It("should return err when there is container runtime that is not containerd", func() {
			worker := gardencore.Worker{
				CRI: &gardencore.CRI{
					Name: "docker",
				},
			}
			shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, worker)

			err := shootValidator.Validate(ctx, shoot, nil)
			Expect(err).To(MatchError("container runtime needs to be containerd when the registry-spegel extension is enabled"))
		})

		It("should return err when the container runtime is nil", func() {
			shoot.Spec.Provider.Workers[0].CRI = nil

			err := shootValidator.Validate(ctx, shoot, nil)
			Expect(err).To(MatchError("container runtime needs to be containerd when the registry-spegel extension is enabled"))
		})

		DescribeTable("should return err when registry-spegel providerConfig is nil", func(disabled *bool) {
			shoot.Spec.Extensions[0].Disabled = disabled
			shoot.Spec.Extensions[0].ProviderConfig = nil

			err := shootValidator.Validate(ctx, shoot, nil)
			Expect(err).To(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeRequired),
				"Field":  Equal("spec.extensions[0].providerConfig"),
				"Detail": Equal("providerConfig is required for the registry-spegel extension"),
			})))
		},
			Entry("with disabled unset", nil),
			Entry("with disabled false", new(false)),
		)

		DescribeTable("should return err when registry-spegel providerConfig cannot be decoded", func(raw []byte) {
			shoot.Spec.Extensions[0].ProviderConfig = &runtime.RawExtension{Raw: raw}

			err := shootValidator.Validate(ctx, shoot, nil)
			Expect(err).To(MatchError(ContainSubstring("failed to decode providerConfig")))
		},
			Entry("malformed JSON", []byte("{")),
			Entry("unknown API version", []byte(`{"apiVersion":"spegel.extensions.gardener.cloud/v1unknown","kind":"SpegelConfig"}`)),
			Entry("wrong kind", []byte(`{"apiVersion":"spegel.extensions.gardener.cloud/v1alpha1","kind":"SpegelStatus"}`)),
			Entry("unknown field", []byte(`{"apiVersion":"spegel.extensions.gardener.cloud/v1alpha1","kind":"SpegelConfig","unknown":true}`)),
			Entry("wrong field type", []byte(`{"apiVersion":"spegel.extensions.gardener.cloud/v1alpha1","kind":"SpegelConfig","registryPort":"invalid"}`)),
		)

		DescribeTable("should return err when registry-spegel providerConfig is empty", func(raw []byte) {
			shoot.Spec.Extensions[0].ProviderConfig = &runtime.RawExtension{Raw: raw}

			err := shootValidator.Validate(ctx, shoot, nil)
			Expect(err).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.extensions[0].providerConfig.registryPort"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.extensions[0].providerConfig.routerPort"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.extensions[0].providerConfig.metricsPort"),
				})),
			))
		},
			Entry("empty data", []byte{}),
			Entry("empty object", []byte("{}")),
		)

		It("should return err when registry-spegel providerConfig is invalid", func() {
			shoot.Spec.Extensions[0].ProviderConfig = &runtime.RawExtension{
				Raw: encode(&spegelv1alpha1.SpegelConfig{
					TypeMeta: metav1.TypeMeta{
						APIVersion: spegelv1alpha1.SchemeGroupVersion.String(),
						Kind:       "SpegelConfig",
					},
					RegistryPort: new(int32(0)),
				}),
			}

			err := shootValidator.Validate(ctx, shoot, nil)
			Expect(err).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":     Equal(field.ErrorTypeInvalid),
				"Field":    Equal("spec.extensions[0].providerConfig.registryPort"),
				"BadValue": Equal(int32(0)),
			}))))
		})

		It("should succeed for valid Shoot", func() {
			Expect(shootValidator.Validate(ctx, shoot, nil)).To(Succeed())
		})

		It("should succeed when optional registry-spegel settings are omitted", func() {
			shoot.Spec.Extensions[0].ProviderConfig = &runtime.RawExtension{
				Raw: encode(&spegelv1alpha1.SpegelConfig{
					TypeMeta: metav1.TypeMeta{
						APIVersion: spegelv1alpha1.SchemeGroupVersion.String(),
						Kind:       "SpegelConfig",
					},
				}),
			}

			Expect(shootValidator.Validate(ctx, shoot, nil)).To(Succeed())
		})
	})
})

func encode(obj runtime.Object) []byte {
	data, _ := json.Marshal(obj)
	return data
}
