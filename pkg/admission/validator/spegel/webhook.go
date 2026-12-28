// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package spegel

import (
	extensionswebhook "github.com/gardener/gardener/extensions/pkg/webhook"
	gardencore "github.com/gardener/gardener/pkg/apis/core"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/gardener/gardener-extension-registry-cache/pkg/constants"
)

// Name is the name of the Spegel validation webhook.
const Name = constants.RegistrySpegelExtensionType + "-validator"

var logger = logf.Log.WithName(Name + "-webhook")

// New creates a webhook that validates Shoot resources using the registry-spegel extension.
func New(mgr manager.Manager) (*extensionswebhook.Webhook, error) {
	logger.Info("Setting up webhook", "name", Name)

	decoder := serializer.NewCodecFactory(mgr.GetScheme(), serializer.EnableStrict).UniversalDecoder()

	return extensionswebhook.New(mgr, extensionswebhook.Args{
		Name: Name,
		Path: "/webhooks/" + constants.RegistrySpegelExtensionType,
		Validators: map[extensionswebhook.Validator][]extensionswebhook.Type{
			NewShootValidator(decoder): {{Obj: &gardencore.Shoot{}}},
		},
		Target: extensionswebhook.TargetSeed,
		ObjectSelector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"extensions.extensions.gardener.cloud/" + constants.RegistrySpegelExtensionType: "true"},
		},
	})
}
